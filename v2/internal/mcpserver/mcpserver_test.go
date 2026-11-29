package mcpserver_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/archfill/tsumugi/v2/internal/auth"
	"github.com/archfill/tsumugi/v2/internal/mcpserver"
	"github.com/archfill/tsumugi/v2/internal/report"
	"github.com/archfill/tsumugi/v2/internal/store"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func TestEndToEnd(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	token, hash, _ := auth.NewToken()
	agent, _ := st.InsertAgent(ctx, "claude-code", "mac", hash)

	mux := http.NewServeMux()
	mux.Handle("/mcp", auth.Middleware(st)(mcpserver.Handler(mcpserver.New(report.New(st)))))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// No token: 401.
	resp, err := http.Post(srv.URL+"/mcp", "application/json", nil)
	if err != nil || resp.StatusCode != 401 {
		t.Fatalf("no token: %v %v", resp, err)
	}
	resp.Body.Close()

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             srv.URL + "/mcp",
		HTTPClient:           &http.Client{Transport: bearer{token}},
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	tools, err := cs.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 5 {
		t.Fatalf("tools = %v err=%v", tools, err)
	}

	call := func(name string, args map[string]any) *mcp.CallToolResult {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return res
	}

	res := call("report", map[string]any{
		"project": "github.com/archfill/tsumugi", "session_id": "sess-1",
		"task_title": "Go の骨組み", "task_status": "in_progress",
		"result": "MCP がつながった", "remaining": "hook を作る",
	})
	if res.IsError {
		t.Fatalf("report failed: %+v", res.Content)
	}
	out := res.StructuredContent.(map[string]any)
	taskID, _ := out["task_id"].(string)
	if taskID == "" || out["report_id"] == "" {
		t.Fatalf("out = %v", out)
	}

	// The report is attributed to the agent from the token.
	d, err := report.New(st).GetTask(ctx, taskID)
	if err != nil || len(d.Reports) != 1 || d.Reports[0].AgentID != agent.ID {
		t.Fatalf("detail = %+v err=%v", d, err)
	}

	lt := call("list_tasks", map[string]any{})
	tasks := lt.StructuredContent.(map[string]any)["tasks"].([]any)
	if len(tasks) != 1 || tasks[0].(map[string]any)["remaining"] != "hook を作る" {
		t.Fatalf("list_tasks = %v", lt.StructuredContent)
	}
	if gt := call("get_task", map[string]any{"task_id": taskID}); gt.IsError {
		t.Fatalf("get_task: %+v", gt.Content)
	}
	sr := call("search", map[string]any{"query": "つな"})
	if hits := sr.StructuredContent.(map[string]any)["hits"].([]any); len(hits) != 1 {
		t.Fatalf("search = %v", sr.StructuredContent)
	}
	if ss := call("set_task_status", map[string]any{"task_id": taskID, "status": "done"}); ss.IsError {
		t.Fatalf("set_task_status: %+v", ss.Content)
	}
	// Invalid input is a tool error, not a protocol error.
	if bad := call("report", map[string]any{"project": "p", "session_id": "s", "task_status": "done", "result": "r", "remaining": "x"}); !bad.IsError {
		t.Fatal("expected tool error for missing task")
	}
}

// Older clients (Codex and others still send earlier protocol versions) must
// be able to connect and call a tool.
func TestOlderProtocolVersions(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	token, hash, _ := auth.NewToken()
	st.InsertAgent(ctx, "codex", "mac", hash)
	mux := http.NewServeMux()
	mux.Handle("/mcp", auth.Middleware(st)(mcpserver.Handler(mcpserver.New(report.New(st)))))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, version := range []string{"2025-11-25", "2025-06-18"} {
		t.Run(version, func(t *testing.T) {
			client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
			cs, err := client.Connect(ctx, &mcp.StreamableClientTransport{
				Endpoint:             srv.URL + "/mcp",
				HTTPClient:           &http.Client{Transport: bearer{token}},
				DisableStandaloneSSE: true,
			}, &mcp.ClientSessionOptions{ProtocolVersion: version})
			if err != nil {
				t.Fatal(err)
			}
			defer cs.Close()
			if got := cs.InitializeResult().ProtocolVersion; got != version {
				t.Errorf("negotiated %q, want %q", got, version)
			}
			res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_tasks", Arguments: map[string]any{}})
			if err != nil || res.IsError {
				t.Fatalf("list_tasks: %v %+v", err, res)
			}
		})
	}
}
