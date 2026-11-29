// Package ui serves the read-only pages (html/template + htmx) for reading
// reports and conversations and for the experiment's numbers.
//
// The pages have no login of their own. Serve them only on a listener that
// sits behind forward auth, never on the listener that serves /mcp and /hook.
package ui

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/archfill/tsumugi/v2/internal/report"
	"github.com/archfill/tsumugi/v2/internal/store"
)

//go:embed templates/*.html static
var assets embed.FS

const csp = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; frame-ancestors 'none'"

// jst is Japan Standard Time (no daylight saving, so a fixed zone is exact
// and needs no tz database in the container).
var jst = time.FixedZone("Asia/Tokyo", 9*3600)

var statusLabels = map[string]string{
	report.StatusInProgress: "進行中",
	report.StatusPaused:     "止めた",
	report.StatusDone:       "済み",
}

type server struct {
	st    *store.Store
	rep   *report.Service
	pages map[string]*template.Template
	now   func() time.Time
}

// Handler returns the pages' handler.
func Handler(st *store.Store, rep *report.Service) http.Handler {
	s := &server{st: st, rep: rep, now: time.Now, pages: map[string]*template.Template{}}
	funcs := template.FuncMap{
		"jst":    fmtTime,
		"status": func(v string) string { return statusLabels[v] },
	}
	for _, name := range []string{"index", "task", "session", "search", "stats", "notfound"} {
		t, err := template.New(name).Funcs(funcs).ParseFS(assets, "templates/base.html", "templates/_*.html", "templates/"+name+".html")
		if err != nil {
			panic("ui: " + err.Error())
		}
		s.pages[name] = t
	}
	static, err := fs.Sub(assets, "static")
	if err != nil {
		panic("ui: " + err.Error())
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.tasks)
	mux.HandleFunc("GET /tasks", s.tasks)
	mux.HandleFunc("GET /tasks/{id}", s.task)
	mux.HandleFunc("GET /sessions/{id}", s.session)
	mux.HandleFunc("GET /search", s.search)
	mux.HandleFunc("GET /stats", s.stats)
	mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	mux.HandleFunc("/", s.notFound)
	return secure(mux)
}

// secure adds the response headers every page and file carries.
func secure(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

// fmtTime shows an RFC 3339 UTC time as JST; unparseable input is shown as is.
func fmtTime(v string) string {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return v
	}
	return t.In(jst).Format("2006-01-02 15:04")
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// agentLabels maps agent IDs to "harness on device".
func (s *server) agentLabels(ctx context.Context) (map[string]string, []store.Agent, error) {
	as, err := s.st.ListAgents(ctx)
	if err != nil {
		return nil, nil, err
	}
	m := make(map[string]string, len(as))
	for _, a := range as {
		m[a.ID] = a.Harness + " on " + a.Device
	}
	return m, as, nil
}

func label(m map[string]string, id string) string {
	if v, ok := m[id]; ok {
		return v
	}
	return id
}

func (s *server) render(w http.ResponseWriter, status int, page, block string, data map[string]any) {
	var buf bytes.Buffer
	var err error
	if block == "" {
		err = s.pages[page].ExecuteTemplate(&buf, "base.html", data)
	} else {
		err = s.pages[page].ExecuteTemplate(&buf, block, data)
	}
	if err != nil {
		log.Printf("ui: render %s: %v", page, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Add("Vary", "HX-Request")
	w.WriteHeader(status)
	w.Write(buf.Bytes())
}

func (s *server) fail(w http.ResponseWriter, err error) {
	log.Printf("ui: %v", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func (s *server) notFound(w http.ResponseWriter, _ *http.Request) {
	s.render(w, http.StatusNotFound, "notfound", "", map[string]any{"Title": "見つかりません"})
}

// ---- 作業の一覧 ----

var statusFilters = map[string][]string{
	"active":                {report.StatusInProgress, report.StatusPaused},
	report.StatusInProgress: {report.StatusInProgress},
	report.StatusPaused:     {report.StatusPaused},
	report.StatusDone:       {report.StatusDone},
	"all":                   nil,
}

type statusOption struct{ Value, Label string }

var statusOptions = []statusOption{
	{"active", "進行中＋止めた"}, {report.StatusInProgress, "進行中"}, {report.StatusPaused, "止めた"},
	{report.StatusDone, "済み"}, {"all", "すべて"},
}

type taskRow struct {
	ID, Title, Project, Status, UpdatedAt, Remaining, LastAgent string
}

func (s *server) tasks(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	q := r.URL.Query()
	project := strings.TrimSpace(q.Get("project"))
	agent := q.Get("agent")
	status := q.Get("status")
	statuses, ok := statusFilters[status]
	if !ok {
		status, statuses = "active", statusFilters["active"]
	}
	labels, agents, err := s.agentLabels(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	projects, err := s.st.ListProjects(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	tasks, err := s.st.ListTasksByAgent(ctx, project, statuses, agent)
	if err != nil {
		s.fail(w, err)
		return
	}
	rows := make([]taskRow, 0, len(tasks))
	for _, t := range tasks {
		row := taskRow{ID: t.ID, Title: t.Title, Project: t.Project, Status: t.Status,
			UpdatedAt: t.UpdatedAt, Remaining: oneLine(t.Remaining, 140)}
		if t.LastReportAgent != "" {
			row.LastAgent = label(labels, t.LastReportAgent)
		}
		rows = append(rows, row)
	}
	data := map[string]any{
		"Title": "作業の一覧", "Active": "tasks",
		"Rows": rows, "Projects": projects, "Agents": agents, "Labels": labels,
		"Project": project, "Status": status, "Agent": agent, "StatusOptions": statusOptions,
	}
	if r.Header.Get("HX-Request") == "true" && r.Header.Get("HX-Boosted") != "true" {
		s.render(w, http.StatusOK, "index", "tasklist", data)
		return
	}
	s.render(w, http.StatusOK, "index", "", data)
}

// ---- 作業の中身 ----

type reportView struct {
	store.Report
	From   string
	Places []string
}

func (s *server) task(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	t, err := s.st.GetTask(ctx, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	reports, err := s.st.ReportsForTask(ctx, t.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	labels, _, err := s.agentLabels(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	views := make([]reportView, 0, len(reports))
	for _, rp := range reports {
		v := reportView{Report: rp, From: label(labels, rp.AgentID)}
		_ = json.Unmarshal([]byte(rp.Places), &v.Places)
		views = append(views, v)
	}
	s.render(w, http.StatusOK, "task", "", map[string]any{
		"Title": t.Title, "Active": "tasks", "Task": t, "Reports": views,
	})
}

// ---- セッション ----

func (s *server) session(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	se, err := s.st.GetSession(ctx, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, err)
		return
	}
	turns, err := s.st.TurnsForSession(ctx, se.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	reports, err := s.st.ReportsForSession(ctx, se.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	checks, err := s.st.StopChecksForSession(ctx, se.ID)
	if err != nil {
		s.fail(w, err)
		return
	}
	labels, _, err := s.agentLabels(ctx)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, http.StatusOK, "session", "", map[string]any{
		"Title": "セッション", "Active": "", "Session": se, "Agent": label(labels, se.AgentID),
		"Turns": turns, "Reports": reports, "Checks": checks,
	})
}
