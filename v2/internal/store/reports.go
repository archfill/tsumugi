package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Task is a unit of work reported on.
type Task struct {
	ID        string
	Project   string
	Title     string
	Status    string
	CreatedAt string
	UpdatedAt string
}

// Report is one report written by an agent about a task.
type Report struct {
	ID            string
	TaskID        string
	SessionID     string
	AgentID       string
	CreatedAt     string
	Places        string // JSON array
	Result        string
	Background    string
	Decisions     string
	Remaining     string
	OpenQuestions string
}

// TaskWithRemaining is a task with the remaining text of its latest report.
type TaskWithRemaining struct {
	Task
	Remaining       string
	LastReportAt    string
	LastReportAgent string
}

// ErrSessionOwner is returned when a session belongs to another agent.
var ErrSessionOwner = errors.New("session belongs to another agent")

// Tx is a write transaction.
type Tx struct{ tx *sql.Tx }

// InTx runs fn in a write transaction, committing if fn returns nil.
func (s *Store) InTx(ctx context.Context, fn func(*Tx) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	if err := fn(&Tx{tx}); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}

// EnsureSession creates the session for agentID if missing. It returns
// ErrSessionOwner if the session ID exists under another agent.
func (t *Tx) EnsureSession(ctx context.Context, id, agentID, project, now string) error {
	var owner string
	err := t.tx.QueryRowContext(ctx, `SELECT agent_id FROM sessions WHERE id = ?`, id).Scan(&owner)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		_, err = t.tx.ExecContext(ctx,
			`INSERT INTO sessions (id, agent_id, project, started_at) VALUES (?, ?, ?, ?)`,
			id, agentID, project, now)
		return err
	case err != nil:
		return err
	case owner != agentID:
		return ErrSessionOwner
	}
	return nil
}

// CreateTask inserts a new task.
func (t *Tx) CreateTask(ctx context.Context, project, title, status, now string) (string, error) {
	id := NewID()
	_, err := t.tx.ExecContext(ctx,
		`INSERT INTO tasks (id, project, title, status, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		id, project, title, status, now, now)
	return id, err
}

// UpdateTaskStatus sets the status. It returns ErrNotFound if the task does not exist.
func (t *Tx) UpdateTaskStatus(ctx context.Context, id, status, now string) error {
	res, err := t.tx.ExecContext(ctx, `UPDATE tasks SET status = ?, updated_at = ? WHERE id = ?`, status, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// InsertReport stores a report and returns its ID.
func (t *Tx) InsertReport(ctx context.Context, r Report) (string, error) {
	r.ID = NewID()
	_, err := t.tx.ExecContext(ctx,
		`INSERT INTO reports (id, task_id, session_id, agent_id, created_at, places, result, background, decisions, remaining, open_questions)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.TaskID, r.SessionID, r.AgentID, r.CreatedAt, r.Places, r.Result, r.Background, r.Decisions, r.Remaining, r.OpenQuestions)
	return r.ID, err
}

// SetTaskStatus updates only the status of a task.
func (s *Store) SetTaskStatus(ctx context.Context, id, status, now string) error {
	return s.InTx(ctx, func(t *Tx) error { return t.UpdateTaskStatus(ctx, id, status, now) })
}

// GetTask returns one task.
func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	var t Task
	err := s.db.QueryRowContext(ctx,
		`SELECT id, project, title, status, created_at, updated_at FROM tasks WHERE id = ?`, id).
		Scan(&t.ID, &t.Project, &t.Title, &t.Status, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	return t, err
}

// ListTasks returns tasks filtered by project (if non-empty) and statuses,
// most recently updated first, with the latest report's remaining text.
func (s *Store) ListTasks(ctx context.Context, project string, statuses []string) ([]TaskWithRemaining, error) {
	return s.ListTasksByAgent(ctx, project, statuses, "")
}

// ListTasksByAgent is ListTasks restricted, when agentID is non-empty, to
// tasks that agent has written at least one report for. Empty statuses means
// every status.
func (s *Store) ListTasksByAgent(ctx context.Context, project string, statuses []string, agentID string) ([]TaskWithRemaining, error) {
	q := `SELECT t.id, t.project, t.title, t.status, t.created_at, t.updated_at,
	        COALESCE(r.remaining, ''), COALESCE(r.created_at, ''), COALESCE(r.agent_id, '')
	      FROM tasks t
	      LEFT JOIN reports r ON r.id = (SELECT id FROM reports WHERE task_id = t.id ORDER BY id DESC LIMIT 1)
	      WHERE 1 = 1`
	var args []any
	if project != "" {
		q += ` AND t.project = ?`
		args = append(args, project)
	}
	if agentID != "" {
		q += ` AND EXISTS (SELECT 1 FROM reports x WHERE x.task_id = t.id AND x.agent_id = ?)`
		args = append(args, agentID)
	}
	if len(statuses) > 0 {
		q += ` AND t.status IN (?` + strings.Repeat(`, ?`, len(statuses)-1) + `)`
		for _, st := range statuses {
			args = append(args, st)
		}
	}
	q += ` ORDER BY t.updated_at DESC, t.id DESC`
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TaskWithRemaining
	for rows.Next() {
		var x TaskWithRemaining
		if err := rows.Scan(&x.ID, &x.Project, &x.Title, &x.Status, &x.CreatedAt, &x.UpdatedAt,
			&x.Remaining, &x.LastReportAt, &x.LastReportAgent); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ReportsForTask returns the task's reports, newest first.
func (s *Store) ReportsForTask(ctx context.Context, taskID string) ([]Report, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, task_id, session_id, agent_id, created_at, places, result, background, decisions, remaining, open_questions
		 FROM reports WHERE task_id = ? ORDER BY id DESC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Report
	for rows.Next() {
		var r Report
		if err := rows.Scan(&r.ID, &r.TaskID, &r.SessionID, &r.AgentID, &r.CreatedAt, &r.Places,
			&r.Result, &r.Background, &r.Decisions, &r.Remaining, &r.OpenQuestions); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
