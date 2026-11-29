package ui

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/archfill/tsumugi/v2/internal/hook"
	"github.com/archfill/tsumugi/v2/internal/report"
	"github.com/archfill/tsumugi/v2/internal/store"
)

type fixture struct {
	st             *store.Store
	srv            *httptest.Server
	a, b           store.Agent
	taskA, taskB   string // taskA: in progress by A in project alpha; taskB: done by B in project beta
	taskC          string // paused by A in project alpha, hostile text
	sessA1, sessA2 string
	sessB          string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	f := &fixture{st: st, sessA1: "sess-a1", sessA2: "sess-a2", sessB: "sess-b"}
	f.a, _ = st.InsertAgent(ctx, "claude-code", "mac", "hash-a")
	f.b, _ = st.InsertAgent(ctx, "codex", "archfill-nixos", "hash-b")
	rep := report.New(st)
	hk := hook.New(st, 2)

	write := func(agent store.Agent, in report.Input) string {
		t.Helper()
		w, err := rep.Write(ctx, agent.ID, in)
		if err != nil {
			t.Fatal(err)
		}
		return w.TaskID
	}
	prompt := func(agent store.Agent, sid, project, text string) {
		t.Helper()
		if err := hk.Prompt(ctx, agent.ID, sid, project, text); err != nil {
			t.Fatal(err)
		}
	}
	stop := func(agent store.Agent, sid, project, reply string, active bool) hook.StopResult {
		t.Helper()
		r, err := hk.Stop(ctx, agent.ID, sid, project, reply, active)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}

	// Session A1: 3 turns, one block that is followed by a report, then a quiet stop.
	prompt(f.a, f.sessA1, "alpha", "最初の依頼 <script>alert(1)</script>")
	stop(f.a, f.sessA1, "alpha", "返答1", false)
	prompt(f.a, f.sessA1, "alpha", "二つ目の依頼 needle")
	if r := stop(f.a, f.sessA1, "alpha", "返答2 <b>bold</b>", false); !r.Block {
		t.Fatal("expected a block")
	}
	f.taskA = write(f.a, report.Input{Project: "alpha", SessionID: f.sessA1, TaskTitle: "作業A", TaskStatus: "in_progress",
		Places: []string{"/repo/a.go"}, Result: "結果A needle", Background: "経緯A", Decisions: "決定A",
		Remaining: "残りA\n二行目", OpenQuestions: "問いA"})
	prompt(f.a, f.sessA1, "alpha", "三つ目")
	if r := stop(f.a, f.sessA1, "alpha", "返答3", false); r.Block {
		t.Fatal("unexpected block")
	}
	// Session A2: a block that nobody answers, then a stop with stop_hook_active.
	prompt(f.a, f.sessA2, "alpha", "a2 one")
	prompt(f.a, f.sessA2, "alpha", "a2 two")
	if r := stop(f.a, f.sessA2, "alpha", "a2 reply", false); !r.Block {
		t.Fatal("expected a block")
	}
	stop(f.a, f.sessA2, "alpha", "", true)
	f.taskC = write(f.a, report.Input{Project: "alpha", SessionID: f.sessA2, TaskTitle: "止めた作業 <img src=x onerror=alert(2)>", TaskStatus: "paused",
		Result: "<script>alert(3)</script>", Remaining: "<b>残り</b>"})
	// Session B (codex): one report, no stop checks.
	prompt(f.b, f.sessB, "beta", "b prompt")
	f.taskB = write(f.b, report.Input{Project: "beta", SessionID: f.sessB, TaskTitle: "作業B", TaskStatus: "done",
		Result: "結果B", Remaining: "なし"})

	f.srv = httptest.NewServer(Handler(st, rep))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) get(t *testing.T, path string, hdr ...string) (int, http.Header, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", f.srv.URL+path, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func mustContain(t *testing.T, body string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(body, w) {
			t.Errorf("body lacks %q\n%s", w, body)
		}
	}
}

func mustNotContain(t *testing.T, body string, bad ...string) {
	t.Helper()
	for _, w := range bad {
		if strings.Contains(body, w) {
			t.Errorf("body has %q", w)
		}
	}
}

func TestPagesAnd404(t *testing.T) {
	f := newFixture(t)
	cases := []struct {
		path string
		want []string
	}{
		{"/", []string{"作業の一覧", "作業A", "止めた作業", "残り: 残りA 二行目", "claude-code on mac"}},
		{"/tasks/" + f.taskA, []string{"作業A", "結果A needle", "経緯A", "決定A", "残りA", "問いA", "/repo/a.go", "claude-code on mac", "/sessions/" + f.sessA1}},
		{"/sessions/" + f.sessA1, []string{"claude-code on mac", "alpha", "最初の依頼", "返答3", "作業A", "/tasks/" + f.taskA, "止めた", "止めない"}},
		{"/search?q=needle", []string{"報告", "会話", "needle"}},
		{"/stats", []string{"数字", "合計", "claude-code on mac", "codex on archfill-nixos"}},
	}
	for _, c := range cases {
		code, _, body := f.get(t, c.path)
		if code != 200 {
			t.Errorf("%s: %d", c.path, code)
			continue
		}
		mustContain(t, body, c.want...)
	}
	for _, p := range []string{"/tasks/nope", "/sessions/nope", "/nothing/here", "/tasks/"} {
		code, _, body := f.get(t, p)
		if code != 404 {
			t.Errorf("%s: %d, want 404", p, code)
		}
		mustContain(t, body, "見つかりません")
	}
}

func TestTimesAreJST(t *testing.T) {
	if got := fmtTime("2026-11-29T20:30:00Z"); got != "2026-11-30 05:30" {
		t.Errorf("fmtTime = %q", got)
	}
}

func TestListFilters(t *testing.T) {
	f := newFixture(t)
	has := func(q string) (a, b, c bool) {
		_, _, body := f.get(t, "/tasks"+q, "HX-Request", "true")
		return strings.Contains(body, "作業A"), strings.Contains(body, "作業B"), strings.Contains(body, "止めた作業")
	}
	check := func(q string, wa, wb, wc bool) {
		t.Helper()
		a, b, c := has(q)
		if a != wa || b != wb || c != wc {
			t.Errorf("%s: A=%v B=%v C=%v, want %v %v %v", q, a, b, c, wa, wb, wc)
		}
	}
	check("", true, false, true)                // default: in progress + paused
	check("?status=done", false, true, false)   //
	check("?status=all", true, true, true)      //
	check("?status=paused", false, false, true) //
	check("?status=bogus", true, false, true)   // falls back to the default
	check("?project=beta&status=all", false, true, false)
	check("?project=alpha&status=all", true, false, true)
	check("?agent="+f.b.ID+"&status=all", false, true, false)
	check("?agent="+f.a.ID+"&status=all", true, false, true)
	check("?agent="+f.a.ID+"&project=beta&status=all", false, false, false)
}

func TestHTMXPartialVsFull(t *testing.T) {
	f := newFixture(t)
	_, _, part := f.get(t, "/tasks?status=all", "HX-Request", "true")
	mustContain(t, part, "作業A")
	mustNotContain(t, part, "<html", "<form", "htmx.min.js")
	_, hdr, full := f.get(t, "/tasks?status=all")
	mustContain(t, full, "<html", "<form", "作業A", `/static/htmx.min.js`, `hx-get="/tasks"`, `hx-push-url="true"`, `includeIndicatorStyles`)
	if !strings.Contains(hdr.Get("Vary"), "HX-Request") {
		t.Errorf("Vary = %q", hdr.Get("Vary"))
	}
	// A boosted request still gets the whole page.
	_, _, boosted := f.get(t, "/tasks", "HX-Request", "true", "HX-Boosted", "true")
	mustContain(t, boosted, "<html")
	// The filter form keeps the chosen values selected.
	_, _, sel := f.get(t, "/tasks?project=beta&status=done&agent="+f.b.ID)
	mustContain(t, sel, `value="beta" selected`, `value="done" selected`, `value="`+f.b.ID+`" selected`)
	// Every project in the DB is offered.
	mustContain(t, full, `value="alpha"`, `value="beta"`)
}

func TestEscaping(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/tasks/" + f.taskC, "/sessions/" + f.sessA1, "/", "/tasks?status=all", "/search?q=script"} {
		_, _, body := f.get(t, p)
		mustNotContain(t, body, "<script>alert", "<img src=x", "<b>bold</b>", "<b>残り</b>")
	}
	_, _, body := f.get(t, "/tasks/"+f.taskC)
	mustContain(t, body, "&lt;script&gt;alert(3)&lt;/script&gt;", "&lt;b&gt;残り&lt;/b&gt;", "&lt;img src=x onerror=alert(2)&gt;")
	_, _, body = f.get(t, "/sessions/"+f.sessA1)
	mustContain(t, body, "&lt;script&gt;alert(1)&lt;/script&gt;", "&lt;b&gt;bold&lt;/b&gt;")
	// The search term is echoed escaped too.
	_, _, body = f.get(t, "/search?q="+url.QueryEscape(`"><script>x</script>`))
	mustNotContain(t, body, "<script>x")
}

func TestHeadersOnEveryResponse(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/", "/tasks/" + f.taskA, "/stats", "/static/app.css", "/static/htmx.min.js", "/missing"} {
		_, hdr, _ := f.get(t, p)
		if got := hdr.Get("Content-Security-Policy"); got != csp {
			t.Errorf("%s: CSP = %q", p, got)
		}
		if hdr.Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: nosniff missing", p)
		}
	}
	if csp != "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; frame-ancestors 'none'" {
		t.Errorf("csp changed: %s", csp)
	}
}

func TestNoInlineScriptOrStyle(t *testing.T) {
	f := newFixture(t)
	for _, p := range []string{"/", "/tasks/" + f.taskA, "/sessions/" + f.sessA1, "/search?q=needle", "/stats"} {
		_, _, body := f.get(t, p)
		mustNotContain(t, body, "<style", " style=", "onclick=")
		for _, part := range strings.Split(body, "<script")[1:] {
			if !strings.HasPrefix(part, ` src="/static/`) {
				t.Errorf("%s: inline script: %.60s", p, part)
			}
		}
	}
}

func TestStaticFiles(t *testing.T) {
	f := newFixture(t)
	code, hdr, body := f.get(t, "/static/htmx.min.js")
	if code != 200 || !strings.Contains(body, "htmx") || !strings.Contains(hdr.Get("Content-Type"), "javascript") {
		t.Errorf("htmx: %d %q", code, hdr.Get("Content-Type"))
	}
	code, hdr, _ = f.get(t, "/static/app.css")
	if code != 200 || !strings.Contains(hdr.Get("Content-Type"), "text/css") {
		t.Errorf("css: %d %q", code, hdr.Get("Content-Type"))
	}
}

func TestSearchPage(t *testing.T) {
	f := newFixture(t)
	_, _, body := f.get(t, "/search?q=needle")
	mustContain(t, body, "<mark>needle</mark>", "/tasks/"+f.taskA, "/sessions/"+f.sessA1)
	_, _, body = f.get(t, "/search?q=needle&project=beta")
	mustContain(t, body, "見つかりませんでした")
	_, _, body = f.get(t, "/search")
	mustNotContain(t, body, "見つかりませんでした")
	b, m, a := snippet("0123456789 Hello World 0123456789", []string{"world"})
	if b != "0123456789 Hello " || m != "World" || a != " 0123456789" {
		t.Errorf("snippet = %q %q %q", b, m, a)
	}
	long := strings.Repeat("あ", 200) + "いう" + strings.Repeat("え", 200)
	b, m, a = snippet(long, []string{"いう"})
	if !strings.HasPrefix(b, "…") || m != "いう" || !strings.HasSuffix(a, "…") {
		t.Errorf("long snippet = %q %q %q", b, m, a)
	}
}

func TestStatsCounts(t *testing.T) {
	f := newFixture(t)
	req := httptest.NewRequest("GET", "/stats", nil)
	rows, err := (&server{st: f.st, now: time.Now}).statRows(req, 30)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d", len(rows))
	}
	a, b, total := rows[0], rows[1], rows[2]
	if a.Label != "claude-code on mac" || b.Label != "codex on archfill-nixos" || total.Label != "合計" {
		t.Fatalf("labels: %q %q %q", a.Label, b.Label, total.Label)
	}
	// A: sessions 2; turns 3 + 2; reports 2 (one per session); checks 3 + 2; blocked 1 + 1; followed 1 + 0.
	want := statRow{Label: a.Label, Sessions: 2, Turns: 5, Reports: 2, ReportsPerSession: "1.00",
		Checks: 5, Blocked: 2, Followed: 1, FollowedRate: "50%"}
	a.AvgLen, a.MedianLen = "", ""
	if a != want {
		t.Errorf("A = %+v\nwant %+v", a, want)
	}
	if b.Sessions != 1 || b.Turns != 1 || b.Reports != 1 || b.Checks != 0 || b.Blocked != 0 || b.FollowedRate != "-" {
		t.Errorf("B = %+v", b)
	}
	if total.Sessions != 3 || total.Turns != 6 || total.Reports != 3 || total.Checks != 5 || total.Blocked != 2 || total.Followed != 1 {
		t.Errorf("total = %+v", total)
	}
	// B's only report: "結果B" (3) + "なし" (2) characters.
	if b.AvgLen != "5" || b.MedianLen != "5" {
		t.Errorf("B length = %q / %q, want 5", b.AvgLen, b.MedianLen)
	}
	// days=0 means all time.
	rows, err = (&server{st: f.st, now: time.Now}).statRows(req, 0)
	if err != nil || rows[2].Reports != 3 {
		t.Errorf("all time: %v %+v", err, rows)
	}
	code, _, body := f.get(t, "/stats?days=7")
	if code != 200 {
		t.Fatalf("days=7: %d", code)
	}
	mustContain(t, body, `value="7" selected`)
}

func TestLenStats(t *testing.T) {
	avg, med := lenStats([]int{10, 2, 6, 100})
	if avg != "30" || med != "8" {
		t.Errorf("avg=%s med=%s", avg, med)
	}
	if avg, med = lenStats(nil); avg != "-" || med != "-" {
		t.Errorf("empty: %s %s", avg, med)
	}
}

func TestStatsPeriodExcludesOldData(t *testing.T) {
	f := newFixture(t)
	later := func() time.Time { return time.Now().AddDate(0, 0, 60) }
	req := httptest.NewRequest("GET", "/stats", nil)
	rows, err := (&server{st: f.st, now: later}).statRows(req, 30)
	if err != nil {
		t.Fatal(err)
	}
	if total := rows[len(rows)-1]; total.Sessions != 0 || total.Turns != 0 || total.Reports != 0 || total.Checks != 0 {
		t.Errorf("old data counted: %+v", total)
	}
}
