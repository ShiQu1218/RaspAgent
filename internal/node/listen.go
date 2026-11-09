package node

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/node/tailscale"
)

type Listen struct {
	IP      netip.Addr
	Port    int
	MCPPort int
	TLS     *tls.Config
}

func ResolveOwner(configured string, self tailscale.Self) (string, error) {
	if owner := strings.TrimSpace(configured); owner != "" {
		return owner, nil
	}
	if self.Tagged {
		return "", errors.New("tagged Tailscale node requires owner_login in configuration")
	}
	if owner := strings.TrimSpace(self.OwnerLogin); owner != "" {
		return owner, nil
	}
	return "", errors.New("tailscale status missing owner login; set owner_login in configuration")
}

func Serve(ctx context.Context, site http.Handler, mcp http.Handler, cfg Listen) error {
	if site == nil {
		return errors.New("site handler is required")
	}
	if mcp == nil {
		return errors.New("mcp handler is required")
	}
	if !cfg.IP.IsValid() {
		return errors.New("valid listen IP is required")
	}
	if cfg.Port <= 0 || cfg.Port > 65535 {
		return errors.New("valid site port is required")
	}
	if cfg.MCPPort <= 0 || cfg.MCPPort > 65535 {
		return errors.New("valid MCP port is required")
	}
	if cfg.TLS == nil {
		return errors.New("TLS configuration is required")
	}

	siteAddr := net.JoinHostPort(cfg.IP.String(), strconv.Itoa(cfg.Port))
	siteTCP, err := net.Listen("tcp", siteAddr)
	if err != nil {
		return fmt.Errorf("listen on site address %s: %w", siteAddr, err)
	}
	siteListener := tls.NewListener(siteTCP, cfg.TLS)

	mcpAddr := net.JoinHostPort("127.0.0.1", strconv.Itoa(cfg.MCPPort))
	mcpListener, err := net.Listen("tcp", mcpAddr)
	if err != nil {
		_ = siteListener.Close()
		return fmt.Errorf("listen on MCP address %s: %w", mcpAddr, err)
	}

	mcpOnly := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/mcp" {
			identity.Error(w, http.StatusNotFound, "not_found", "Endpoint not found")
			return
		}
		mcp.ServeHTTP(w, r)
	})

	siteSrv := &http.Server{
		Handler:           site,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	mcpSrv := &http.Server{
		Handler:           mcpOnly,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	errCh := make(chan error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		if err := siteSrv.Serve(siteListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("serve site: %w", err)
		}
	}()
	go func() {
		defer wg.Done()
		if err := mcpSrv.Serve(mcpListener); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- fmt.Errorf("serve MCP: %w", err)
		}
	}()

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-errCh:
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var shutdownWG sync.WaitGroup
	shutdownWG.Add(2)
	go func() {
		defer shutdownWG.Done()
		_ = siteSrv.Shutdown(shutdownCtx)
		_ = siteSrv.Close()
	}()
	go func() {
		defer shutdownWG.Done()
		_ = mcpSrv.Shutdown(shutdownCtx)
		_ = mcpSrv.Close()
	}()
	shutdownWG.Wait()
	wg.Wait()

	return serveErr
}
