package session

import (
	"os"
	"os/exec"
	"path/filepath"

	"github.com/ShiQu1218/raspberry-agent/internal/agent/process"
)

func shellCommand(command, dir string) *exec.Cmd {
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	c := exec.Command(shell, "-NoLogo", "-NoProfile", "-NonInteractive", "-Command", "[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false); $ErrorActionPreference = 'Stop'; & { "+command+" }; $raspagentCommandSucceeded = $?; if ($null -ne $LASTEXITCODE) { exit $LASTEXITCODE }; if (-not $raspagentCommandSucceeded) { exit 1 }")
	c.Dir = dir
	return c
}
func startProcess(cmd *exec.Cmd) (func() error, error) { return process.Start(cmd) }
