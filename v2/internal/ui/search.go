package ui

import (
	"errors"
	"net/http"
	"strings"
	"unicode"

	"github.com/archfill/tsumugi/v2/internal/report"
)

const (
	searchLimit   = 50
	snippetBefore = 60
	snippetAfter  = 120
)

type hitView struct {
	Kind, Link, Heading, Project, CreatedAt string
	Before, Match, After                    string
}

// snippet cuts text around the first occurrence of any term (compared
// case-insensitively, rune by rune). With no occurrence it returns the start.
func snippet(text string, terms []string) (before, match, after string) {
	rs := []rune(text)
	lower := make([]rune, len(rs))
	for i, c := range rs {
		lower[i] = unicode.ToLower(c)
	}
	best, bestLen := -1, 0
	for _, t := range terms {
		tr := []rune(strings.ToLower(t))
		if len(tr) == 0 {
			continue
		}
		for i := 0; i+len(tr) <= len(lower) && (best < 0 || i < best); i++ {
			if string(lower[i:i+len(tr)]) == string(tr) {
				best, bestLen = i, len(tr)
				break
			}
		}
	}
	if best < 0 {
		end := min(len(rs), snippetBefore+snippetAfter)
		return "", "", clip(string(rs[:end]), len(rs) > end)
	}
	from := max(0, best-snippetBefore)
	to := min(len(rs), best+bestLen+snippetAfter)
	before = string(rs[from:best])
	if from > 0 {
		before = "…" + before
	}
	return before, string(rs[best : best+bestLen]), clip(string(rs[best+bestLen:to]), to < len(rs))
}

func clip(s string, more bool) string {
	if more {
		return s + "…"
	}
	return s
}

func (s *server) search(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	project := strings.TrimSpace(r.URL.Query().Get("project"))
	projects, err := s.st.ListProjects(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	data := map[string]any{"Title": "検索", "Active": "search", "Q": q, "Project": project, "Projects": projects}
	if q != "" {
		hits, err := s.rep.Search(ctx, q, project, searchLimit)
		switch {
		case errors.Is(err, report.ErrInvalid):
			data["Error"] = err.Error()
		case err != nil:
			s.fail(w, err)
			return
		default:
			terms := strings.Fields(q)
			views := make([]hitView, 0, len(hits))
			for _, h := range hits {
				v := hitView{Kind: h.Kind, Project: h.Project, CreatedAt: h.CreatedAt}
				if h.Kind == "report" {
					v.Link, v.Heading = "/tasks/"+h.TaskID, h.TaskTitle
				} else {
					v.Link, v.Heading = "/sessions/"+h.SessionID, "会話"
				}
				v.Before, v.Match, v.After = snippet(h.Text, terms)
				views = append(views, v)
			}
			data["Hits"], data["Searched"] = views, true
		}
	}
	s.render(w, http.StatusOK, "search", "", data)
}
