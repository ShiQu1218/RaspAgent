package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/service"
	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
	"github.com/ShiQu1218/RaspAgent/internal/hub/capture"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/server"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
	"github.com/ShiQu1218/RaspAgent/internal/node"
	"github.com/ShiQu1218/RaspAgent/internal/node/peers"
	"github.com/ShiQu1218/RaspAgent/internal/node/tailscale"
)

var (
	version            = "dev"
	newTailscaleClient = tailscale.New
	listenIPOverride   func(netip.Addr) netip.Addr
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, singleLine(err.Error()))
		os.Exit(1)
	}
}

func singleLine(msg string) string {
	return strings.Join(strings.Fields(msg), " ")
}

func run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return errors.New("usage: raspagent run --config <path> | raspagent service | raspagent helper")
	}
	switch args[0] {
	case "attachment":
		return session.AttachmentIO(args[1:], os.Stdin, os.Stdout)
	case "helper":
		if len(args) != 1 {
			return errors.New("usage: raspagent helper")
		}
		return session.RunHelper(ctx)
	case "service":
		if len(args) != 1 {
			return errors.New("usage: raspagent service")
		}
		return runService()
	case "run":
		fs := flag.NewFlagSet("run", flag.ContinueOnError)
		fs.SetOutput(io.Discard)
		var configPath string
		fs.StringVar(&configPath, "config", "", "path to node configuration file")
		if err := fs.Parse(args[1:]); err != nil {
			return fmt.Errorf("parse flags: %s", singleLine(err.Error()))
		}
		if fs.NArg() != 0 || strings.TrimSpace(configPath) == "" {
			return errors.New("usage: raspagent run --config <path>")
		}
		return runNode(ctx, configPath)
	default:
		return errors.New("usage: raspagent run --config <path> | raspagent service | raspagent helper")
	}
}

func runNode(ctx context.Context, configPath string) error {
	cfg, err := loadConfig(configPath)
	if err != nil {
		return errors.New(singleLine(err.Error()))
	}

	tsClient := newTailscaleClient(cfg.TailscaleSocket)
	self, err := tsClient.Self(ctx)
	if err != nil {
		return fmt.Errorf("reach Tailscale LocalAPI (%s); run 'tailscale up', set 'tailscale set --operator=$USER', and enable HTTPS certificates in the Tailscale admin console", singleLine(err.Error()))
	}

	owner, err := node.ResolveOwner(cfg.OwnerLogin, self)
	if err != nil {
		return errors.New(singleLine(err.Error()))
	}

	tlsCfg := tsClient.TLSConfig(self.DNSName)
	if _, err := tlsCfg.GetCertificate(nil); err != nil {
		return fmt.Errorf("obtain Tailscale HTTPS certificate for %s (%s); run 'tailscale up', set 'tailscale set --operator=$USER', and enable HTTPS certificates in the Tailscale admin console", self.DNSName, singleLine(err.Error()))
	}

	if err := os.MkdirAll(cfg.DataDir, 0700); err != nil {
		return fmt.Errorf("create data directory: %s", singleLine(err.Error()))
	}

	s, err := store.Open(filepath.Join(cfg.DataDir, "node.db"))
	if err != nil {
		return errors.New(singleLine(err.Error()))
	}
	defer func() {
		if err := s.Close(); err != nil {
			log.Printf("Close node store: %v", err)
		}
	}()

	stopAgent, err := startInProcessAgent(ctx, cfg.DataDir, s)
	if err != nil {
		return errors.New(singleLine(err.Error()))
	}
	defer stopAgent()

	localHost := enginehost.NewLocalHost()
	defer func() {
		if closer, ok := localHost.(io.Closer); ok {
			if err := closer.Close(); err != nil {
				log.Printf("Close local host: %v", err)
			}
		}
	}()

	approvals := ops.NewApprovals(s)
	policy := ops.NewPolicyDecider(s, approvals)
	origin := fmt.Sprintf("https://%s", net.JoinHostPort(self.DNSName, strconv.Itoa(cfg.Port)))
	mcpURL := fmt.Sprintf("http://127.0.0.1:%d", cfg.MCPPort)
	whois := func(reqCtx context.Context, remoteAddr string) (string, error) {
		caller, err := tsClient.WhoIs(reqCtx, remoteAddr)
		if err != nil {
			return "", err
		}
		return caller.Login, nil
	}
	whoisNode := func(reqCtx context.Context, remoteAddr string) (string, error) {
		caller, err := tsClient.WhoIs(reqCtx, remoteAddr)
		if err != nil {
			return "", err
		}
		return strings.TrimSuffix(caller.NodeName, "."), nil
	}

	var wakeIface string
	if cfg.Plugins.WOL != nil {
		wakeIface = cfg.Plugins.WOL.Interface
	}

	var capSvc *capture.Service
	if cfg.Plugins.Capture {
		capSvc = capture.New(capture.Options{})
		defer capSvc.Close()
	}

	handler := server.New(server.Deps{
		Capture:       capSvc,
		Store:         s,
		Policy:        policy,
		Approvals:     approvals,
		HubURL:        mcpURL,
		Origin:        origin,
		Owner:         owner,
		WhoIs:         whois,
		WhoIsNode:     whoisNode,
		IdentityMode:  identity.ModeTailnet,
		Version:       version,
		EngineHosts:   map[string]enginehost.Host{"pc": localHost},
		Monitor:       cfg.Plugins.Monitor,
		Plugins:       cfg.EnabledPlugins(),
		MACs:          node.MACs,
		WakeInterface: wakeIface,
		Peers:         &peers.Collector{Self: self.DNSName, List: tsClient.Peers, Owner: owner, Port: cfg.Port, DB: s.DB},
	})

	listenIP := self.IPv4
	if listenIPOverride != nil {
		listenIP = listenIPOverride(listenIP)
	}

	return node.Serve(ctx, handler, handler, node.Listen{
		IP:      listenIP,
		Port:    cfg.Port,
		MCPPort: cfg.MCPPort,
		TLS:     tlsCfg,
	})
}

func startInProcessAgent(ctx context.Context, dataDir string, s *store.Store) (func(), error) {
	rawToken := make([]byte, 32)
	if _, err := rand.Read(rawToken); err != nil {
		return nil, fmt.Errorf("generate agent token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(rawToken)

	tokenHashPath := filepath.Join(dataDir, "token.sha256")
	sum := sha256.Sum256([]byte(token))
	if err := writeSecretFile(tokenHashPath, []byte(hex.EncodeToString(sum[:]))); err != nil {
		return nil, fmt.Errorf("write agent token hash: %w", err)
	}

	tokenJSON, err := json.Marshal(struct {
		Token string `json:"token"`
	}{Token: token})
	if err != nil {
		return nil, err
	}
	if err := writeSecretFile(s.AgentTokenPath(1), tokenJSON); err != nil {
		return nil, fmt.Errorf("write store agent token: %w", err)
	}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("listen for in-process agent API: %w", err)
	}
	port := listener.Addr().(*net.TCPAddr).Port
	agentURL := fmt.Sprintf("http://127.0.0.1:%d", port)

	if _, err := s.DB.ExecContext(ctx, `INSERT INTO agent_pairing(id,mac,agent_url) VALUES(1,'02:00:00:00:00:01',?) ON CONFLICT(id) DO UPDATE SET agent_url=excluded.agent_url`, agentURL); err != nil {
		_ = listener.Close()
		return nil, fmt.Errorf("record local computer pairing: %w", err)
	}

	agentHandler := service.NewAPI(tokenHashPath, func() (agentproto.Health, error) {
		return agentproto.Health{
			AgentVersion:   version,
			Protocol:       agentproto.ProtocolVersion,
			MAC:            "02:00:00:00:00:01",
			HasUserSession: true,
		}, nil
	}, func(bool) error {
		return errors.New("power actions are disabled")
	})

	srv := &http.Server{
		Handler:           agentHandler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      130 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    8192,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := srv.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("Serve in-process agent API: %v", err)
		}
	}()

	return func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		_ = srv.Close()
		<-done
	}, nil
}

func writeSecretFile(target string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(target), ".secret-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(0600); err != nil {
		_ = f.Close()
		return err
	}
	_, writeErr := f.Write(data)
	syncErr := f.Sync()
	closeErr := f.Close()
	if err := errors.Join(writeErr, syncErr, closeErr); err != nil {
		return err
	}
	return os.Rename(f.Name(), target)
}

const (
	serviceLogMaxBytes  = 5 << 20
	serviceLogKeepBytes = 1 << 20
)

func rotateServiceLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && info.Size() > serviceLogMaxBytes {
		f, err := os.OpenFile(path, os.O_RDWR, 0600)
		if err != nil {
			return nil, err
		}
		tail := make([]byte, serviceLogKeepBytes)
		if _, err := f.ReadAt(tail, info.Size()-serviceLogKeepBytes); err != nil {
			_ = f.Close()
			return nil, err
		}
		if _, err := f.Seek(0, io.SeekStart); err != nil {
			_ = f.Close()
			return nil, err
		}
		if _, err := f.Write(tail); err != nil {
			_ = f.Close()
			return nil, err
		}
		if err := f.Truncate(serviceLogKeepBytes); err != nil {
			_ = f.Close()
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
}
