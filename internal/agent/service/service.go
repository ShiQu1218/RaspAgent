package service

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
)

// agentPaused lets the tray turn the Agent off without stopping the service, so the port stays held.
var agentPaused atomic.Bool

func pausable(h http.Handler, paused *atomic.Bool) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if paused.Load() {
			apiError(w, 503, "paused", "Agent is turned off on this PC")
			return
		}
		h.ServeHTTP(w, r)
	})
}

func tailnetIP(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	data, err := exec.CommandContext(ctx, tailscalePath(), "ip", "-4").Output()
	if err != nil {
		return "", fmt.Errorf("get Tailscale address: %w", err)
	}
	ip := strings.TrimSpace(string(data))
	if err := agentproto.ValidateURL("http://" + net.JoinHostPort(ip, agentproto.Port)); err != nil {
		return "", err
	}
	return ip, nil
}

func serve(ctx context.Context, version, tokenPath string) error {
	helperCtx, stopHelper := context.WithCancel(ctx)
	defer stopHelper()
	go func() {
		if err := session.Supervise(helperCtx); err != nil {
			log.Printf("Supervise helper: %v", err)
		}
	}()
	for {
		if err := ctx.Err(); err != nil {
			return nil
		}
		ip, err := tailnetIP(ctx)
		if err == nil {
			var listener net.Listener
			listener, err = net.Listen("tcp4", net.JoinHostPort(ip, agentproto.Port))
			if err == nil {
				h := NewAPI(tokenPath, func() (agentproto.Health, error) {
					healthCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					defer cancel()
					mac, err := physicalMAC(healthCtx)
					if err != nil {
						return agentproto.Health{}, err
					}
					active, err := hasUserSession()
					return agentproto.Health{AgentVersion: version, Protocol: agentproto.ProtocolVersion, MAC: mac, HasUserSession: active}, err
				}, systemPower)
				s := &http.Server{Handler: pausable(h, &agentPaused), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 130 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 8192}
				done := make(chan struct{})
				stopped := make(chan struct{})
				go func() {
					defer close(stopped)
					select {
					case <-ctx.Done():
						stop, cancel := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancel()
						if err := s.Shutdown(stop); err != nil {
							log.Printf("Stop Agent HTTP server: %v", err)
							if err := s.Close(); err != nil {
								log.Printf("Close Agent HTTP server: %v", err)
							}
						}
					case <-done:
					}
				}()
				err = s.Serve(listener)
				close(done)
				<-stopped
				if errors.Is(err, http.ErrServerClosed) {
					return nil
				}
				return fmt.Errorf("serve Agent: %w", err)
			}
		}
		log.Printf("Waiting for Tailscale: %v", err)
		timer := time.NewTimer(5 * time.Second)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
	}
}

func Pair(ctx context.Context, hubURL, code, version string) error {
	u, err := url.Parse(hubURL)
	if err != nil {
		return errors.New("Hub URL must be a tailnet HTTPS origin")
	}
	if u.Scheme != "https" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || strings.Contains(hubURL, "#") || u.Port() != "" {
		return errors.New("Hub URL must be a tailnet HTTPS origin")
	}
	host := strings.ToLower(u.Hostname())
	ip, ipErr := netip.ParseAddr(host)
	if !(strings.HasSuffix(host, ".ts.net") && len(host) > len(".ts.net")) && (ipErr != nil || !netip.MustParsePrefix("100.64.0.0/10").Contains(ip)) {
		return errors.New("Hub URL must use a Tailscale hostname or IPv4 address")
	}
	if strings.TrimSpace(code) == "" || len(code) > 256 {
		return errors.New("pairing code is required")
	}
	tokenPath, err := prepareTokenPath()
	if err != nil {
		return err
	}
	address, err := tailnetIP(ctx)
	if err != nil {
		return err
	}
	mac, err := physicalMAC(ctx)
	if err != nil {
		return err
	}
	data, err := json.Marshal(map[string]any{"code": code, "mac": mac, "agentUrl": "http://" + net.JoinHostPort(address, agentproto.Port), "agentVersion": version, "protocol": agentproto.ProtocolVersion})
	if err != nil {
		return err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	hash, err := exchangeToken(ctx, client, hubURL, data)
	if err != nil {
		return err
	}
	return saveTokenHash(tokenPath, hash)
}

func exchangeToken(ctx context.Context, client *http.Client, hubURL string, data []byte) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(hubURL, "/")+"/api/v1/pairing/complete", strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		return nil, fmt.Errorf("pairing failed: Hub returned HTTP %d", response.StatusCode)
	}
	var result struct {
		Token string `json:"token"`
	}
	decoder := json.NewDecoder(io.LimitReader(response.Body, 4096))
	if err := decoder.Decode(&result); err != nil {
		return nil, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return nil, errors.New("invalid pairing response")
	}
	decoded, err := base64.RawURLEncoding.DecodeString(result.Token)
	if err != nil || len(decoded) != 32 {
		return nil, errors.New("Hub returned an invalid token")
	}
	sum := sha256.Sum256([]byte(result.Token))
	return []byte(hex.EncodeToString(sum[:])), nil
}

func saveTokenHash(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".token-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := restrictAccess(f.Name()); err != nil {
		f.Close()
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
