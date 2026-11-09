package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

func ToolClasses() map[string]ops.Class {
	return map[string]ops.Class{
		"system_status": ops.Read, "metrics_get": ops.Read, "engine_list": ops.Read, "files_list": ops.Read, "files_read": ops.Read,
		"screen_capture": ops.Control, "pc_wake": ops.Control, "engine_start": ops.Control, "engine_stop": ops.Control, "files_upload": ops.Control,
		"pc_shutdown": ops.HighRisk, "pc_reboot": ops.HighRisk, "files_overwrite": ops.HighRisk, "files_delete": ops.HighRisk, "command_run": ops.HighRisk,
		"engine_upsert": ops.EngineConfig, "engine_delete": ops.EngineConfig,
	}
}

var toolPurpose = map[string]string{
	"system_status":   "Report whether %s is online, its operating system and its RaspAgent version.",
	"metrics_get":     "Read CPU, memory, disk and GPU use of %s.",
	"engine_list":     "List the local model servers (engines) configured on %s.",
	"engine_start":    "Start a local model server configured on %s.",
	"engine_stop":     "Stop a local model server running on %s.",
	"engine_upsert":   "Create or change a local model server definition on %s.",
	"engine_delete":   "Delete a local model server definition on %s.",
	"files_list":      "List the shared folders of %s, or the files in one of them.",
	"files_read":      "Read a file (base64, at most 1 MiB) from a shared folder of %s.",
	"files_upload":    "Create a new file (base64, at most 1 MiB) in a shared folder of %s.",
	"files_overwrite": "Replace a file (base64, at most 1 MiB) in a shared folder of %s.",
	"files_delete":    "Delete a file in a shared folder of %s.",
	"command_run":     "Run a command on %s (PowerShell on Windows, sh on Linux) and return its output. Use target \"pc\".",
	"screen_capture":  "Capture the screen of the computer wired to the HDMI capture card of %s.",
	"pc_wake":         "Wake the computer paired to %s.",
	"pc_shutdown":     "Shut down %s.",
	"pc_reboot":       "Restart %s.",
}

func toolDescription(name, computer string) string {
	if computer == "" {
		if name == "command_run" {
			return "Run a command on the Windows PC (target pc, PowerShell) or Raspberry Pi (target pi, shell). PC commands require a reachable Windows Agent and signed-in user. Commands follow the stored client policy and may wait for approval on the website."
		}
		return "Run " + name + " under the stored client policy"
	}
	return fmt.Sprintf(toolPurpose[name], computer)
}

func call(ctx context.Context, d Deps, id, name string, args map[string]any) (any, error) {
	class, ok := ToolClasses()[name]
	if !ok || d.Execute == nil || d.Runner == nil {
		return nil, ops.ErrDenied
	}
	r := ops.Request{Actor: ops.Actor{Kind: "ai", ID: id}, Op: name, Class: class, Target: "hub", Params: args}
	switch {
	case name == "screen_capture" || strings.HasPrefix(name, "pc_") || strings.HasPrefix(name, "files_"):
		r.Target = "pc"
	case name == "command_run":
		target, _ := args["target"].(string)
		command, _ := args["command"].(string)
		if target == "" && d.Computer != "" {
			// A node operates only itself, so the target is implied.
			target = "pc"
		}
		if target != "pc" && target != "pi" || strings.TrimSpace(command) == "" || len(command) > 65536 || strings.ContainsRune(command, 0) {
			return nil, errors.New("valid target and command are required")
		}
		r.Target = target
	}
	if d.Prepare != nil {
		var err error
		r, err = d.Prepare(ctx, r)
		if err != nil {
			return nil, err
		}
	}
	// The power manager owns its runner so each command is authorized and audited once.
	if strings.HasPrefix(name, "pc_") && d.RunPower != nil {
		return d.RunPower(ctx, r)
	}
	return d.Runner.Run(ctx, r, func(ctx context.Context) (any, error) { return d.Execute(ctx, r) })
}
