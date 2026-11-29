package store

import (
	"context"
	"sort"
	"strings"
	"unicode/utf8"
)

// SearchHit is one full-text search result.
type SearchHit struct {
	Kind      string // "report" or "turn"
	ID        string
	TaskID    string // reports only
	TaskTitle string // reports only
	SessionID string
	Project   string
	CreatedAt string
	Text      string
}

// Search finds reports and turns containing every term in terms. Terms of
// three or more characters use the FTS5 trigram index; shorter ones fall back
// to LIKE because trigram cannot index them.
func (s *Store) Search(ctx context.Context, terms []string, project string, limit int) ([]SearchHit, error) {
	var long, short []string
	for _, t := range terms {
		if utf8.RuneCountInString(t) >= 3 {
			long = append(long, t)
		} else {
			short = append(short, t)
		}
	}
	reports, err := s.searchReports(ctx, long, short, project, limit)
	if err != nil {
		return nil, err
	}
	turns, err := s.searchTurns(ctx, long, short, project, limit)
	if err != nil {
		return nil, err
	}
	all := append(reports, turns...)
	sort.SliceStable(all, func(i, j int) bool { return all[i].ID > all[j].ID })
	if len(all) > limit {
		all = all[:limit]
	}
	return all, nil
}

func matchExpr(long []string) string {
	parts := make([]string, len(long))
	for i, t := range long {
		parts[i] = `"` + strings.ReplaceAll(t, `"`, `""`) + `"`
	}
	return strings.Join(parts, " AND ")
}

func likeArg(t string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + r.Replace(t) + "%"
}

func (s *Store) searchReports(ctx context.Context, long, short []string, project string, limit int) ([]SearchHit, error) {
	q := `SELECT r.id, r.task_id, t.title, r.session_id, t.project, r.created_at, r.result
	      FROM reports r JOIN tasks t ON t.id = r.task_id WHERE 1 = 1`
	var args []any
	if len(long) > 0 {
		q += ` AND r.rowid IN (SELECT rowid FROM reports_fts WHERE reports_fts MATCH ?)`
		args = append(args, matchExpr(long))
	}
	for _, t := range short {
		q += ` AND (r.result LIKE ? ESCAPE '\' OR r.background LIKE ? ESCAPE '\' OR r.decisions LIKE ? ESCAPE '\'
		        OR r.remaining LIKE ? ESCAPE '\' OR r.open_questions LIKE ? ESCAPE '\' OR t.title LIKE ? ESCAPE '\')`
		a := likeArg(t)
		args = append(args, a, a, a, a, a, a)
	}
	if project != "" {
		q += ` AND t.project = ?`
		args = append(args, project)
	}
	q += ` ORDER BY r.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		h := SearchHit{Kind: "report"}
		if err := rows.Scan(&h.ID, &h.TaskID, &h.TaskTitle, &h.SessionID, &h.Project, &h.CreatedAt, &h.Text); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (s *Store) searchTurns(ctx context.Context, long, short []string, project string, limit int) ([]SearchHit, error) {
	q := `SELECT u.id, u.session_id, se.project, u.created_at, u.prompt || char(10) || u.reply
	      FROM turns u JOIN sessions se ON se.id = u.session_id WHERE 1 = 1`
	var args []any
	if len(long) > 0 {
		q += ` AND u.rowid IN (SELECT rowid FROM turns_fts WHERE turns_fts MATCH ?)`
		args = append(args, matchExpr(long))
	}
	for _, t := range short {
		q += ` AND (u.prompt LIKE ? ESCAPE '\' OR u.reply LIKE ? ESCAPE '\')`
		a := likeArg(t)
		args = append(args, a, a)
	}
	if project != "" {
		q += ` AND se.project = ?`
		args = append(args, project)
	}
	q += ` ORDER BY u.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SearchHit
	for rows.Next() {
		h := SearchHit{Kind: "turn"}
		if err := rows.Scan(&h.ID, &h.SessionID, &h.Project, &h.CreatedAt, &h.Text); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}
