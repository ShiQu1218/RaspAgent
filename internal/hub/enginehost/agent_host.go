package enginehost

import (
	"github.com/ShiQu1218/raspberry-agent/internal/agent/session"
	"github.com/ShiQu1218/raspberry-agent/internal/agentproto"
)

type AgentHost struct{ *session.Client }

func NewAgentHost(baseURL, token string) (*AgentHost, error) {
	if err := agentproto.ValidateURL(baseURL); err != nil {
		return nil, err
	}
	return &AgentHost{session.NewClient(baseURL, token, nil)}, nil
}

var _ Host = (*AgentHost)(nil)
