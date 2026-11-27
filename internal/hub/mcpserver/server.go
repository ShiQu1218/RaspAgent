package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/ShiQu1218/RaspAgent/internal/hub/ops"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Deps struct {
	Policy   *ops.PolicyDecider
	Runner   *ops.Runner
	Prepare  func(context.Context, ops.Request) (ops.Request, error)
	Execute  func(context.Context, ops.Request) (any, error)
	RunPower func(context.Context, ops.Request) (any, error)
}
type clientKey struct{}

func New(d Deps) http.Handler {
	s := mcp.NewServer(&mcp.Implementation{Name: "RaspAgent", Version: "1"}, nil)
	for name := range ToolClasses() {
		description := "Run " + name + " under the stored client policy"
		switch name {
		case "command_run":
			description = "Run a command on the Windows PC (target pc, PowerShell) or Raspberry Pi (target pi, shell). PC commands require a reachable Windows Agent and signed-in user. Commands follow the stored client policy and may wait for approval on the website."
		case "pc_wake":
			description = "Send a Wake-on-LAN packet to power on the PC and return immediately. To enter BIOS, do NOT wait for system_status pc.state (it only tracks Windows). Call hid_key with repeated Delete/F2 steps (up to 32 steps)—while pc.state is waking, hid_key and screen_capture automatically wait up to 20s for POST USB and HDMI to come up. If either still reports not ready, retry after a few seconds."
		case "system_status":
			description = "Return Windows Agent reachability (pc.state) and, when enabled, CH9329 USB-HID state (hidState). Note: pc.state only tracks the Windows Agent, NOT physical PC power; during BIOS or pre-Windows boot pc.state stays waking/offline/wake-timeout even while the PC is powered on (hidState=='ready' or screen_capture confirms physical power)."
		case "screen_capture":
			description = "Capture the PC's HDMI screen as a JPEG image. Works in BIOS and before Windows boots, even when pc.state is offline, waking, or wake-timeout."
		case "hid_mouse":
			description = "Send an absolute mouse action (move, click, double_click, scroll) to the PC via CH9329 USB-HID. Call screen_capture first. Coordinates x and y are normalized 0..1 for a single display; mouse input may not work in BIOS."
		case "hid_key":
			description = "Send 1 to 32 atomic keyboard steps to the PC via CH9329 USB-HID (works in BIOS and login screen even when pc.state is offline, waking, or wake-timeout). For BIOS entry after pc_wake, send repeated Delete or F2 steps and inspect screen_capture."
		}
		mcp.AddTool(s, &mcp.Tool{Name: name, Description: description, InputSchema: toolSchema(name)}, func(ctx context.Context, _ *mcp.CallToolRequest, args map[string]any) (*mcp.CallToolResult, any, error) {
			id, _ := ctx.Value(clientKey{}).(string)
			if id == "" {
				return nil, nil, ops.ErrDenied
			}
			value, err := call(ctx, d, id, name, args)
			if err != nil {
				return nil, nil, err
			}
			if result, ok := value.(*mcp.CallToolResult); ok {
				return result, nil, nil
			}
			return nil, value, nil
		})
	}
	transport := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		headers := r.Header.Values("Authorization")
		if d.Policy == nil || len(headers) != 1 || !strings.HasPrefix(headers[0], "Bearer ") {
			http.Error(w, "Bearer token required", 401)
			return
		}
		id, err := d.Policy.Authenticate(r.Context(), strings.TrimPrefix(headers[0], "Bearer "))
		if err != nil {
			http.Error(w, "Invalid bearer token", 401)
			return
		}
		if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
			http.Error(w, "MCP streaming unavailable", 500)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		transport.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), clientKey{}, id)))
	})
}
func toolSchema(name string) json.RawMessage {
	properties := map[string]any{}
	required := []string{}
	add := func(key string, schema map[string]any, needed bool) {
		properties[key] = schema
		if needed {
			required = append(required, key)
		}
	}
	str := func(key string, needed bool) {
		add(key, map[string]any{"type": "string", "minLength": 1, "maxLength": 65536}, needed)
	}
	switch name {
	case "command_run":
		add("target", map[string]any{"type": "string", "enum": []string{"pc", "pi"}}, true)
		str("command", true)
	case "engine_start", "engine_stop", "engine_delete":
		str("id", true)
	case "engine_upsert":
		str("id", false)
		for _, key := range []string{"name", "host", "type", "start"} {
			str(key, true)
		}
		for _, key := range []string{"stop", "health_url", "api_base", "working_dir"} {
			add(key, map[string]any{"type": "string"}, false)
		}
	case "files_list":
		str("share", false)
		add("path", map[string]any{"type": "string"}, false)
	case "files_read", "files_delete", "files_upload", "files_overwrite":
		str("share", true)
		str("path", true)
		if name == "files_upload" || name == "files_overwrite" {
			add("content", map[string]any{"type": "string", "contentEncoding": "base64", "maxLength": 1400000}, true)
		}
	case "hid_mouse":
		add("action", map[string]any{"type": "string", "enum": []string{"move", "click", "double_click", "scroll"}}, true)
		add("button", map[string]any{"type": "string", "enum": []string{"left", "right", "middle"}}, false)
		add("x", map[string]any{"type": "number", "minimum": 0, "maximum": 1}, true)
		add("y", map[string]any{"type": "number", "minimum": 0, "maximum": 1}, true)
		add("wheel", map[string]any{"type": "integer", "minimum": -12, "maximum": 12}, false)
	case "hid_key":
		add("steps", map[string]any{
			"type":     "array",
			"minItems": 1,
			"maxItems": 32,
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"key"},
				"properties": map[string]any{
					"key": map[string]any{"type": "string", "minLength": 1, "maxLength": 32},
					"modifiers": map[string]any{
						"type":     "array",
						"maxItems": 4,
						"items":    map[string]any{"type": "string", "enum": []string{"ctrl", "shift", "alt", "meta"}},
					},
				},
			},
		}, true)
	}
	raw, err := json.Marshal(map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false})
	if err != nil {
		panic(err)
	}
	return raw
}
