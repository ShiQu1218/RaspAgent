package main

import (
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func TestConfigPlugins(t *testing.T) {
	t.Run("defaults all off", func(t *testing.T) {
		cfg, err := readConfig(strings.NewReader("data_dir: /var/lib/raspagent\n"))
		if err != nil {
			t.Fatalf("readConfig failed: %v", err)
		}
		if cfg.Plugins.Monitor || cfg.Plugins.WOL != nil || cfg.Plugins.Capture {
			t.Fatalf("expected all plugins off, got %+v", cfg.Plugins)
		}
		if got := cfg.EnabledPlugins(); len(got) != 0 {
			t.Fatalf("EnabledPlugins() = %v, want empty", got)
		}
	})

	t.Run("monitor and wol", func(t *testing.T) {
		yaml := "data_dir: /var/lib/raspagent\nplugins:\n  monitor: true\n  wol:\n    interface: eth0\n"
		cfg, err := readConfig(strings.NewReader(yaml))
		if err != nil {
			t.Fatalf("readConfig failed: %v", err)
		}
		if !cfg.Plugins.Monitor {
			t.Errorf("Plugins.Monitor = false, want true")
		}
		if cfg.Plugins.WOL == nil || cfg.Plugins.WOL.Interface != "eth0" {
			t.Errorf("Plugins.WOL = %+v, want interface eth0", cfg.Plugins.WOL)
		}
		if cfg.Plugins.Capture {
			t.Errorf("Plugins.Capture = true, want false")
		}
		if got, want := cfg.EnabledPlugins(), []string{"monitor", "wol"}; !reflect.DeepEqual(got, want) {
			t.Errorf("EnabledPlugins() = %v, want %v", got, want)
		}
	})

	t.Run("wol without interface errors", func(t *testing.T) {
		for _, yaml := range []string{
			"data_dir: /var/lib/raspagent\nplugins:\n  wol: {}\n",
			"data_dir: /var/lib/raspagent\nplugins:\n  wol:\n    interface: \"   \"\n",
		} {
			_, err := readConfig(strings.NewReader(yaml))
			if err == nil || !strings.Contains(err.Error(), "plugins.wol.interface is required") {
				t.Errorf("readConfig(%q) err = %v, want 'plugins.wol.interface is required'", yaml, err)
			}
		}
	})

	t.Run("capture plugin OS check", func(t *testing.T) {
		yaml := "data_dir: /var/lib/raspagent\nplugins:\n  monitor: true\n  wol:\n    interface: eth0\n  capture: true\n"
		cfg, err := readConfig(strings.NewReader(yaml))
		if runtime.GOOS == "linux" {
			if err != nil {
				t.Fatalf("readConfig on linux failed: %v", err)
			}
			if !cfg.Plugins.Capture {
				t.Fatalf("Plugins.Capture = false, want true")
			}
			if got, want := cfg.EnabledPlugins(), []string{"monitor", "wol", "capture"}; !reflect.DeepEqual(got, want) {
				t.Fatalf("EnabledPlugins() = %v, want %v", got, want)
			}
		} else {
			if err == nil || !strings.Contains(err.Error(), "the capture plugin needs Linux") {
				t.Fatalf("readConfig on %s: err = %v, want 'the capture plugin needs Linux'", runtime.GOOS, err)
			}
		}
	})
}
