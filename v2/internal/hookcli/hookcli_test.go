package hookcli_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/archfill/tsumugi/v2/internal/auth"
	"github.com/archfill/tsumugi/v2/internal/hook"
	"github.com/archfill/tsumugi/v2/internal/hookcli"
	"github.com/archfill/tsumugi/v2/internal/hookhttp"
	"github.com/archfill/tsumugi/v2/internal/store"
)

type rig struct {
	t     *testing.T
	home  string
	url   string
	token string
	st    *store.Store
}

func newRig(t *testing.T, k int) *rig {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	token, hash, _ := auth.NewToken()
	st.InsertAgent(ctx, "claude-code", "mac", hash)
	mux := http.NewServeMux()
	mux.Handle("/hook/", auth.Middleware(st)(hookhttp.Handler(hook.New(st, k))))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &rig{t: t, home: t.TempDir(), url: srv.URL, token: token, st: st}
}

// run invokes the hook with the given env overrides and returns stdout.
func (r *rig) run(sub, stdin string, env map[string]string) string {
	r.t.Helper()
	var out bytes.Buffer
	getenv := func(k string) string { return env[k] }
	hookcli.Run(context.Background(), hookcli.Env{
		Args: []string{sub}, Stdin: strings.NewReader(stdin), Stdout: &out, Getenv: getenv,
		HomeDir: r.home, Now: time.Now, StartTimeout: time.Second, Timeout: time.Second,
	})
	return out.String()
}

func (r *rig) env() map[string]string {
	return map[string]string{"TSUMUGI_URL": r.url, "TSUMUGI_TOKEN": r.token}
}

func (r *rig) logText() string {
	b, _ := os.ReadFile(filepath.Join(r.home, ".cache", "tsumugi", "hook.log"))
	return string(b)
}

func TestFlowEndToEnd(t *testing.T) {
	r := newRig(t, 2)
	cwd := t.TempDir()
	in := func(extra string) string {
		return `{"session_id":"s1","cwd":"` + cwd + `","hook_event_name":"X","unknown":{"a":1}` + extra + `}`
	}

	// session-start: the hookSpecificOutput shape both harnesses accept.
	out := r.run("session-start", in(`,"source":"startup"`), r.env())
	var ss struct {
		H struct {
			Name string `json:"hookEventName"`
			Ctx  string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	if err := json.Unmarshal([]byte(out), &ss); err != nil || ss.H.Name != "SessionStart" ||
		!strings.Contains(ss.H.Ctx, "session_id: s1") || !strings.Contains(ss.H.Ctx, "project: "+cwd) {
		t.Fatalf("session-start out = %q err=%v", out, err)
	}

	// user-prompt: no output; the prompt is stored redacted.
	secret := "ghp_" + strings.Repeat("z9", 18)
	if out := r.run("user-prompt", in(`,"prompt":"これを使って `+secret+`"`), r.env()); out != "" {
		t.Fatalf("user-prompt printed %q", out)
	}
	// stop below K: valid JSON for both harnesses, no decision.
	out = r.run("stop", in(`,"last_assistant_message":"はい","stop_hook_active":false`), r.env())
	if strings.TrimSpace(out) != "{}" {
		t.Fatalf("non-block stop out = %q", out)
	}
	turns, _ := r.st.TurnsForSession(context.Background(), "s1")
	if len(turns) != 1 || strings.Contains(turns[0].Prompt, secret) || turns[0].Reply != "はい" {
		t.Fatalf("turns = %+v", turns)
	}

	// Second turn reaches K=2: block JSON.
	r.run("user-prompt", in(`,"prompt":"二つ目"`), r.env())
	out = r.run("stop", in(`,"last_assistant_message":null`), r.env())
	var blk map[string]string
	if err := json.Unmarshal([]byte(out), &blk); err != nil || blk["decision"] != "block" || !strings.Contains(blk["reason"], "report") {
		t.Fatalf("block out = %q err=%v", out, err)
	}
}

func TestQuietFailures(t *testing.T) {
	r := newRig(t, 5)
	stdin := `{"session_id":"s1","cwd":"` + r.home + `","prompt":"x","last_assistant_message":"y"}`

	// Not configured: nothing printed, nothing logged.
	for _, sub := range []string{"session-start", "user-prompt", "stop"} {
		if out := r.run(sub, stdin, map[string]string{}); out != "" {
			t.Errorf("%s unconfigured printed %q", sub, out)
		}
		if out := r.run(sub, stdin, map[string]string{"TSUMUGI_URL": r.url}); out != "" {
			t.Errorf("%s without token printed %q", sub, out)
		}
	}
	if r.logText() != "" {
		t.Errorf("unconfigured run logged: %q", r.logText())
	}

	// Server down: no output, one log line per call, no body or token in the log.
	down := httptest.NewServer(http.NotFoundHandler())
	downURL := down.URL
	down.Close()
	env := map[string]string{"TSUMUGI_URL": downURL, "TSUMUGI_TOKEN": r.token}
	for _, sub := range []string{"session-start", "user-prompt", "stop"} {
		if out := r.run(sub, stdin, env); out != "" {
			t.Errorf("%s with server down printed %q", sub, out)
		}
	}
	if n := strings.Count(r.logText(), "\n"); n != 3 {
		t.Errorf("log lines = %d:\n%s", n, r.logText())
	}
	if strings.Contains(r.logText(), r.token) || strings.Contains(r.logText(), "last_assistant") {
		t.Errorf("log leaks: %s", r.logText())
	}

	// Bad token (401), 500 and an invalid body: all silent.
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if strings.HasSuffix(q.URL.Path, "stop") {
			w.Write([]byte("not json"))
			return
		}
		http.Error(w, "boom", 500)
	}))
	defer bad.Close()
	env = map[string]string{"TSUMUGI_URL": bad.URL, "TSUMUGI_TOKEN": "tsu_wrong"}
	for _, sub := range []string{"session-start", "user-prompt", "stop"} {
		if out := r.run(sub, stdin, env); out != "" {
			t.Errorf("%s with bad server printed %q", sub, out)
		}
	}

	// Timeout: a hanging server.
	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		select {
		case <-release:
		case <-time.After(5 * time.Second):
		}
	}))
	defer slow.Close()
	defer close(release)
	start := time.Now()
	if out := r.run("stop", stdin, map[string]string{"TSUMUGI_URL": slow.URL, "TSUMUGI_TOKEN": "t"}); out != "" || time.Since(start) > 3*time.Second {
		t.Errorf("timeout: out=%q after %v", out, time.Since(start))
	}
	if !strings.Contains(r.logText(), "timeout") {
		t.Errorf("no timeout line:\n%s", r.logText())
	}

	// Garbage stdin, unknown subcommand, no args.
	if out := r.run("stop", "not json", r.env()); out != "" {
		t.Errorf("garbage stdin printed %q", out)
	}
	if out := r.run("bogus", stdin, r.env()); out != "" {
		t.Errorf("unknown subcommand printed %q", out)
	}
	hookcli.Run(context.Background(), hookcli.Env{Stdin: strings.NewReader(""), Stdout: &bytes.Buffer{}, Getenv: func(string) string { return "" }})
}

func TestTokenFile(t *testing.T) {
	r := newRig(t, 5)
	stdin := `{"session_id":"s9","cwd":"` + r.home + `"}`
	dir := filepath.Join(r.home, ".config", "tsumugi")
	os.MkdirAll(dir, 0o700)
	tf := filepath.Join(dir, "token")
	os.WriteFile(tf, []byte(r.token+"\n"), 0o644)
	os.Chmod(tf, 0o644)

	out := r.run("session-start", stdin, map[string]string{"TSUMUGI_URL": r.url})
	if !strings.Contains(out, "session_id: s9") {
		t.Fatalf("token file not used: %q", out)
	}
	if !strings.Contains(r.logText(), "permissions") {
		t.Errorf("no permission warning:\n%s", r.logText())
	}
	// Env wins over the file.
	r2 := r.run("session-start", stdin, map[string]string{"TSUMUGI_URL": r.url, "TSUMUGI_TOKEN": "tsu_wrong"})
	if r2 != "" {
		t.Errorf("env token should take precedence, got %q", r2)
	}
}

func TestTokenFileEnv(t *testing.T) {
	r := newRig(t, 5)
	stdin := `{"session_id":"s10","cwd":"` + r.home + `"}`
	custom := filepath.Join(r.home, "secrets", "tok")
	os.MkdirAll(filepath.Dir(custom), 0o700)
	os.WriteFile(custom, []byte(r.token+"\n"), 0o600)
	// A wrong default file must lose to TSUMUGI_TOKEN_FILE.
	def := filepath.Join(r.home, ".config", "tsumugi")
	os.MkdirAll(def, 0o700)
	os.WriteFile(filepath.Join(def, "token"), []byte("tsu_wrong\n"), 0o600)

	for name, path := range map[string]string{"absolute": custom, "tilde": "~/secrets/tok"} {
		out := r.run("session-start", stdin, map[string]string{"TSUMUGI_URL": r.url, "TSUMUGI_TOKEN_FILE": path})
		if !strings.Contains(out, "session_id: s10") {
			t.Errorf("%s: token file not used: %q", name, out)
		}
	}
	// TSUMUGI_TOKEN wins over TSUMUGI_TOKEN_FILE.
	out := r.run("session-start", stdin, map[string]string{"TSUMUGI_URL": r.url, "TSUMUGI_TOKEN": "tsu_wrong", "TSUMUGI_TOKEN_FILE": custom})
	if out != "" {
		t.Errorf("TSUMUGI_TOKEN should take precedence, got %q", out)
	}
	// A missing TSUMUGI_TOKEN_FILE falls back to the default file (wrong token here: silent).
	out = r.run("session-start", stdin, map[string]string{"TSUMUGI_URL": r.url, "TSUMUGI_TOKEN_FILE": filepath.Join(r.home, "none")})
	if out != "" {
		t.Errorf("fallback to default file expected to use the wrong token, got %q", out)
	}
}

func TestProject(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if got := hookcli.Project(ctx, dir); got != dir {
		t.Errorf("no repo: %q", got)
	}
	for _, c := range [][]string{{"init", "-q"}, {"remote", "add", "origin", "https://user:pw@github.com/archfill/tsumugi.git"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, c...)...).CombinedOutput(); err != nil {
			t.Skipf("git unavailable: %v %s", err, out)
		}
	}
	got := hookcli.Project(ctx, dir)
	if got != "github.com/archfill/tsumugi" {
		t.Errorf("with origin: %q", got)
	}
	for in, want := range map[string]string{
		"git@github.com:archfill/tsumugi.git":             "github.com/archfill/tsumugi",
		"ssh://git@github.com/archfill/tsumugi.git":       "github.com/archfill/tsumugi",
		"https://ghp_abcdef@github.com/archfill/tsumugi":  "github.com/archfill/tsumugi",
		"https://u:p@git.example.com:8443/team/repo.git/": "git.example.com/team/repo",
	} {
		if got := hookcli.NormalizeRemote(in); got != want {
			t.Errorf("NormalizeRemote(%q) = %q, want %q", in, got, want)
		}
	}
}
