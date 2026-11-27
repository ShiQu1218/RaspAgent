package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"path"
	"strings"

	"github.com/ShiQu1218/RaspAgent/internal/agent/session"
	"github.com/ShiQu1218/RaspAgent/internal/hub/capture"
	"github.com/ShiQu1218/RaspAgent/internal/hub/enginehost"
	"github.com/ShiQu1218/RaspAgent/internal/hub/hid"
	"github.com/ShiQu1218/RaspAgent/internal/hub/identity"
	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/ShiQu1218/RaspAgent/internal/hub/power"
	"github.com/ShiQu1218/RaspAgent/internal/hub/server"
	"github.com/ShiQu1218/RaspAgent/internal/hub/store"
	"github.com/ShiQu1218/RaspAgent/internal/hub/update"
	"gopkg.in/yaml.v3"
)

var version = "dev"

type config struct {
	DBPath       string        `yaml:"db_path"`
	SocketPath   string        `yaml:"socket_path"`
	HubURL       string        `yaml:"hub_url"`
	LANInterface string        `yaml:"lan_interface"`
	IdentityMode identity.Mode `yaml:"identity_mode"`
}

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	if len(os.Args) >= 2 && os.Args[1] == "attachment" {
		return session.AttachmentIO(os.Args[2:], os.Stdin, os.Stdout)
	}
	if len(os.Args) == 2 && os.Args[1] == "update-worker" {
		return update.New(version, "hub").ProcessPending(context.Background())
	}
	f, err := os.Open("/etc/raspagent/hub.yaml")
	if err != nil {
		return fmt.Errorf("open Hub configuration: %w", err)
	}
	c, readErr := readConfig(f)
	if err := errors.Join(readErr, f.Close()); err != nil {
		return err
	}
	s, err := store.Open(c.DBPath)
	if err != nil {
		return err
	}
	defer func() {
		if err := s.Close(); err != nil {
			log.Printf("Close Hub store: %v", err)
		}
	}()
	log.Printf("Starting Hub %s", version)
	approvals := ops.NewApprovals(s)
	policy := ops.NewPolicyDecider(s, approvals)
	manager := power.New(context.Background(), s, ops.NewRunner(s, policy), c.LANInterface)
	defer manager.Close()
	piHost := enginehost.NewPiHost()
	defer func() {
		if err := piHost.Close(); err != nil {
			log.Printf("Close Pi engines: %v", err)
		}
	}()
	captureService := capture.New(capture.Options{})
	defer captureService.Close()
	hidService := hid.New(hid.Options{})
	defer hidService.Close()
	return server.ListenUnix(c.SocketPath, server.New(server.Deps{Capture: captureService, HID: hidService, Store: s, Policy: policy, Approvals: approvals, HubURL: c.HubURL, IdentityMode: c.IdentityMode, Power: manager, Version: version, EngineHosts: map[string]enginehost.Host{"pi": piHost}}))
}

func readConfig(r io.Reader) (config, error) {
	var c config
	d := yaml.NewDecoder(r)
	d.KnownFields(true)
	if err := d.Decode(&c); err != nil {
		return c, fmt.Errorf("decode Hub configuration: %w", err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return c, errors.New("Hub configuration must contain one YAML document")
	}
	u, err := url.Parse(c.HubURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(c.HubURL, "#") {
		return c, errors.New("hub_url must be an HTTPS origin")
	}
	if !path.IsAbs(c.DBPath) || !path.IsAbs(c.SocketPath) || path.Clean(c.DBPath) == path.Clean(c.SocketPath) || strings.TrimSpace(c.LANInterface) == "" {
		return c, errors.New("distinct absolute db_path and socket_path and lan_interface are required")
	}
	if c.IdentityMode != identity.ModeServeSocket {
		return c, errors.New("identity_mode must be serve-socket, as selected by spike S4")
	}
	return c, nil
}
