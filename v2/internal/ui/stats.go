package ui

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/archfill/tsumugi/v2/internal/store"
)

const defaultStatsDays = 30

// statRow is one line of /stats (one agent, or the total).
type statRow struct {
	Label             string
	Sessions, Turns   int
	Reports           int
	ReportsPerSession string
	Checks, Blocked   int
	Followed          int
	FollowedRate      string
	AvgLen, MedianLen string
}

func ratio(n, d int) string {
	if d == 0 {
		return "-"
	}
	return fmt.Sprintf("%.2f", float64(n)/float64(d))
}

func percent(n, d int) string {
	if d == 0 {
		return "-"
	}
	return fmt.Sprintf("%.0f%%", float64(n)*100/float64(d))
}

func lenStats(lens []int) (avg, median string) {
	if len(lens) == 0 {
		return "-", "-"
	}
	sorted := append([]int(nil), lens...)
	sort.Ints(sorted)
	sum := 0
	for _, n := range sorted {
		sum += n
	}
	var med float64
	if m := len(sorted); m%2 == 1 {
		med = float64(sorted[m/2])
	} else {
		med = float64(sorted[m/2-1]+sorted[m/2]) / 2
	}
	return fmt.Sprintf("%.0f", float64(sum)/float64(len(sorted))), fmt.Sprintf("%.0f", med)
}

func makeRow(label string, c store.AgentCounts) statRow {
	avg, med := lenStats(c.ReportLens)
	return statRow{
		Label: label, Sessions: c.Sessions, Turns: c.Turns, Reports: c.Reports,
		ReportsPerSession: ratio(c.Reports, c.Sessions),
		Checks:            c.StopChecks, Blocked: c.Blocked, Followed: c.Followed,
		FollowedRate: percent(c.Followed, c.Blocked), AvgLen: avg, MedianLen: med,
	}
}

// statRows builds one row per agent plus a total row last.
func (s *server) statRows(r *http.Request, days int) ([]statRow, error) {
	ctx := r.Context()
	since := ""
	if days > 0 {
		since = s.now().UTC().AddDate(0, 0, -days).Format(time.RFC3339)
	}
	counts, err := s.st.StatsSince(ctx, since)
	if err != nil {
		return nil, err
	}
	labels, agents, err := s.agentLabels(ctx)
	if err != nil {
		return nil, err
	}
	var rows []statRow
	var total store.AgentCounts
	for _, a := range agents {
		c, ok := counts[a.ID]
		if !ok {
			c = &store.AgentCounts{}
		}
		name := labels[a.ID]
		if a.RevokedAt != "" {
			name += "（失効）"
		}
		rows = append(rows, makeRow(name, *c))
		total.Sessions += c.Sessions
		total.Turns += c.Turns
		total.Reports += c.Reports
		total.ReportLens = append(total.ReportLens, c.ReportLens...)
		total.StopChecks += c.StopChecks
		total.Blocked += c.Blocked
		total.Followed += c.Followed
	}
	return append(rows, makeRow("合計", total)), nil
}

var daysOptions = []int{7, 30, 90, 365, 0}

func (s *server) stats(w http.ResponseWriter, r *http.Request) {
	days := defaultStatsDays
	if v := r.URL.Query().Get("days"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 && n <= 3650 {
			days = n
		}
	}
	rows, err := s.statRows(r, days)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.render(w, http.StatusOK, "stats", "", map[string]any{
		"Title": "数字", "Active": "stats", "Rows": rows, "Days": days, "DaysOptions": daysOptions,
	})
}
