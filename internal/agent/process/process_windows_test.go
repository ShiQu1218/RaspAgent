package process

import (
	"bytes"
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

func TestStartWithoutConsole(t *testing.T) {
	if os.Getenv("RASPBERRY_CONSOLE_TEST_CHILD") == "1" {
		if hwnd, _, _ := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetConsoleWindow").Call(); hwnd != 0 {
			t.Fatal("background child has a console window")
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestStartWithoutConsole$")
	cmd.Env = append(os.Environ(), "RASPBERRY_CONSOLE_TEST_CHILD=1")
	var output bytes.Buffer
	cmd.Stdout, cmd.Stderr = &output, &output
	stop, err := Start(cmd)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("child: %v %s", err, output.String())
	}
}
