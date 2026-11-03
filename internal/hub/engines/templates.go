package engines

func Templates() []Definition {
	return []Definition{
		{Name: "LM Studio", Host: "pc", Type: "openai-api", Start: "lms server start", Stop: "lms server stop", HealthURL: "http://127.0.0.1:1234/v1/models", APIBase: "http://127.0.0.1:1234/v1", LoadCommand: "lms load {model} --context-length {context} -y", ContextLength: 64000},
		// Replace EDIT_ME with an existing Strata preset before saving.
		{Name: "Strata", Host: "pc", Type: "openai-api", Start: `strata launch --preset "EDIT_ME" --access local --port 8080 --no-tui --yes`, Stop: "strata launch --stop", HealthURL: "http://127.0.0.1:8080/v1/models", APIBase: "http://127.0.0.1:8080/v1"},
		{Name: "Claude Code", Host: "pc", Type: "cli", Start: "claude -p --output-format stream-json --verbose --include-partial-messages"},
		// Local models through Claude Code's tools. Start the model's own engine first, and replace EDIT_ME with a model ID.
		{Name: "Claude Code + LM Studio", Host: "pc", Type: "cli", Start: `$env:ANTHROPIC_BASE_URL='http://127.0.0.1:1234'; $env:ANTHROPIC_AUTH_TOKEN='local'; claude -p --bare --model EDIT_ME --output-format stream-json --verbose --include-partial-messages`},
		{Name: "Claude Code + Strata", Host: "pc", Type: "cli", Start: `$env:ANTHROPIC_BASE_URL='http://127.0.0.1:8080'; $env:ANTHROPIC_AUTH_TOKEN='local'; claude -p --bare --model EDIT_ME --output-format stream-json --verbose --include-partial-messages`},
	}
}
