package mcpserver

import (
	"strings"
	"testing"
)

func TestNodeToolDescriptionsNameTheComputer(t *testing.T) {
	for name := range ToolClasses() {
		got := toolDescription(name, "desk.tail1.ts.net")
		if !strings.Contains(got, "desk.tail1.ts.net") || strings.Contains(got, "%!") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := toolDescription("engine_list", ""); !strings.Contains(got, "stored client policy") {
		t.Errorf("hub wording changed: %q", got)
	}
}
