package main

import (
	"strings"
	"testing"
)

const validConfig = `db_path: /var/lib/raspagent/hub.db
socket_path: /run/raspagent/hub.sock
hub_url: https://hub.example
lan_interface: eth0
identity_mode: serve-socket
`

func TestReadConfig(t *testing.T) {
	c, err := readConfig(strings.NewReader(validConfig))
	if err != nil {
		t.Fatal(err)
	}
	if c.DBPath != "/var/lib/raspagent/hub.db" || c.SocketPath != "/run/raspagent/hub.sock" || c.HubURL != "https://hub.example" || c.LANInterface != "eth0" || c.IdentityMode != "serve-socket" {
		t.Fatalf("config = %+v", c)
	}
	for _, input := range []string{
		"", "db_path: [", validConfig + "unknown: value\n", validConfig + "---\n" + validConfig,
		strings.Replace(validConfig, "https://hub.example", "http://hub.example", 1),
		strings.Replace(validConfig, "https://hub.example", "https://hub.example/path", 1),
		strings.Replace(validConfig, "serve-socket", "invalid", 1),
		strings.Replace(validConfig, "/run/raspagent/hub.sock", "hub.sock", 1),
		strings.Replace(validConfig, "/var/lib/raspagent/hub.db", "", 1),
		strings.Replace(validConfig, "eth0", "", 1),
	} {
		if _, err := readConfig(strings.NewReader(input)); err == nil {
			t.Errorf("accepted invalid config: %q", input)
		}
	}
}
