package store

import (
	"context"
	"path/filepath"
	"testing"
)

// Turns have no write path yet (step 2); this checks the table, trigger and search.
func TestSearchTurns(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a, _ := s.InsertAgent(ctx, "claude-code", "mac", "h")
	must := func(_ any, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.db.ExecContext(ctx, `INSERT INTO sessions (id, agent_id, project, started_at) VALUES ('s1', ?, 'p', ?)`, a.ID, Now()))
	must(s.db.ExecContext(ctx, `INSERT INTO turns (id, session_id, seq, prompt, reply, created_at) VALUES (?, 's1', 1, '続きをやろう', '前回は認証まで終わりました', ?)`, NewID(), Now()))

	for _, tc := range []struct {
		terms []string
		want  int
	}{{[]string{"続き"}, 1}, {[]string{"認証まで"}, 1}, {[]string{"続き", "認証まで"}, 1}, {[]string{"画面"}, 0}} {
		hits, err := s.Search(ctx, tc.terms, "p", 10)
		if err != nil || len(hits) != tc.want {
			t.Errorf("%v: hits=%d err=%v", tc.terms, len(hits), err)
		}
	}
}
