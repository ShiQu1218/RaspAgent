package main

import "testing"

func TestRejectsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"helper"}, {"service", "extra"}, {"pair"}, {"pair", "https://hub.example.ts.net"}} {
		if err := run(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
}
