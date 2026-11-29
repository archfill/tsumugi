// Package mcpserver defines the MCP tools and hands their input to the report use cases.
package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/archfill/tsumugi/v2/internal/auth"
	"github.com/archfill/tsumugi/v2/internal/report"
	"github.com/archfill/tsumugi/v2/internal/store"
)

const reportDescription = `Write a report to the shared channel so other agents (other devices, other harnesses) and your future sessions can pick the work up.
One report per session per task. The sender is decided by your token; do not name yourself.
Writing rules:
- Convert relative dates ("yesterday") to absolute dates.
- Keep proper nouns and numbers as they are.
- Write changes as "from X to Y".
- Quote the user's words when they changed direction.
- Never write secrets (tokens, passwords, keys).
- Assume the reader shares your instructions and settings; write only what your experience added.
Fields: result and remaining are required. background is the path taken, decisions are what was decided and the constraints, open_questions are unresolved questions.
Give task_id to report on an existing task, or task_title to start a new one (exactly one of them). task_status is in_progress, paused or done.`

// New returns the MCP server with all tools registered.
func New(svc *report.Service) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "tsumugi", Version: "2.0.0"}, nil)
	h := &handlers{svc: svc}
	mcp.AddTool(s, &mcp.Tool{Name: "report", Description: reportDescription}, h.report)
	mcp.AddTool(s, &mcp.Tool{Name: "list_tasks", Description: "List tasks with the remaining work from each task's latest report. Defaults to in_progress and paused tasks."}, h.listTasks)
	mcp.AddTool(s, &mcp.Tool{Name: "get_task", Description: "Get a task and all its reports, newest first."}, h.getTask)
	mcp.AddTool(s, &mcp.Tool{Name: "search", Description: "Full-text search over reports and conversation turns. Whitespace-separated words are ANDed."}, h.search)
	mcp.AddTool(s, &mcp.Tool{Name: "set_task_status", Description: "Change only the status of a task (in_progress, paused, done)."}, h.setTaskStatus)
	return s
}

// Handler returns the Streamable HTTP handler for the server. It expects
// auth.Middleware to have run so that the agent is in the request context.
func Handler(s *mcp.Server) http.Handler {
	return mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true})
}

type handlers struct{ svc *report.Service }

var errNoAgent = errors.New("unauthenticated")

type reportIn struct {
	Project       string   `json:"project" jsonschema:"git origin URL, or the cwd if there is no origin"`
	SessionID     string   `json:"session_id" jsonschema:"the harness session ID"`
	TaskID        string   `json:"task_id,omitempty" jsonschema:"existing task to report on (exclusive with task_title)"`
	TaskTitle     string   `json:"task_title,omitempty" jsonschema:"title of a new task (exclusive with task_id)"`
	TaskStatus    string   `json:"task_status" jsonschema:"in_progress, paused or done"`
	Places        []string `json:"places,omitempty" jsonschema:"related files, hosts, URLs, procedures"`
	Result        string   `json:"result" jsonschema:"what was achieved"`
	Background    string   `json:"background,omitempty" jsonschema:"how it went; quote turning-point user words"`
	Decisions     string   `json:"decisions,omitempty" jsonschema:"what was decided, and constraints to keep"`
	Remaining     string   `json:"remaining" jsonschema:"what is left and the next step"`
	OpenQuestions string   `json:"open_questions,omitempty" jsonschema:"unresolved questions"`
}

type reportOut struct {
	ReportID string `json:"report_id"`
	TaskID   string `json:"task_id"`
}

func (h *handlers) report(ctx context.Context, _ *mcp.CallToolRequest, in reportIn) (*mcp.CallToolResult, reportOut, error) {
	a, ok := auth.AgentFrom(ctx)
	if !ok {
		return nil, reportOut{}, errNoAgent
	}
	w, err := h.svc.Write(ctx, a.ID, report.Input{
		Project: in.Project, SessionID: in.SessionID, TaskID: in.TaskID, TaskTitle: in.TaskTitle,
		TaskStatus: in.TaskStatus, Places: in.Places, Result: in.Result, Background: in.Background,
		Decisions: in.Decisions, Remaining: in.Remaining, OpenQuestions: in.OpenQuestions,
	})
	if err != nil {
		return nil, reportOut{}, err
	}
	return nil, reportOut{ReportID: w.ReportID, TaskID: w.TaskID}, nil
}

type taskView struct {
	ID        string `json:"id"`
	Project   string `json:"project"`
	Title     string `json:"title"`
	Status    string `json:"status"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
}

func viewTask(t store.Task) taskView {
	return taskView{t.ID, t.Project, t.Title, t.Status, t.CreatedAt, t.UpdatedAt}
}

type listTasksIn struct {
	Project string   `json:"project,omitempty" jsonschema:"only this project"`
	Status  []string `json:"status,omitempty" jsonschema:"statuses to include (default in_progress and paused)"`
}

type listedTask struct {
	taskView
	Remaining    string `json:"remaining"`
	LastReportAt string `json:"last_report_at,omitempty"`
}

type listTasksOut struct {
	Tasks []listedTask `json:"tasks"`
}

func (h *handlers) listTasks(ctx context.Context, _ *mcp.CallToolRequest, in listTasksIn) (*mcp.CallToolResult, listTasksOut, error) {
	ts, err := h.svc.ListTasks(ctx, in.Project, in.Status)
	if err != nil {
		return nil, listTasksOut{}, err
	}
	out := listTasksOut{Tasks: make([]listedTask, 0, len(ts))}
	for _, t := range ts {
		out.Tasks = append(out.Tasks, listedTask{viewTask(t.Task), t.Remaining, t.LastReportAt})
	}
	return nil, out, nil
}

type getTaskIn struct {
	TaskID string `json:"task_id"`
}

type reportView struct {
	ID            string   `json:"id"`
	SessionID     string   `json:"session_id"`
	AgentID       string   `json:"agent_id"`
	CreatedAt     string   `json:"created_at"`
	Places        []string `json:"places"`
	Result        string   `json:"result"`
	Background    string   `json:"background,omitempty"`
	Decisions     string   `json:"decisions,omitempty"`
	Remaining     string   `json:"remaining"`
	OpenQuestions string   `json:"open_questions,omitempty"`
}

type getTaskOut struct {
	Task    taskView     `json:"task"`
	Reports []reportView `json:"reports"`
}

func (h *handlers) getTask(ctx context.Context, _ *mcp.CallToolRequest, in getTaskIn) (*mcp.CallToolResult, getTaskOut, error) {
	d, err := h.svc.GetTask(ctx, in.TaskID)
	if err != nil {
		return nil, getTaskOut{}, err
	}
	out := getTaskOut{Task: viewTask(d.Task), Reports: make([]reportView, 0, len(d.Reports))}
	for _, r := range d.Reports {
		places := []string{}
		_ = json.Unmarshal([]byte(r.Places), &places)
		out.Reports = append(out.Reports, reportView{r.ID, r.SessionID, r.AgentID, r.CreatedAt, places,
			r.Result, r.Background, r.Decisions, r.Remaining, r.OpenQuestions})
	}
	return nil, out, nil
}

type searchIn struct {
	Query   string `json:"query" jsonschema:"words to find; whitespace-separated words are ANDed"`
	Project string `json:"project,omitempty" jsonschema:"only this project"`
	Limit   int    `json:"limit,omitempty" jsonschema:"max results (default 10)"`
}

type hitView struct {
	Kind      string `json:"kind" jsonschema:"report or turn"`
	ID        string `json:"id"`
	TaskID    string `json:"task_id,omitempty"`
	TaskTitle string `json:"task_title,omitempty"`
	SessionID string `json:"session_id"`
	Project   string `json:"project"`
	CreatedAt string `json:"created_at"`
	Text      string `json:"text"`
}

type searchOut struct {
	Hits []hitView `json:"hits"`
}

func (h *handlers) search(ctx context.Context, _ *mcp.CallToolRequest, in searchIn) (*mcp.CallToolResult, searchOut, error) {
	hits, err := h.svc.Search(ctx, in.Query, in.Project, in.Limit)
	if err != nil {
		return nil, searchOut{}, err
	}
	out := searchOut{Hits: make([]hitView, 0, len(hits))}
	for _, x := range hits {
		out.Hits = append(out.Hits, hitView{x.Kind, x.ID, x.TaskID, x.TaskTitle, x.SessionID, x.Project, x.CreatedAt, x.Text})
	}
	return nil, out, nil
}

type setStatusIn struct {
	TaskID string `json:"task_id"`
	Status string `json:"status" jsonschema:"in_progress, paused or done"`
}

type setStatusOut struct {
	TaskID string `json:"task_id"`
	Status string `json:"status"`
}

func (h *handlers) setTaskStatus(ctx context.Context, _ *mcp.CallToolRequest, in setStatusIn) (*mcp.CallToolResult, setStatusOut, error) {
	if err := h.svc.SetTaskStatus(ctx, in.TaskID, in.Status); err != nil {
		return nil, setStatusOut{}, err
	}
	return nil, setStatusOut{TaskID: in.TaskID, Status: in.Status}, nil
}
