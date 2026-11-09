package service

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/agentproto"
)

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
				s := &http.Server{Handler: h, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 130 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 8192}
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
