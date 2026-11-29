// Package report holds the use cases: writing reports and managing tasks.
package report

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/archfill/tsumugi/v2/internal/redact"
	"github.com/archfill/tsumugi/v2/internal/store"
)

// Task statuses.
const (
	StatusInProgress = "in_progress"
	StatusPaused     = "paused"
	StatusDone       = "done"
)

// ErrInvalid wraps input validation failures.
var ErrInvalid = errors.New("invalid input")

func invalid(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, a...))
}

// Service implements the use cases on top of the store.
type Service struct {
	store *store.Store
	now   func() time.Time
}

// New returns a Service.
func New(s *store.Store) *Service {
	return &Service{store: s, now: time.Now}
}

func (s *Service) stamp() string { return s.now().UTC().Format(time.RFC3339) }

func validStatus(st string) bool {
	return st == StatusInProgress || st == StatusPaused || st == StatusDone
}

// Input is the content of a report.
type Input struct {
	Project       string
	SessionID     string
	TaskID        string
	TaskTitle     string
	TaskStatus    string
	Places        []string
	Result        string
	Background    string
	Decisions     string
	Remaining     string
	OpenQuestions string
}

// Written identifies a stored report.
type Written struct {
	ReportID string
	TaskID   string
}

// Write stores a report for agentID, creating the session and task as needed
// and updating the task status.
func (s *Service) Write(ctx context.Context, agentID string, in Input) (Written, error) {
	in.Project = strings.TrimSpace(in.Project)
	in.SessionID = strings.TrimSpace(in.SessionID)
	in.TaskID = strings.TrimSpace(in.TaskID)
	in.TaskTitle = strings.TrimSpace(in.TaskTitle)
	in.Result = strings.TrimSpace(in.Result)
	in.Remaining = strings.TrimSpace(in.Remaining)
	switch {
	case in.Project == "":
		return Written{}, invalid("project is required")
	case in.SessionID == "":
		return Written{}, invalid("session_id is required")
	case (in.TaskID == "") == (in.TaskTitle == ""):
		return Written{}, invalid("give exactly one of task_id (existing task) or task_title (new task)")
	case !validStatus(in.TaskStatus):
		return Written{}, invalid("task_status must be one of in_progress, paused, done")
	case in.Result == "":
		return Written{}, invalid("result is required")
	case in.Remaining == "":
		return Written{}, invalid("remaining is required (write what is left, or that nothing is)")
	}
	// Secrets never reach the database, whatever the sender did.
	in.Project = redact.Redact(in.Project)
	in.TaskTitle = redact.Redact(in.TaskTitle)
	in.Result = redact.Redact(in.Result)
	in.Background = redact.Redact(in.Background)
	in.Decisions = redact.Redact(in.Decisions)
	in.Remaining = redact.Redact(in.Remaining)
	in.OpenQuestions = redact.Redact(in.OpenQuestions)
	places := make([]string, 0, len(in.Places))
	for _, p := range in.Places {
		places = append(places, redact.Redact(p))
	}
	placesJSON, err := json.Marshal(places)
	if err != nil {
		return Written{}, err
	}
	now := s.stamp()
	var out Written
	err = s.store.InTx(ctx, func(tx *store.Tx) error {
		if err := tx.EnsureSession(ctx, in.SessionID, agentID, in.Project, now); err != nil {
			return err
		}
		taskID := in.TaskID
		if taskID == "" {
			id, err := tx.CreateTask(ctx, in.Project, in.TaskTitle, in.TaskStatus, now)
			if err != nil {
				return err
			}
			taskID = id
		} else if err := tx.UpdateTaskStatus(ctx, taskID, in.TaskStatus, now); err != nil {
			return err
		}
		rid, err := tx.InsertReport(ctx, store.Report{
			TaskID: taskID, SessionID: in.SessionID, AgentID: agentID, CreatedAt: now,
			Places: string(placesJSON), Result: in.Result, Background: in.Background,
			Decisions: in.Decisions, Remaining: in.Remaining, OpenQuestions: in.OpenQuestions,
		})
		out = Written{ReportID: rid, TaskID: taskID}
		return err
	})
	switch {
	case errors.Is(err, store.ErrSessionOwner):
		return Written{}, invalid("session_id belongs to another agent")
	case errors.Is(err, store.ErrNotFound):
		return Written{}, invalid("task_id %q does not exist", in.TaskID)
	}
	return out, err
}

// ListTasks lists tasks; with no statuses it returns in_progress and paused ones.
func (s *Service) ListTasks(ctx context.Context, project string, statuses []string) ([]store.TaskWithRemaining, error) {
	if len(statuses) == 0 {
		statuses = []string{StatusInProgress, StatusPaused}
	}
	for _, st := range statuses {
		if !validStatus(st) {
			return nil, invalid("unknown status %q", st)
		}
	}
	return s.store.ListTasks(ctx, strings.TrimSpace(project), statuses)
}

// TaskDetail is a task with its reports, newest first.
type TaskDetail struct {
	Task    store.Task
	Reports []store.Report
}

// GetTask returns a task and its reports.
func (s *Service) GetTask(ctx context.Context, id string) (TaskDetail, error) {
	t, err := s.store.GetTask(ctx, strings.TrimSpace(id))
	if errors.Is(err, store.ErrNotFound) {
		return TaskDetail{}, invalid("task_id %q does not exist", id)
	}
	if err != nil {
		return TaskDetail{}, err
	}
	rs, err := s.store.ReportsForTask(ctx, t.ID)
	if err != nil {
		return TaskDetail{}, err
	}
	return TaskDetail{Task: t, Reports: rs}, nil
}

// SetTaskStatus changes only the status of a task.
func (s *Service) SetTaskStatus(ctx context.Context, id, status string) error {
	if !validStatus(status) {
		return invalid("status must be one of in_progress, paused, done")
	}
	err := s.store.SetTaskStatus(ctx, strings.TrimSpace(id), status, s.stamp())
	if errors.Is(err, store.ErrNotFound) {
		return invalid("task_id %q does not exist", id)
	}
	return err
}

// DefaultSearchLimit is used when no limit is given.
const DefaultSearchLimit = 10

const maxSearchLimit = 100

// Search runs a full-text search over reports and conversation turns.
func (s *Service) Search(ctx context.Context, query, project string, limit int) ([]store.SearchHit, error) {
	terms := strings.Fields(query)
	if len(terms) == 0 {
		return nil, invalid("query is required")
	}
	if limit <= 0 {
		limit = DefaultSearchLimit
	}
	if limit > maxSearchLimit {
		limit = maxSearchLimit
	}
	return s.store.Search(ctx, terms, strings.TrimSpace(project), limit)
}
