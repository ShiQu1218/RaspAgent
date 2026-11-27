package mcpserver

import (
	"context"
	"errors"
	"strings"

	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
)

func ToolClasses() map[string]ops.Class {
	return map[string]ops.Class{
		"system_status": ops.Read, "metrics_get": ops.Read, "engine_list": ops.Read, "files_list": ops.Read, "files_read": ops.Read,
		"screen_capture": ops.Control, "pc_wake": ops.Control, "engine_start": ops.Control, "engine_stop": ops.Control, "files_upload": ops.Control,
		"pc_shutdown": ops.HighRisk, "pc_reboot": ops.HighRisk, "files_overwrite": ops.HighRisk, "files_delete": ops.HighRisk, "command_run": ops.HighRisk,
		"hid_mouse": ops.HighRisk, "hid_key": ops.HighRisk,
		"engine_upsert": ops.EngineConfig, "engine_delete": ops.EngineConfig,
	}
}
func call(ctx context.Context, d Deps, id, name string, args map[string]any) (any, error) {
	class, ok := ToolClasses()[name]
	if !ok || d.Execute == nil || d.Runner == nil {
		return nil, ops.ErrDenied
	}
	r := ops.Request{Actor: ops.Actor{Kind: "ai", ID: id}, Op: name, Class: class, Target: "hub", Params: args}
	switch {
	case name == "screen_capture" || strings.HasPrefix(name, "hid_") || strings.HasPrefix(name, "pc_") || strings.HasPrefix(name, "files_"):
		r.Target = "pc"
	case name == "command_run":
		target, _ := args["target"].(string)
		command, _ := args["command"].(string)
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
