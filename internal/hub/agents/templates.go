package agents

import "runtime"

func Templates() []Definition {
	return TemplatesForOS(runtime.GOOS)
}

func TemplatesForOS(goos string) []Definition {
	return []Definition{
		{Name: "Claude Code", Host: "pc", Start: "npx --yes @agentclientprotocol/claude-agent-acp@0.100.0"},
		{Name: "Claude Code + local model", Host: "pc", Start: "npx --yes @agentclientprotocol/claude-agent-acp@0.100.0", LocalModelEnv: map[string]string{"ANTHROPIC_BASE_URL": "{apiRoot}", "ANTHROPIC_AUTH_TOKEN": "local", "ANTHROPIC_MODEL": "{model}"}},
		{Name: "Hermes", Host: "pc", Start: "hermes acp", LocalModelEnv: map[string]string{"HERMES_INFERENCE_PROVIDER": "custom", "CUSTOM_BASE_URL": "{apiBase}", "HERMES_MODEL": "{model}"}},
	}
}
