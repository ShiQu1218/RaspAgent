package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	defaultPort    = 8443
	defaultMCPPort = 8444
)

type Config struct {
	DataDir         string
	Port            int
	MCPPort         int
	OwnerLogin      string
	TailscaleSocket string
	Plugins         struct {
		Monitor bool
		WOL     *struct {
			Interface string
		}
		Capture bool
	}
}

func (c Config) EnabledPlugins() []string {
	out := []string{}
	if c.Plugins.Monitor {
		out = append(out, "monitor")
	}
	if c.Plugins.WOL != nil {
		out = append(out, "wol")
	}
	if c.Plugins.Capture {
		out = append(out, "capture")
	}
	return out
}

type rawConfig struct {
	DataDir         string `yaml:"data_dir"`
	Port            *int   `yaml:"port"`
	MCPPort         *int   `yaml:"mcp_port"`
	OwnerLogin      string `yaml:"owner_login"`
	TailscaleSocket string `yaml:"tailscale_socket"`
	Plugins         struct {
		Monitor bool `yaml:"monitor"`
		WOL     *struct {
			Interface string `yaml:"interface"`
		} `yaml:"wol"`
		Capture bool `yaml:"capture"`
	} `yaml:"plugins"`
}

func loadConfig(configPath string) (Config, error) {
	if strings.TrimSpace(configPath) == "" {
		return Config{}, errors.New("configuration file path is required")
	}
	f, err := os.Open(configPath)
	if err != nil {
		return Config{}, fmt.Errorf("open node configuration: %w", err)
	}
	cfg, readErr := readConfig(f)
	if err := errors.Join(readErr, f.Close()); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func readConfig(r io.Reader) (Config, error) {
	var raw rawConfig
	d := yaml.NewDecoder(r)
	d.KnownFields(true)
	if err := d.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("decode node configuration: %w", err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return Config{}, errors.New("node configuration must contain one YAML document")
	}

	dataDir := strings.TrimSpace(raw.DataDir)
	if dataDir == "" || !isAbsPath(dataDir) {
		return Config{}, errors.New("data_dir must be an absolute path")
	}

	port := defaultPort
	if raw.Port != nil {
		port = *raw.Port
	}
	if port <= 0 || port > 65535 {
		return Config{}, errors.New("port must be between 1 and 65535")
	}

	mcpPort := defaultMCPPort
	if raw.MCPPort != nil {
		mcpPort = *raw.MCPPort
	}
	if mcpPort <= 0 || mcpPort > 65535 {
		return Config{}, errors.New("mcp_port must be between 1 and 65535")
	}
	if port == mcpPort {
		return Config{}, errors.New("port and mcp_port must be distinct")
	}

	cfg := Config{
		DataDir:         dataDir,
		Port:            port,
		MCPPort:         mcpPort,
		OwnerLogin:      strings.TrimSpace(raw.OwnerLogin),
		TailscaleSocket: strings.TrimSpace(raw.TailscaleSocket),
	}
	cfg.Plugins.Monitor = raw.Plugins.Monitor
	cfg.Plugins.Capture = raw.Plugins.Capture
	if raw.Plugins.WOL != nil {
		iface := strings.TrimSpace(raw.Plugins.WOL.Interface)
		if iface == "" {
			return Config{}, errors.New("plugins.wol.interface is required")
		}
		cfg.Plugins.WOL = &struct{ Interface string }{Interface: iface}
	}
	if cfg.Plugins.Capture && runtime.GOOS != "linux" {
		return Config{}, errors.New("the capture plugin needs Linux")
	}

	return cfg, nil
}

func isAbsPath(p string) bool {
	return filepath.IsAbs(p) || path.IsAbs(p)
}
