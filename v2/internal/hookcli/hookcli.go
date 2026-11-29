// Package hookcli is the body of the tsumugi-hook command: it reads a harness
// hook's JSON from stdin, talks to the tsumugi server and prints the hook
// output. It never fails the hook: any problem ends in exit 0 with no output
// and one line in the log file.
package hookcli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/archfill/tsumugi/v2/internal/hookapi"
	"github.com/archfill/tsumugi/v2/internal/redact"
)

// Env is everything Run needs from the outside, so tests can replace it.
type Env struct {
	Args    []string
	Stdin   io.Reader
	Stdout  io.Writer
	Getenv  func(string) string
	HomeDir string
	Now     func() time.Time

	// Timeouts; zero means the defaults (3s for session-start, 2s otherwise).
	StartTimeout time.Duration
	Timeout      time.Duration
}

// input holds the fields shared by Claude Code and Codex. Unknown fields are ignored.
type input struct {
	SessionID            string  `json:"session_id"`
	Cwd                  string  `json:"cwd"`
	Source               string  `json:"source"`
	Prompt               string  `json:"prompt"`
	LastAssistantMessage *string `json:"last_assistant_message"`
	StopHookActive       bool    `json:"stop_hook_active"`
}

// Run executes one hook invocation. The caller exits 0 regardless.
func Run(ctx context.Context, e Env) {
	if len(e.Args) == 0 {
		return
	}
	event := e.Args[0]
	l := &logger{path: filepath.Join(e.HomeDir, ".cache", "tsumugi", "hook.log"), now: e.Now, event: event}
	defer func() {
		if recover() != nil {
			l.logf("internal error")
		}
	}()

	base := strings.TrimRight(strings.TrimSpace(e.Getenv("TSUMUGI_URL")), "/")
	if base == "" {
		return
	}
	token := strings.TrimSpace(e.Getenv("TSUMUGI_TOKEN"))
	if token == "" {
		if p := strings.TrimSpace(e.Getenv("TSUMUGI_TOKEN_FILE")); p != "" {
			token = readTokenFile(expandHome(p, e.HomeDir), l)
		}
	}
	if token == "" {
		token = readTokenFile(filepath.Join(e.HomeDir, ".config", "tsumugi", "token"), l)
	}
	if token == "" {
		return
	}

	var in input
	if err := json.NewDecoder(io.LimitReader(e.Stdin, 16<<20)).Decode(&in); err != nil {
		l.logf("bad stdin json")
		return
	}
	if strings.TrimSpace(in.SessionID) == "" {
		l.logf("no session_id in input")
		return
	}
	project := Project(ctx, in.Cwd)

	timeout := e.Timeout
	if timeout == 0 {
		timeout = 2 * time.Second
	}
	var path string
	var body any
	switch event {
	case "session-start":
		if e.StartTimeout != 0 {
			timeout = e.StartTimeout
		} else {
			timeout = 3 * time.Second
		}
		path = hookapi.PathSessionStart
		body = hookapi.SessionStartRequest{SessionID: in.SessionID, Project: project, Source: in.Source}
	case "user-prompt":
		path = hookapi.PathPrompt
		body = hookapi.PromptRequest{SessionID: in.SessionID, Project: project, Prompt: redact.Redact(in.Prompt)}
	case "stop":
		msg := ""
		if in.LastAssistantMessage != nil {
			msg = redact.Redact(*in.LastAssistantMessage)
		}
		path = hookapi.PathStop
		body = hookapi.StopRequest{SessionID: in.SessionID, Project: project, LastAssistantMessage: msg, StopHookActive: in.StopHookActive}
	default:
		l.logf("unknown subcommand")
		return
	}

	raw, status, err := post(ctx, base+path, token, body, timeout)
	if err != nil {
		l.logf("request failed: %s", errKind(err))
		return
	}
	if status != http.StatusOK {
		l.logf("server returned %d", status)
		return
	}

	switch event {
	case "session-start":
		var r hookapi.SessionStartResponse
		if json.Unmarshal(raw, &r) != nil {
			l.logf("bad response")
			return
		}
		if r.Context == "" {
			return
		}
		out, _ := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{
			"hookEventName": "SessionStart", "additionalContext": r.Context}})
		fmt.Fprintln(e.Stdout, string(out))
	case "stop":
		var r hookapi.StopResponse
		if json.Unmarshal(raw, &r) != nil {
			l.logf("bad response")
			return
		}
		if r.Block {
			out, _ := json.Marshal(map[string]string{"decision": "block", "reason": r.Reason})
			fmt.Fprintln(e.Stdout, string(out))
			return
		}
		// Codex requires JSON on stdout for Stop ("plain text is invalid"); an
		// empty object is valid for both Codex and Claude Code and means "no decision".
		fmt.Fprintln(e.Stdout, "{}")
	}
	// user-prompt prints nothing: Codex would add plain text to the context.
}

func post(ctx context.Context, endpoint, token string, body any, timeout time.Duration) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	buf, err := json.Marshal(body)
	if err != nil {
		return nil, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(buf))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return raw, resp.StatusCode, err
}

// errKind describes an error without its text, which could carry URLs or data.
func errKind(err error) string {
	switch {
	case os.IsTimeout(err), strings.Contains(err.Error(), "deadline exceeded"):
		return "timeout"
	default:
		return "network or read error"
	}
}

// expandHome expands a leading "~" or "~/" to home.
func expandHome(p, home string) string {
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(home, p[2:])
	}
	return p
}

func readTokenFile(path string, l *logger) string {
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	if info.Mode().Perm() != 0o600 {
		l.logf("token file permissions are %o, expected 600", info.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Project names the project of cwd: the git origin URL without credentials,
// or the absolute cwd if there is no origin.
func Project(ctx context.Context, cwd string) string {
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	if abs, err := filepath.Abs(cwd); err == nil {
		cwd = abs
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", cwd, "remote", "get-url", "origin").Output()
	if err != nil {
		return redact.Redact(cwd)
	}
	remote := strings.TrimSpace(string(out))
	if remote == "" {
		return redact.Redact(cwd)
	}
	return NormalizeRemote(remote)
}

// NormalizeRemote turns a git remote URL into host/path (no scheme, user,
// password or .git suffix) so that ssh and https clones of one repository, on
// any device, give the same project name.
func NormalizeRemote(remote string) string {
	host, path := "", ""
	if u, err := url.Parse(remote); err == nil && u.Host != "" {
		host, path = u.Hostname(), u.Path
	} else if at := strings.Index(remote, "@"); at >= 0 && strings.Contains(remote[at:], ":") {
		// scp-like: git@github.com:owner/repo.git
		rest := remote[at+1:]
		host, path, _ = strings.Cut(rest, ":")
	} else {
		return redact.Redact(remote)
	}
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	return redact.Redact(host + "/" + path)
}

type logger struct {
	path  string
	now   func() time.Time
	event string
}

func (l *logger) logf(format string, a ...any) {
	if l.now == nil {
		l.now = time.Now
	}
	if err := os.MkdirAll(filepath.Dir(l.path), 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s %s\n", l.now().UTC().Format(time.RFC3339), l.event, fmt.Sprintf(format, a...))
}
