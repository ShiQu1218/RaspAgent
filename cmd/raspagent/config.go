package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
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
}

type rawConfig struct {
	DataDir         string `yaml:"data_dir"`
	Port            *int   `yaml:"port"`
	MCPPort         *int   `yaml:"mcp_port"`
	OwnerLogin      string `yaml:"owner_login"`
	TailscaleSocket string `yaml:"tailscale_socket"`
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

	return Config{
		DataDir:         dataDir,
		Port:            port,
		MCPPort:         mcpPort,
		OwnerLogin:      strings.TrimSpace(raw.OwnerLogin),
		TailscaleSocket: strings.TrimSpace(raw.TailscaleSocket),
	}, nil
}

func isAbsPath(p string) bool {
	return filepath.IsAbs(p) || path.IsAbs(p)
}
