package session

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func TestDetachHelperConsole(t *testing.T) {
	if os.Getenv("RASPBERRY_DETACH_CONSOLE_TEST") != "1" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDetachHelperConsole$")
		cmd.Env = append(os.Environ(), "RASPBERRY_DETACH_CONSOLE_TEST=1")
		cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NEW_CONSOLE, HideWindow: true}
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("child: %v\n%s", err, output)
		}
		return
	}
	if cp, _ := windows.GetConsoleCP(); cp == 0 {
		t.Fatal("test child must start with a console")
	}
	for i := 0; i < 2; i++ {
		if err := detachConsole(); err != nil {
			t.Fatal(err)
		}
		if cp, _ := windows.GetConsoleCP(); cp != 0 {
			t.Fatal("helper is still attached to a console")
		}
	}
}

func TestWindowsHelperPipe(t *testing.T) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := user.User.Sid.String()
	if got := pipeACL(sid); got != "D:P(A;;GA;;;SY)(A;;GA;;;"+sid+")" {
		t.Fatalf("unexpected ACL")
	}
	name := fmt.Sprintf(`\\.\pipe\RaspberryAgent-test-%d-%d`, os.Getpid(), time.Now().UnixNano())
	listener, err := winio.ListenPipe(name, &winio.PipeConfig{SecurityDescriptor: pipeACL(sid)})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- serveHelper(ctx, listener) }()
	c := NewClient("http://pipe", "", &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return dialHelper(ctx, sid, name) }})
	result, err := c.RunCommand(context.Background(), "echo pipe", 5*time.Second)
	if err != nil || strings.TrimSpace(result.Stdout) != "pipe" {
		t.Fatalf("%+v %v", result, err)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
