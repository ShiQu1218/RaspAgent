package update

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

const DefaultRepository = "ShiQu1218/raspberry-agent"
const HubRequestDir = "/var/lib/raspagent/update"
const HubBinary = "/usr/local/bin/raspagent-hub"
const maxBinary = 256 << 20

var ErrNoUpdate = errors.New("no update available")
var repositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*/[A-Za-z0-9_.-]+$`)

type Release struct {
	Version string `json:"version"`
	URL     string `json:"url"`
	SHA256  string `json:"sha256"`
}

type Updater struct {
	Version, Repository, Binary, Asset, RequestDir, APIBase string
	Client                                                  *http.Client
	DB                                                      *sql.DB
	mu                                                      sync.Mutex
}

// New uses the version embedded with -ldflags "-X main.version=v1.2.3".
func New(version, target string) *Updater {
	repo := os.Getenv("RASPAGENT_RELEASE_REPOSITORY")
	if repo == "" {
		repo = DefaultRepository
	}
	binary, err := os.Executable()
	if err != nil {
		binary = ""
	}
	asset := "raspagent-" + target
	if target == "agent" {
		asset += ".exe"
	}
	u := &Updater{Version: version, Repository: repo, Binary: binary, Asset: asset}
	if target == "hub" {
		u.Binary = HubBinary
		u.RequestDir = HubRequestDir
	}
	return u
}

func (u *Updater) get(ctx context.Context, raw string, limit int64) ([]byte, error) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.User != nil || parsed.Host == "" || parsed.Fragment != "" || (parsed.Scheme != "https" && !(u.APIBase != "" && strings.HasPrefix(raw, u.APIBase+"/"))) {
		return nil, errors.New("release URL must use HTTPS")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	client := u.Client
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Minute}
	}
	// Check redirects too: a trusted HTTPS URL must not redirect to cleartext.
	copyClient := *client
	previousCheck := copyClient.CheckRedirect
	copyClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if req.URL.Scheme != "https" && !(u.APIBase != "" && strings.HasPrefix(req.URL.String(), u.APIBase+"/")) {
			return errors.New("insecure release redirect")
		}
		if len(via) >= 10 {
			return errors.New("too many release redirects")
		}
		if previousCheck != nil {
			return previousCheck(req, via)
		}
		return nil
	}
	resp, err := copyClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("release HTTP status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("release asset exceeds size limit")
	}
	return data, nil
}

func (u *Updater) Check(ctx context.Context) (Release, error) {
	if err := ctx.Err(); err != nil {
		return Release{}, err
	}
	if !repositoryPattern.MatchString(u.Repository) || strings.HasSuffix(u.Repository, "/.") || strings.HasSuffix(u.Repository, "/..") {
		return Release{}, errors.New("invalid release repository; expected owner/repository")
	}
	base := u.APIBase
	if base == "" {
		base = "https://api.github.com"
	}
	data, err := u.get(ctx, base+"/repos/"+u.Repository+"/releases/latest", 2<<20)
	if err != nil {
		if ctx.Err() != nil {
			return Release{}, ctx.Err()
		}
		return Release{}, nil
	}
	var release struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
		Assets     []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &release); err != nil {
		return Release{}, nil
	}
	if release.Draft || release.Prerelease || release.Tag == "" || release.Tag == u.Version {
		return Release{}, nil
	}
	var assetURL, checksumURL string
	for _, asset := range release.Assets {
		switch asset.Name {
		case u.Asset:
			assetURL = asset.URL
		case "SHA256SUMS":
			checksumURL = asset.URL
		}
	}
	if assetURL == "" || checksumURL == "" {
		return Release{}, nil
	}
	checksums, err := u.get(ctx, checksumURL, 1<<20)
	if err != nil {
		if ctx.Err() != nil {
			return Release{}, ctx.Err()
		}
		return Release{}, nil
	}
	for _, line := range strings.Split(string(checksums), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 || strings.TrimPrefix(fields[1], "*") != u.Asset {
			continue
		}
		hash, err := hex.DecodeString(fields[0])
		if err != nil || len(hash) != sha256.Size {
			return Release{}, nil
		}
		return Release{Version: release.Tag, URL: assetURL, SHA256: strings.ToLower(fields[0])}, nil
	}
	return Release{}, nil
}

func (u *Updater) Apply(ctx context.Context, release Release) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if release.Version == "" || release.URL == "" {
		return ErrNoUpdate
	}
	expected, err := hex.DecodeString(release.SHA256)
	if err != nil || len(expected) != sha256.Size {
		return errors.New("invalid SHA-256 checksum")
	}
	data, err := u.get(ctx, release.URL, maxBinary)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	if hex.EncodeToString(sum[:]) != strings.ToLower(release.SHA256) {
		return errors.New("SHA-256 checksum mismatch")
	}
	if len(data) == 0 {
		return errors.New("empty update binary")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if u.RequestDir != "" {
		return u.request("apply", release, data)
	}
	return u.replace(data)
}

type pendingRequest struct {
	Action  string `json:"action"`
	Version string `json:"version"`
	SHA256  string `json:"sha256"`
	Stage   string `json:"stage"`
}

func (u *Updater) request(action string, release Release, data []byte) error {
	if err := os.MkdirAll(u.RequestDir, 0700); err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(u.RequestDir, "request.json")); !os.IsNotExist(err) {
		return errors.New("an update request is already pending")
	}
	request := pendingRequest{Action: action, Version: release.Version, SHA256: release.SHA256}
	if action == "apply" {
		stage, err := writeTemp(u.RequestDir, data)
		if err != nil {
			return err
		}
		request.Stage = filepath.Base(stage)
		keep := false
		defer func() {
			if !keep {
				_ = os.Remove(stage)
			}
		}()
		payload, err := json.Marshal(request)
		if err != nil {
			return err
		}
		if err := publishRequest(u.RequestDir, payload); err != nil {
			return err
		}
		// The worker owns cleanup after the request has been published.
		keep = true
		return nil
	}
	payload, err := json.Marshal(request)
	if err != nil {
		return err
	}
	return publishRequest(u.RequestDir, payload)
}

func publishRequest(dir string, data []byte) error {
	tmp, err := writeTemp(dir, data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	// Hard-link publication refuses to overwrite another pending request.
	return os.Link(tmp, filepath.Join(dir, "request.json"))
}

func writeTemp(dir string, data []byte) (string, error) {
	f, err := os.CreateTemp(dir, "update-*")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		os.Remove(name)
		return "", err
	}
	return name, nil
}

func (u *Updater) replace(data []byte) error {
	if u.Binary == "" {
		return errors.New("binary path is unavailable")
	}
	tmp, err := writeTemp(filepath.Dir(u.Binary), data)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if err := os.Chmod(tmp, 0755); err != nil {
		return err
	}
	if err := os.Rename(u.Binary, u.Binary+".previous"); err != nil {
		return err
	}
	if err := os.Rename(tmp, u.Binary); err != nil {
		return errors.Join(err, os.Rename(u.Binary+".previous", u.Binary))
	}
	return nil
}

func (u *Updater) Rollback(ctx context.Context) error {
	u.mu.Lock()
	defer u.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if u.RequestDir != "" {
		return u.request("rollback", Release{}, nil)
	}
	return u.rollback()
}

func (u *Updater) rollback() error {
	data, err := readRegular(u.Binary+".previous", maxBinary)
	if err != nil {
		return err
	}
	return u.replace(data)
}

func readRegular(path string, limit int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("update input must be a regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errors.New("update input exceeds size limit")
	}
	return data, nil
}

// ProcessPending runs only in the root systemd worker, with root-owned configuration.
func (u *Updater) ProcessPending(ctx context.Context) (result error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	path := filepath.Join(u.RequestDir, "request.json")
	defer func() { result = errors.Join(result, os.Remove(path)) }()
	data, err := readRegular(path, 4096)
	if err != nil {
		return err
	}
	var request pendingRequest
	if err := json.Unmarshal(data, &request); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	switch request.Action {
	case "apply":
		if filepath.Base(request.Stage) != request.Stage || !strings.HasPrefix(request.Stage, "update-") {
			return errors.New("invalid staged binary name")
		}
		release, err := u.Check(ctx)
		if err != nil {
			return err
		}
		if release.Version == "" || release.Version != request.Version || release.SHA256 != request.SHA256 {
			return errors.New("request does not match trusted release")
		}
		staged := filepath.Join(u.RequestDir, request.Stage)
		binary, err := readRegular(staged, maxBinary)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(binary)
		if hex.EncodeToString(sum[:]) != release.SHA256 {
			return errors.New("staged binary checksum mismatch")
		}
		if err := u.replace(binary); err != nil {
			return err
		}
		if err := os.Remove(staged); err != nil {
			return err
		}
	case "rollback":
		if err := u.rollback(); err != nil {
			return err
		}
	default:
		return errors.New("unknown update action")
	}
	return nil
}

func (u *Updater) RollbackAvailable() bool {
	info, err := os.Lstat(u.Binary + ".previous")
	return err == nil && info.Mode().IsRegular()
}
