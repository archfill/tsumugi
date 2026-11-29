package store

import (
	"context"
	"database/sql"
	"errors"
)

// Turn is one prompt and its reply within a session.
type Turn struct {
	ID        string
	SessionID string
	Seq       int
	Prompt    string
	Reply     string
	CreatedAt string
}

// AppendTurn adds a turn with the next seq (1, 2, ...) in the session.
func (t *Tx) AppendTurn(ctx context.Context, sessionID, prompt, reply, now string) (int, error) {
	var seq int
	if err := t.tx.QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) + 1 FROM turns WHERE session_id = ?`, sessionID).Scan(&seq); err != nil {
		return 0, err
	}
	_, err := t.tx.ExecContext(ctx,
		`INSERT INTO turns (id, session_id, seq, prompt, reply, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		NewID(), sessionID, seq, prompt, reply, now)
	return seq, err
}

// FillReply puts reply into the session's latest turn if that turn has no
// reply yet; otherwise it appends a turn with an empty prompt.
func (t *Tx) FillReply(ctx context.Context, sessionID, reply, now string) error {
	var id, cur string
	err := t.tx.QueryRowContext(ctx,
		`SELECT id, reply FROM turns WHERE session_id = ? ORDER BY seq DESC LIMIT 1`, sessionID).Scan(&id, &cur)
	switch {
	case errors.Is(err, sql.ErrNoRows) || (err == nil && cur != ""):
		_, err = t.AppendTurn(ctx, sessionID, "", reply, now)
		return err
	case err != nil:
		return err
	}
	_, err = t.tx.ExecContext(ctx, `UPDATE turns SET reply = ? WHERE id = ?`, reply, id)
	return err
}

// UnreportedTurns counts the session's turns created after its last report
// (all turns if it has none).
func (t *Tx) UnreportedTurns(ctx context.Context, sessionID string) (int, error) {
	var n int
	err := t.tx.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM turns WHERE session_id = ?1
		   AND id > COALESCE((SELECT MAX(id) FROM reports WHERE session_id = ?1), '')`, sessionID).Scan(&n)
	return n, err
}

// LastReportedTask returns the task of the session's latest report, or "".
func (t *Tx) LastReportedTask(ctx context.Context, sessionID string) (string, error) {
	var id string
	err := t.tx.QueryRowContext(ctx,
		`SELECT task_id FROM reports WHERE session_id = ? ORDER BY id DESC LIMIT 1`, sessionID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return id, err
}

// InsertStopCheck records one Stop decision.
func (t *Tx) InsertStopCheck(ctx context.Context, sessionID, now string, unreported int, blocked bool) error {
	b := 0
	if blocked {
		b = 1
	}
	_, err := t.tx.ExecContext(ctx,
		`INSERT INTO stop_checks (id, session_id, created_at, unreported_turns, blocked) VALUES (?, ?, ?, ?, ?)`,
		NewID(), sessionID, now, unreported, b)
	return err
}

// TurnsForSession returns the session's turns in order.
func (s *Store) TurnsForSession(ctx context.Context, sessionID string) ([]Turn, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, session_id, seq, prompt, reply, created_at FROM turns WHERE session_id = ? ORDER BY seq`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Turn
	for rows.Next() {
		var x Turn
		if err := rows.Scan(&x.ID, &x.SessionID, &x.Seq, &x.Prompt, &x.Reply, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// StopCheck is a recorded Stop decision.
type StopCheck struct {
	SessionID       string
	CreatedAt       string
	UnreportedTurns int
	Blocked         bool
}

// StopChecksForSession returns the session's Stop decisions in order.
func (s *Store) StopChecksForSession(ctx context.Context, sessionID string) ([]StopCheck, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT session_id, created_at, unreported_turns, blocked FROM stop_checks WHERE session_id = ? ORDER BY id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []StopCheck
	for rows.Next() {
		var x StopCheck
		var b int
		if err := rows.Scan(&x.SessionID, &x.CreatedAt, &x.UnreportedTurns, &b); err != nil {
			return nil, err
		}
		x.Blocked = b == 1
		out = append(out, x)
	}
	return out, rows.Err()
}

// GetAgent returns an agent by ID (revoked or not).
func (s *Store) GetAgent(ctx context.Context, id string) (Agent, error) {
	var a Agent
	err := s.db.QueryRowContext(ctx,
		`SELECT id, harness, device, created_at, COALESCE(revoked_at, '') FROM agents WHERE id = ?`, id).
		Scan(&a.ID, &a.Harness, &a.Device, &a.CreatedAt, &a.RevokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	return a, err
}
