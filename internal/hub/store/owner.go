package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

var ErrOwnerExists = errors.New("a different owner is already recorded")

func (s *Store) Owner(ctx context.Context) (string, error) {
	var login string
	err := s.DB.QueryRowContext(ctx, "SELECT login FROM hub_owner WHERE id = 1").Scan(&login)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read owner: %w", err)
	}
	return login, nil
}

func (s *Store) RecordOwner(ctx context.Context, login string) error {
	if strings.TrimSpace(login) == "" || strings.TrimSpace(login) != login {
		return errors.New("a nonempty login without surrounding whitespace is required")
	}
	if _, err := s.DB.ExecContext(ctx, "INSERT INTO hub_owner (id, login) VALUES (1, ?) ON CONFLICT (id) DO NOTHING", login); err != nil {
		return fmt.Errorf("record owner: %w", err)
	}
	owner, err := s.Owner(ctx)
	if err != nil {
		return err
	}
	if owner != login {
		return ErrOwnerExists
	}
	return nil
}
