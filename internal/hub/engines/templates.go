package engines

import "runtime"

func Templates() []Definition {
	return TemplatesForOS(runtime.GOOS)
}

func TemplatesForOS(goos string) []Definition {
	modelsCommand := "lms ls --llm --json | sed -n 's/.*\"modelKey\"[[:space:]]*:[[:space:]]*\"\\([^\"]*\\)\".*/\\1/p'"
	if goos == "windows" {
		modelsCommand = "lms ls --llm --json | ConvertFrom-Json | ForEach-Object { $_.modelKey }"
	}
	return []Definition{
		{Name: "LM Studio", Host: "pc", Type: "openai-api", Start: "lms server start", Stop: "lms server stop", HealthURL: "http://127.0.0.1:1234/v1/models", APIBase: "http://127.0.0.1:1234/v1", ModelsCommand: modelsCommand, LoadCommand: "lms load {model} --context-length {context} -y", ContextLength: 64000},
		// Replace EDIT_ME with an existing Strata preset before saving.
		{Name: "Strata", Host: "pc", Type: "openai-api", Start: `strata launch --preset "EDIT_ME" --access local --port 8080 --no-tui --yes`, Stop: "strata launch --stop", HealthURL: "http://127.0.0.1:8080/v1/models", APIBase: "http://127.0.0.1:8080/v1"},
	}
}
