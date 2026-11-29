package store

import (
	"context"
	"database/sql"
	"errors"
)

// Session is one harness session.
type Session struct {
	ID        string
	AgentID   string
	Project   string
	StartedAt string
}

// GetSession returns one session.
func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	var x Session
	err := s.db.QueryRowContext(ctx,
		`SELECT id, agent_id, project, started_at FROM sessions WHERE id = ?`, id).
		Scan(&x.ID, &x.AgentID, &x.Project, &x.StartedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, ErrNotFound
	}
	return x, err
}

// SessionReport is a report written in a session, with its task's title.
type SessionReport struct {
	ID        string
	TaskID    string
	TaskTitle string
	CreatedAt string
}

// ReportsForSession returns the reports written in the session, oldest first.
func (s *Store) ReportsForSession(ctx context.Context, sessionID string) ([]SessionReport, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT r.id, r.task_id, t.title, r.created_at
		 FROM reports r JOIN tasks t ON t.id = r.task_id
		 WHERE r.session_id = ? ORDER BY r.id`, sessionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SessionReport
	for rows.Next() {
		var x SessionReport
		if err := rows.Scan(&x.ID, &x.TaskID, &x.TaskTitle, &x.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ListProjects returns every project name that appears on a task or a session.
func (s *Store) ListProjects(ctx context.Context) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT project FROM tasks UNION SELECT project FROM sessions ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// AgentCounts are the raw numbers behind the experiment's /stats page.
type AgentCounts struct {
	Sessions int
	Turns    int
	Reports  int
	// ReportLens holds, per report, the characters of its five text fields.
	ReportLens []int
	StopChecks int
	Blocked    int
	// Followed counts blocked checks after which the same session wrote a
	// report before its next Stop check (or any time later if none came).
	Followed int
}

// StatsSince counts per agent what happened at or after since (an RFC 3339
// UTC string; empty means all time). Agents with no activity are absent.
func (s *Store) StatsSince(ctx context.Context, since string) (map[string]*AgentCounts, error) {
	out := map[string]*AgentCounts{}
	get := func(id string) *AgentCounts {
		c := out[id]
		if c == nil {
			c = &AgentCounts{}
			out[id] = c
		}
		return c
	}
	count := func(query string, set func(*AgentCounts, int)) error {
		rows, err := s.db.QueryContext(ctx, query, since)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var n int
			if err := rows.Scan(&id, &n); err != nil {
				return err
			}
			set(get(id), n)
		}
		return rows.Err()
	}
	if err := count(`SELECT agent_id, COUNT(*) FROM sessions WHERE started_at >= ? GROUP BY agent_id`,
		func(c *AgentCounts, n int) { c.Sessions = n }); err != nil {
		return nil, err
	}
	if err := count(`SELECT s.agent_id, COUNT(*) FROM turns t JOIN sessions s ON s.id = t.session_id
	                 WHERE t.created_at >= ? GROUP BY s.agent_id`,
		func(c *AgentCounts, n int) { c.Turns = n }); err != nil {
		return nil, err
	}
	if err := count(`SELECT s.agent_id, COUNT(*) FROM stop_checks c JOIN sessions s ON s.id = c.session_id
	                 WHERE c.created_at >= ? GROUP BY s.agent_id`,
		func(c *AgentCounts, n int) { c.StopChecks = n }); err != nil {
		return nil, err
	}
	if err := count(`SELECT s.agent_id, COUNT(*) FROM stop_checks c JOIN sessions s ON s.id = c.session_id
	                 WHERE c.created_at >= ? AND c.blocked = 1 GROUP BY s.agent_id`,
		func(c *AgentCounts, n int) { c.Blocked = n }); err != nil {
		return nil, err
	}
	// IDs are ULIDs from one generator, so they order stop checks and reports
	// in time.
	if err := count(`SELECT s.agent_id, COUNT(*) FROM stop_checks c JOIN sessions s ON s.id = c.session_id
	                 WHERE c.created_at >= ? AND c.blocked = 1
	                   AND EXISTS (SELECT 1 FROM reports r
	                               WHERE r.session_id = c.session_id AND r.id > c.id
	                                 AND (r.id < (SELECT MIN(c2.id) FROM stop_checks c2
	                                              WHERE c2.session_id = c.session_id AND c2.id > c.id)
	                                      OR NOT EXISTS (SELECT 1 FROM stop_checks c3
	                                                     WHERE c3.session_id = c.session_id AND c3.id > c.id)))
	                 GROUP BY s.agent_id`,
		func(c *AgentCounts, n int) { c.Followed = n }); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		`SELECT agent_id, length(result) + length(background) + length(decisions) + length(remaining) + length(open_questions)
		 FROM reports WHERE created_at >= ? ORDER BY id`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		c := get(id)
		c.Reports++
		c.ReportLens = append(c.ReportLens, n)
	}
	return out, rows.Err()
}
