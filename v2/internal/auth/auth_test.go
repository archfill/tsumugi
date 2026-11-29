package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/archfill/tsumugi/v2/internal/auth"
	"github.com/archfill/tsumugi/v2/internal/store"
)

func TestMiddleware(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	token, hash, _ := auth.NewToken()
	agent, err := st.InsertAgent(ctx, "claude-code", "mac", hash)
	if err != nil {
		t.Fatal(err)
	}
	var seen string
	h := auth.Middleware(st)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, _ := auth.AgentFrom(r.Context())
		seen = a.ID
	}))
	call := func(header string) int {
		seen = ""
		req := httptest.NewRequest("POST", "/mcp", nil)
		if header != "" {
			req.Header.Set("Authorization", header)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if c := call("Bearer " + token); c != 200 || seen != agent.ID {
		t.Fatalf("valid token: code=%d agent=%q", c, seen)
	}
	if c := call("Bearer wrong"); c != 401 {
		t.Fatalf("wrong token: %d", c)
	}
	if c := call(""); c != 401 {
		t.Fatalf("no header: %d", c)
	}
	if c := call(token); c != 401 {
		t.Fatalf("no scheme: %d", c)
	}
	if err := st.RevokeAgent(ctx, agent.ID); err != nil {
		t.Fatal(err)
	}
	if c := call("Bearer " + token); c != 401 {
		t.Fatalf("revoked token: %d", c)
	}
}
