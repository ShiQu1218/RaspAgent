package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/ShiQu1218/raspberry-agent/internal/hub/update"
)

func TestAgentRollbackIsExplicit(t *testing.T) {
	dir := t.TempDir()
	binary := filepath.Join(dir, "agent.exe")
	for path, value := range map[string]string{binary: "new", binary + ".previous": "old"} {
		if err := os.WriteFile(path, []byte(value), 0700); err != nil {
			t.Fatal(err)
		}
	}
	u := &update.Updater{Binary: binary}
	if err := runUpdate(context.Background(), "update-check", u); err == nil {
		t.Fatal("invalid repository accepted")
	}
	data, err := os.ReadFile(binary)
	if err != nil || string(data) != "new" {
		t.Fatalf("check changed binary: %q %v", data, err)
	}
	if err := runUpdate(context.Background(), "rollback", u); err != nil {
		t.Fatal(err)
	}
	data, err = os.ReadFile(binary)
	if err != nil || string(data) != "old" {
		t.Fatalf("rollback: %q %v", data, err)
	}
	data, err = os.ReadFile(binary + ".previous")
	if err != nil || string(data) != "new" {
		t.Fatalf("backup: %q %v", data, err)
	}
}
