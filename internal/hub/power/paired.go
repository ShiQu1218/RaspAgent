package power

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"github.com/ShiQu1218/raspberry-agent/internal/agentproto"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/agentclient"
	"github.com/ShiQu1218/raspberry-agent/internal/hub/store"
)

func pairedAgent(s *store.Store) func(context.Context) (Agent, string, error) {
	var previousURL, previousToken string
	var client *agentclient.Client
	return func(ctx context.Context) (Agent, string, error) {
		var mac, url string
		err := s.DB.QueryRowContext(ctx, "SELECT mac,agent_url FROM agent_pairing WHERE id=1").Scan(&mac, &url)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, "", ErrUnpaired
		}
		if err != nil {
			return nil, "", fmt.Errorf("load paired Agent: %w", err)
		}
		if _, err := magicPacket(mac); err != nil {
			return nil, "", err
		}
		if err := agentproto.ValidateURL(url); err != nil {
			return nil, "", err
		}
		data, err := os.ReadFile(s.AgentTokenPath())
		if err != nil {
			return nil, "", fmt.Errorf("read Agent token: %w", err)
		}
		var secret struct {
			Token string `json:"token"`
		}
		if err := json.Unmarshal(data, &secret); err != nil {
			return nil, "", errors.New("invalid Agent token file")
		}
		if secret.Token == "" {
			return nil, "", errors.New("Agent token is missing")
		}
		if client == nil || previousURL != url || previousToken != secret.Token {
			client = agentclient.New(url, secret.Token)
			previousURL, previousToken = url, secret.Token
		}
		return client, mac, nil
	}
}
