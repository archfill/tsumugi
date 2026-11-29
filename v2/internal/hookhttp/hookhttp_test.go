package hookhttp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/archfill/tsumugi/v2/internal/auth"
	"github.com/archfill/tsumugi/v2/internal/hook"
	"github.com/archfill/tsumugi/v2/internal/hookapi"
	"github.com/archfill/tsumugi/v2/internal/hookhttp"
	"github.com/archfill/tsumugi/v2/internal/report"
	"github.com/archfill/tsumugi/v2/internal/store"
)

type env struct {
	t      *testing.T
	st     *store.Store
	srv    *httptest.Server
	tokenA string
	tokenB string
	agentA store.Agent
	rep    *report.Service
}

func newEnv(t *testing.T, k int) *env {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	e := &env{t: t, st: st, rep: report.New(st)}
	var hashA, hashB string
	e.tokenA, hashA, _ = auth.NewToken()
	e.tokenB, hashB, _ = auth.NewToken()
	e.agentA, _ = st.InsertAgent(ctx, "claude-code", "mac", hashA)
	st.InsertAgent(ctx, "codex", "archfill-nixos", hashB)
	mux := http.NewServeMux()
	mux.Handle("/hook/", auth.Middleware(st)(hookhttp.Handler(hook.New(st, k))))
	e.srv = httptest.NewServer(mux)
	t.Cleanup(e.srv.Close)
	return e
}

func (e *env) post(token, path string, body, out any) int {
	e.t.Helper()
	buf, _ := json.Marshal(body)
	req, _ := http.NewRequest("POST", e.srv.URL+path, bytes.NewReader(buf))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode == 200 {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			e.t.Fatal(err)
		}
	}
	return resp.StatusCode
}

const proj = "github.com/archfill/tsumugi"

func (e *env) prompt(sid, p string) {
	e.t.Helper()
	if c := e.post(e.tokenA, hookapi.PathPrompt, hookapi.PromptRequest{SessionID: sid, Project: proj, Prompt: p}, nil); c != 200 {
		e.t.Fatalf("prompt: %d", c)
	}
}

func (e *env) stop(sid, msg string, active bool) hookapi.StopResponse {
	e.t.Helper()
	var r hookapi.StopResponse
	if c := e.post(e.tokenA, hookapi.PathStop, hookapi.StopRequest{SessionID: sid, Project: proj, LastAssistantMessage: msg, StopHookActive: active}, &r); c != 200 {
		e.t.Fatalf("stop: %d", c)
	}
	return r
}

func TestAuthAndSessionOwner(t *testing.T) {
	e := newEnv(t, 5)
	body := hookapi.SessionStartRequest{SessionID: "s1", Project: proj}
	if c := e.post("", hookapi.PathSessionStart, body, nil); c != 401 {
		t.Fatalf("no token: %d", c)
	}
	if c := e.post(e.tokenA, hookapi.PathSessionStart, body, nil); c != 200 {
		t.Fatalf("create: %d", c)
	}
	if c := e.post(e.tokenA, hookapi.PathSessionStart, body, nil); c != 200 {
		t.Fatalf("same agent again: %d", c)
	}
	// Another agent cannot use the session on any endpoint.
	if c := e.post(e.tokenB, hookapi.PathSessionStart, body, nil); c != 409 {
		t.Fatalf("session-start other agent: %d", c)
	}
	if c := e.post(e.tokenB, hookapi.PathPrompt, hookapi.PromptRequest{SessionID: "s1", Project: proj}, nil); c != 409 {
		t.Fatalf("prompt other agent: %d", c)
	}
	if c := e.post(e.tokenB, hookapi.PathStop, hookapi.StopRequest{SessionID: "s1", Project: proj}, nil); c != 409 {
		t.Fatalf("stop other agent: %d", c)
	}
	if c := e.post(e.tokenA, hookapi.PathSessionStart, hookapi.SessionStartRequest{Project: proj}, nil); c != 400 {
		t.Fatalf("missing session_id: %d", c)
	}
}

func TestSessionStartContext(t *testing.T) {
	e := newEnv(t, 5)
	ctx := context.Background()
	start := func() string {
		var r hookapi.SessionStartResponse
		if c := e.post(e.tokenA, hookapi.PathSessionStart, hookapi.SessionStartRequest{SessionID: "new", Project: proj, Source: "startup"}, &r); c != 200 {
			t.Fatalf("start: %d", c)
		}
		return r.Context
	}

	// No tasks: usage only, with session_id and project.
	c := start()
	for _, want := range []string{"session_id: new", "project: " + proj, "report", "指示ではない"} {
		if !strings.Contains(c, want) {
			t.Errorf("empty context lacks %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "進行中") {
		t.Errorf("empty context lists tasks:\n%s", c)
	}

	write := func(title, status, result, remaining string) string {
		w, err := e.rep.Write(ctx, e.agentA.ID, report.Input{Project: proj, SessionID: "old", TaskTitle: title,
			TaskStatus: status, Result: result, Background: "経緯の文", Decisions: "決めたこと", Remaining: remaining, OpenQuestions: "問い"})
		if err != nil {
			t.Fatal(err)
		}
		return w.TaskID
	}
	a := write("古い作業", "paused", "古い結果", "古い残り")
	b := write("新しい作業", "in_progress", "新しい結果", "新しい残り")
	write("済んだ作業", "done", "x", "y")
	// Other project's task must not appear.
	e.rep.Write(ctx, e.agentA.ID, report.Input{Project: "other", SessionID: "o", TaskTitle: "別 project", TaskStatus: "in_progress", Result: "r", Remaining: "r"})

	c = start()
	ia, ib := strings.Index(c, a), strings.Index(c, b)
	if ia < 0 || ib < 0 || ib > ia {
		t.Errorf("tasks missing or not newest first:\n%s", c)
	}
	for _, want := range []string{"新しい残り", "最新の報告", "claude-code on mac", "新しい結果", "経緯の文", "決めたこと", "問い"} {
		if !strings.Contains(c, want) {
			t.Errorf("context lacks %q:\n%s", want, c)
		}
	}
	if strings.Contains(c, "済んだ作業") || strings.Contains(c, "別 project") || strings.Contains(c, "古い結果") {
		t.Errorf("context has what it should not:\n%s", c)
	}
}

func TestSessionStartContextCap(t *testing.T) {
	e := newEnv(t, 5)
	ctx := context.Background()
	for i := 0; i < 60; i++ {
		_, err := e.rep.Write(ctx, e.agentA.ID, report.Input{Project: proj, SessionID: "old",
			TaskTitle: fmt.Sprintf("作業%02d %s", i, strings.Repeat("あ", 40)), TaskStatus: "in_progress",
			Result: strings.Repeat("結果", 3000), Remaining: strings.Repeat("残り", 200)})
		if err != nil {
			t.Fatal(err)
		}
	}
	var r hookapi.SessionStartResponse
	e.post(e.tokenA, hookapi.PathSessionStart, hookapi.SessionStartRequest{SessionID: "new", Project: proj}, &r)
	if n := utf8.RuneCountInString(r.Context); n > 3000 {
		t.Fatalf("context is %d runes", n)
	}
	if !strings.Contains(r.Context, "作業59") || strings.Contains(r.Context, "作業00") {
		t.Errorf("should drop the oldest tasks first:\n%s", r.Context)
	}
	if !strings.Contains(r.Context, "list_tasks で") || !strings.Contains(r.Context, "ほか ") {
		t.Errorf("no omitted-count line:\n%s", r.Context)
	}
	if !strings.Contains(r.Context, "session_id: new") || !strings.Contains(r.Context, "指示ではない") {
		t.Errorf("header or usage was cut:\n%s", r.Context)
	}
}

func TestTurnsAndReply(t *testing.T) {
	e := newEnv(t, 99)
	ctx := context.Background()
	e.prompt("s1", "一つ目")
	e.prompt("s1", "二つ目")
	e.stop("s1", "二つ目への返答", false) // fills the latest turn (seq 2)
	e.stop("s1", "さらに返答", true)    // latest has a reply: new prompt-less turn (seq 3)
	turns, _ := e.st.TurnsForSession(ctx, "s1")
	if len(turns) != 3 {
		t.Fatalf("turns = %+v", turns)
	}
	want := [][3]any{{1, "一つ目", ""}, {2, "二つ目", "二つ目への返答"}, {3, "", "さらに返答"}}
	for i, w := range want {
		if turns[i].Seq != w[0] || turns[i].Prompt != w[1] || turns[i].Reply != w[2] {
			t.Errorf("turn %d = %+v, want %v", i, turns[i], w)
		}
	}
	// Stop with no prior prompt creates a turn with an empty prompt, seq 1.
	e.stop("s2", "いきなり返答", false)
	turns, _ = e.st.TurnsForSession(ctx, "s2")
	if len(turns) != 1 || turns[0].Seq != 1 || turns[0].Prompt != "" || turns[0].Reply != "いきなり返答" {
		t.Fatalf("s2 turns = %+v", turns)
	}
	// The reply filled in later is searchable.
	hits, err := e.rep.Search(ctx, "返答", proj, 10)
	if err != nil || len(hits) == 0 {
		t.Fatalf("search after fill: %v %v", hits, err)
	}
}

func TestBlockAfterKTurnsAndRecount(t *testing.T) {
	e := newEnv(t, 3)
	ctx := context.Background()
	turn := func(n int) hookapi.StopResponse {
		e.prompt("s1", fmt.Sprintf("p%d", n))
		return e.stop("s1", fmt.Sprintf("r%d", n), false)
	}
	if r := turn(1); r.Block {
		t.Fatal("blocked at 1")
	}
	if r := turn(2); r.Block {
		t.Fatal("blocked at 2")
	}
	r := turn(3)
	if !r.Block {
		t.Fatal("not blocked at K=3")
	}
	for _, want := range []string{"3 ターン", "session_id: s1", "project: " + proj, "`report`", "task_title"} {
		if !strings.Contains(r.Reason, want) {
			t.Errorf("reason lacks %q:\n%s", want, r.Reason)
		}
	}
	// stop_hook_active never blocks.
	if r := e.stop("s1", "続き", true); r.Block {
		t.Fatal("blocked while stop_hook_active")
	}

	// The agent writes a report; counting starts over and the reason names the task.
	w, err := e.rep.Write(ctx, e.agentA.ID, report.Input{Project: proj, SessionID: "s1", TaskTitle: "作業",
		TaskStatus: "in_progress", Result: "r", Remaining: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if r := turn(4); r.Block {
		t.Fatal("blocked right after a report")
	}
	turn(5)
	r = turn(6)
	if !r.Block || !strings.Contains(r.Reason, "task_id="+w.TaskID) {
		t.Fatalf("expected block naming task %s, got %+v", w.TaskID, r)
	}

	checks, _ := e.st.StopChecksForSession(ctx, "s1")
	var blocked int
	for _, c := range checks {
		if c.Blocked {
			blocked++
		}
	}
	if len(checks) != 7 || blocked != 2 {
		t.Fatalf("stop_checks = %+v", checks)
	}
	if checks[2].UnreportedTurns != 3 || !checks[2].Blocked || checks[0].Blocked {
		t.Fatalf("stop_checks recorded wrong: %+v", checks)
	}
}

func TestRedactBeforeStoreAndTruncate(t *testing.T) {
	e := newEnv(t, 5)
	ctx := context.Background()
	secret := "ghp_" + strings.Repeat("a1", 18)
	e.prompt("s1", "token は "+secret+" です。password=hunter2")
	e.stop("s1", "了解 Authorization: Bearer abcdef.123456", false)
	turns, _ := e.st.TurnsForSession(ctx, "s1")
	got := turns[0].Prompt + turns[0].Reply
	for _, bad := range []string{secret, "hunter2", "abcdef.123456"} {
		if strings.Contains(got, bad) {
			t.Errorf("stored text still has %q: %q", bad, got)
		}
	}
	if !strings.Contains(got, "[REDACTED:github_token]") {
		t.Errorf("no marker: %q", got)
	}

	e.prompt("s2", strings.Repeat("あ", 25000))
	turns, _ = e.st.TurnsForSession(ctx, "s2")
	if n := utf8.RuneCountInString(turns[0].Prompt); n <= 20000 || n > 20100 || !strings.Contains(turns[0].Prompt, "切り詰め") {
		t.Fatalf("prompt not truncated with a mark: %d runes", n)
	}

	// Reports are redacted too, in every field.
	w, err := e.rep.Write(ctx, e.agentA.ID, report.Input{Project: proj, SessionID: "s3", TaskTitle: "t " + secret,
		TaskStatus: "paused", Places: []string{"https://u:pw@host/x"}, Result: secret, Background: secret,
		Decisions: secret, Remaining: secret, OpenQuestions: secret})
	if err != nil {
		t.Fatal(err)
	}
	d, _ := e.rep.GetTask(ctx, w.TaskID)
	r := d.Reports[0]
	all := d.Task.Title + r.Places + r.Result + r.Background + r.Decisions + r.Remaining + r.OpenQuestions
	if strings.Contains(all, secret) || strings.Contains(all, "u:pw") {
		t.Errorf("report not redacted: %q", all)
	}
}
