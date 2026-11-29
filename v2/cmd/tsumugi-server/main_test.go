package main

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/archfill/tsumugi/v2/internal/config"
	"github.com/archfill/tsumugi/v2/internal/store"
)

func status(t *testing.T, h http.Handler, method, path string) int {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, path, nil))
	return rec.Code
}

// The two listeners must not share routes: the pages have no login, so they
// must not be reachable from the API side, and /mcp and /hook must not exist
// on the pages side.
func TestListenersAreSeparate(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	api := apiHandler(st, config.Config{ReportEveryTurns: 5})
	pages := uiHandler(st)

	for _, p := range []string{"/", "/tasks", "/tasks/x", "/sessions/x", "/search", "/stats", "/static/htmx.min.js", "/static/app.css"} {
		if c := status(t, api, "GET", p); c != http.StatusNotFound {
			t.Errorf("API listener serves %s: %d", p, c)
		}
	}
	// Reachable (and refused for lack of a token) only on the API side.
	if c := status(t, api, "POST", "/mcp"); c != http.StatusUnauthorized {
		t.Errorf("API /mcp without token = %d, want 401", c)
	}
	if c := status(t, api, "POST", "/hook/stop"); c != http.StatusUnauthorized {
		t.Errorf("API /hook/stop without token = %d, want 401", c)
	}
	for _, m := range []string{"GET", "POST"} {
		for _, p := range []string{"/mcp", "/hook/stop", "/hook/session-start", "/healthz"} {
			if c := status(t, pages, m, p); c != http.StatusNotFound {
				t.Errorf("pages listener %s %s = %d, want 404", m, p, c)
			}
		}
	}
	if c := status(t, pages, "GET", "/"); c != http.StatusOK {
		t.Errorf("pages / = %d", c)
	}
}

func TestHealthcheck(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	srv := httptest.NewServer(apiHandler(st, config.Config{ReportEveryTurns: 5}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(srv.URL, "http://"))

	if err := healthcheck(context.Background(), ":"+port, 2*time.Second); err != nil {
		t.Errorf("healthy server: %v", err)
	}
	// Nothing listening: the port of a closed server.
	srv.Close()
	if err := healthcheck(context.Background(), ":"+port, 2*time.Second); err == nil {
		t.Error("closed server should fail")
	}
	// Non-200.
	bad := httptest.NewServer(http.NotFoundHandler())
	defer bad.Close()
	_, badPort, _ := net.SplitHostPort(strings.TrimPrefix(bad.URL, "http://"))
	if err := healthcheck(context.Background(), ":"+badPort, 2*time.Second); err == nil {
		t.Error("404 should fail")
	}
	if err := healthcheck(context.Background(), "nonsense", time.Second); err == nil {
		t.Error("bad listen should fail")
	}
}

func TestCheckDBDir(t *testing.T) {
	dir := t.TempDir()
	if err := checkDBDir(filepath.Join(dir, "x.db")); err != nil {
		t.Errorf("writable dir: %v", err)
	}
	if err := checkDBDir(filepath.Join(dir, "missing", "x.db")); err == nil {
		t.Error("missing dir should fail")
	}
	if os.Geteuid() != 0 {
		ro := filepath.Join(dir, "ro")
		os.Mkdir(ro, 0o500)
		if err := checkDBDir(filepath.Join(ro, "x.db")); err == nil || !strings.Contains(err.Error(), "not writable") {
			t.Errorf("read-only dir: %v", err)
		}
	}
}
