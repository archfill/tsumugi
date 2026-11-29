package store

import (
	"context"
	"database/sql"
	"errors"
)

// Agent is one harness on one device.
type Agent struct {
	ID        string
	Harness   string
	Device    string
	CreatedAt string
	RevokedAt string // empty when active
}

// ErrNotFound is returned when a row does not exist.
var ErrNotFound = errors.New("not found")

// InsertAgent stores a new agent with the sha256 hex of its token.
func (s *Store) InsertAgent(ctx context.Context, harness, device, tokenHash string) (Agent, error) {
	a := Agent{ID: NewID(), Harness: harness, Device: device, CreatedAt: Now()}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO agents (id, harness, device, token_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
		a.ID, a.Harness, a.Device, tokenHash, a.CreatedAt)
	return a, err
}

// ActiveAgentByTokenHash returns the non-revoked agent owning the token hash.
func (s *Store) ActiveAgentByTokenHash(ctx context.Context, tokenHash string) (Agent, error) {
	var a Agent
	err := s.db.QueryRowContext(ctx,
		`SELECT id, harness, device, created_at FROM agents WHERE token_hash = ? AND revoked_at IS NULL`,
		tokenHash).Scan(&a.ID, &a.Harness, &a.Device, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	return a, err
}

// ListAgents returns all agents, oldest first.
func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, harness, device, created_at, COALESCE(revoked_at, '') FROM agents ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Agent
	for rows.Next() {
		var a Agent
		if err := rows.Scan(&a.ID, &a.Harness, &a.Device, &a.CreatedAt, &a.RevokedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// RevokeAgent marks the agent revoked. It returns ErrNotFound if no active agent has the ID.
func (s *Store) RevokeAgent(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx,
		`UPDATE agents SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`, Now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}
