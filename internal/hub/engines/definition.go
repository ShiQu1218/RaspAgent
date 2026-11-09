package engines

type Definition struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Host          string `json:"host"`
	ComputerID    int64  `json:"computerId,omitempty"`
	Type          string `json:"type"`
	Start         string `json:"start"`
	Stop          string `json:"stop"`
	HealthURL     string `json:"health_url"`
	APIBase       string `json:"api_base"`
	WorkingDir    string `json:"working_dir"`
	ModelsCommand string `json:"models_command,omitempty"`
	LoadCommand   string `json:"load_command,omitempty"`
	ContextLength int    `json:"context_length,omitempty"`
}
