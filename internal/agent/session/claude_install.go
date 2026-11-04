package session

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func claudePath(command string) string {
	if runtime.GOOS == "windows" {
		prefix := ""
		if exe, err := os.Executable(); err == nil {
			prefix = strings.ReplaceAll(filepath.Join(filepath.Dir(exe), "node"), "'", "''") + ";"
		}
		return `$env:PATH = '` + prefix + `' + $env:PATH + ';' + $env:USERPROFILE + '\.local\bin'; ` + command
	}
	return `PATH="/usr/local/lib/raspagent/node/bin:$PATH:$HOME/.local/bin"; export PATH; ` + command
}

func (h *Helper) ensureClaude(ctx context.Context, autoInstall bool, installing func()) error {
	h.claudeInstallMu.Lock()
	defer h.claudeInstallMu.Unlock()
	probe := `command -v claude >/dev/null 2>&1`
	install := `installer=$(mktemp) || exit; trap 'rm -f -- "$installer"' EXIT; curl --fail --silent --show-error --location --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 110 https://claude.ai/install.sh -o "$installer" && bash "$installer" stable`
	if runtime.GOOS == "windows" {
		probe = `if (Get-Command claude -CommandType Application -ErrorAction SilentlyContinue) { exit 0 } else { exit 1 }`
		install = `Import-Module ($PSHOME + '\Modules\Microsoft.PowerShell.Utility\Microsoft.PowerShell.Utility.psd1') -Force -ErrorAction Stop; [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12; $installer = (Invoke-WebRequest -UseBasicParsing -Uri 'https://claude.ai/install.ps1' -TimeoutSec 110).Content; & ([scriptblock]::Create($installer)) stable`
	}
	result, err := h.runCommand(ctx, claudePath(probe), "", 20*time.Second)
	if err != nil {
		return err
	}
	if result.TimedOut {
		return errors.New("Claude Code installation check timed out")
	}
	if result.ExitCode == 0 {
		return nil
	}
	if !autoInstall {
		return errors.New("Claude Code is not installed; sign in, test or start a task to install it")
	}
	if installing != nil {
		installing()
	}
	result, err = h.runCommand(ctx, claudePath(install), "", 120*time.Second)
	if err != nil {
		return err
	}
	if result.TimedOut {
		return errors.New("Claude Code installation timed out; check the host's network connection")
	}
	if result.ExitCode != 0 {
		return fmt.Errorf("Claude Code installation failed (exit %d); check network access, free disk space and execution-account permissions", result.ExitCode)
	}
	result, err = h.runCommand(ctx, claudePath(`claude --version`), "", 20*time.Second)
	if err != nil {
		return err
	}
	if result.TimedOut || result.ExitCode != 0 {
		return errors.New("Claude Code was installed but could not run under the execution account")
	}
	return nil
}
