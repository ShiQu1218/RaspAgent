package enginehost

import (
	"context"
	"reflect"
	"testing"
)

func TestPiHostUsesExecUser(t *testing.T) {
	c := piCommand("echo 'hello'", "/tmp/test directory")
	want := []string{"sudo", "-n", "-u", "raspagent-exec", "--"}
	if !reflect.DeepEqual(c.Args[:5], want) {
		t.Fatalf("%q", c.Args)
	}
	if c.Dir != "" {
		t.Fatal("working directory must be entered after dropping privileges")
	}
}

func TestHostsImplementInterface(t *testing.T) {
	pi := NewPiHost()
	defer pi.Close()
	status, err := pi.Status(context.Background(), "missing")
	if err != nil || status.State != "stopped" {
		t.Fatalf("%+v %v", status, err)
	}
	if _, err := NewAgentHost("http://127.0.0.1:8765", "token"); err == nil {
		t.Fatal("accepted non-tailnet Agent")
	}
	if _, err := NewAgentHost("http://100.64.0.1:8765", "token"); err != nil {
		t.Fatal(err)
	}
	command := pi.AttachmentCommand(context.Background(), "upload", "/home/raspagent-exec", "attachments", "a.txt")
	if !reflect.DeepEqual(command.Args[:5], []string{"sudo", "-n", "-u", "raspagent-exec", "--"}) || command.Args[6] != "attachment" {
		t.Fatalf("attachment must run as exec user: %q", command.Args)
	}
}
