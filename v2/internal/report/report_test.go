package report_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/archfill/tsumugi/v2/internal/report"
	"github.com/archfill/tsumugi/v2/internal/store"
)

func setup(t *testing.T) (*report.Service, string, string) {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	a, _ := st.InsertAgent(ctx, "claude-code", "mac", "h1")
	b, _ := st.InsertAgent(ctx, "codex", "archfill-nixos", "h2")
	return report.New(st), a.ID, b.ID
}

func base() report.Input {
	return report.Input{Project: "github.com/archfill/tsumugi", SessionID: "s1", TaskTitle: "サーバーの骨組み",
		TaskStatus: "in_progress", Result: "SQLite を開けた", Remaining: "MCP をつなぐ"}
}

func TestWriteCreatesTaskAndUpdatesStatus(t *testing.T) {
	ctx := context.Background()
	svc, a, _ := setup(t)
	w, err := svc.Write(ctx, a, base())
	if err != nil {
		t.Fatal(err)
	}
	d, err := svc.GetTask(ctx, w.TaskID)
	if err != nil || d.Task.Status != "in_progress" || len(d.Reports) != 1 {
		t.Fatalf("task = %+v err=%v", d, err)
	}
	in := base()
	in.TaskTitle, in.TaskID, in.TaskStatus, in.Result = "", w.TaskID, "done", "全部できた"
	if _, err := svc.Write(ctx, a, in); err != nil {
		t.Fatal(err)
	}
	d, _ = svc.GetTask(ctx, w.TaskID)
	if d.Task.Status != "done" || len(d.Reports) != 2 || d.Reports[0].Result != "全部できた" {
		t.Fatalf("after update: %+v", d)
	}
	// done tasks are hidden from the default list.
	ts, _ := svc.ListTasks(ctx, "", nil)
	if len(ts) != 0 {
		t.Fatalf("default list = %d", len(ts))
	}
}

func TestWriteValidation(t *testing.T) {
	svc, a, _ := setup(t)
	cases := map[string]func(*report.Input){
		"no project":      func(i *report.Input) { i.Project = "" },
		"no session":      func(i *report.Input) { i.SessionID = "" },
		"neither task":    func(i *report.Input) { i.TaskTitle = "" },
		"both tasks":      func(i *report.Input) { i.TaskID = "x" },
		"bad status":      func(i *report.Input) { i.TaskStatus = "wip" },
		"no result":       func(i *report.Input) { i.Result = " " },
		"no remaining":    func(i *report.Input) { i.Remaining = "" },
		"unknown task id": func(i *report.Input) { i.TaskTitle, i.TaskID = "", "nope" },
	}
	for name, mut := range cases {
		in := base()
		mut(&in)
		if _, err := svc.Write(context.Background(), a, in); !errors.Is(err, report.ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestWriteRejectsOtherAgentsSession(t *testing.T) {
	ctx := context.Background()
	svc, a, b := setup(t)
	if _, err := svc.Write(ctx, a, base()); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Write(ctx, b, base()); !errors.Is(err, report.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
	// the rejected write must not leave a task behind
	ts, _ := svc.ListTasks(ctx, "", nil)
	if len(ts) != 1 {
		t.Fatalf("tasks = %d", len(ts))
	}
}

func TestListTasksCarriesLatestRemaining(t *testing.T) {
	ctx := context.Background()
	svc, a, _ := setup(t)
	w, _ := svc.Write(ctx, a, base())
	in := base()
	in.TaskTitle, in.TaskID, in.Remaining = "", w.TaskID, "Dockerfile を書く"
	svc.Write(ctx, a, in)
	other := base()
	other.Project, other.SessionID, other.TaskTitle = "other", "s2", "別の作業"
	svc.Write(ctx, a, other)

	ts, err := svc.ListTasks(ctx, "github.com/archfill/tsumugi", nil)
	if err != nil || len(ts) != 1 || ts[0].Remaining != "Dockerfile を書く" {
		t.Fatalf("ts = %+v err=%v", ts, err)
	}
	all, _ := svc.ListTasks(ctx, "", []string{"in_progress"})
	if len(all) != 2 {
		t.Fatalf("all = %d", len(all))
	}
	if err := svc.SetTaskStatus(ctx, w.TaskID, "paused"); err != nil {
		t.Fatal(err)
	}
	p, _ := svc.ListTasks(ctx, "", []string{"paused"})
	if len(p) != 1 || p[0].ID != w.TaskID {
		t.Fatalf("paused = %+v", p)
	}
	if err := svc.SetTaskStatus(ctx, "nope", "done"); !errors.Is(err, report.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

func TestSearchJapanese(t *testing.T) {
	ctx := context.Background()
	svc, a, _ := setup(t)
	in := base()
	in.Decisions = "認証は Bearer token にする"
	in.TaskTitle = "全文検索の確認"
	svc.Write(ctx, a, in)
	other := base()
	other.Project, other.SessionID, other.TaskTitle, other.Result = "other", "s2", "別件", "画面を作った"
	svc.Write(ctx, a, other)

	count := func(q, project string) int {
		hits, err := svc.Search(ctx, q, project, 0)
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		return len(hits)
	}
	if n := count("開け", ""); n != 1 { // 2 characters: LIKE fallback
		t.Errorf("2-char = %d", n)
	}
	if n := count("認証は", ""); n != 1 { // 3 characters: trigram
		t.Errorf("3-char = %d", n)
	}
	if n := count("全文検索", ""); n != 1 { // matches the task title
		t.Errorf("title = %d", n)
	}
	if n := count("Bearer 認証", ""); n != 1 { // 3+ chars ANDed with another
		t.Errorf("and = %d", n)
	}
	if n := count("Bearer 画面", ""); n != 0 {
		t.Errorf("and-miss = %d", n)
	}
	if n := count("作っ 画面を", "other"); n != 1 { // short + long + project
		t.Errorf("mixed = %d", n)
	}
	if n := count("画面", "github.com/archfill/tsumugi"); n != 0 {
		t.Errorf("project filter = %d", n)
	}
	if n := count(`"quote`, ""); n != 0 { // FTS syntax characters are escaped
		t.Errorf("quote = %d", n)
	}
	if _, err := svc.Search(ctx, "  ", "", 0); !errors.Is(err, report.ErrInvalid) {
		t.Errorf("empty query err = %v", err)
	}
}
