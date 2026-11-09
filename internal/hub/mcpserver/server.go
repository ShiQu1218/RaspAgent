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
	// Computer names the machine this server operates; empty keeps the old Hub wording.
	Computer string
}
type clientKey struct{}

func New(d Deps) http.Handler {
	var options *mcp.ServerOptions
	if d.Computer != "" {
		options = &mcp.ServerOptions{Instructions: "Every tool of this server acts on the computer " + d.Computer + ". Calls follow the owner's grant for you on that computer; some wait for approval on its website."}
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "RaspAgent", Version: "1"}, options)
	for name := range ToolClasses() {
		description := toolDescription(name, d.Computer)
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
	}
	raw, err := json.Marshal(map[string]any{"type": "object", "properties": properties, "required": required, "additionalProperties": false})
	if err != nil {
		panic(err)
	}
	return raw
}
