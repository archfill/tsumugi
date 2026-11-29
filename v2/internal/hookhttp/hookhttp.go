// Package hookhttp serves the /hook/* endpoints and hands the input to the
// hook use cases. It decides nothing itself.
package hookhttp

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/archfill/tsumugi/v2/internal/auth"
	"github.com/archfill/tsumugi/v2/internal/hook"
	"github.com/archfill/tsumugi/v2/internal/hookapi"
)

const maxBody = 4 << 20

// Handler returns the hook endpoints. It expects auth.Middleware to have run.
func Handler(svc *hook.Service) http.Handler {
	h := &handlers{svc: svc}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+hookapi.PathSessionStart, h.sessionStart)
	mux.HandleFunc("POST "+hookapi.PathPrompt, h.prompt)
	mux.HandleFunc("POST "+hookapi.PathStop, h.stop)
	return mux
}

type handlers struct{ svc *hook.Service }

func decode(w http.ResponseWriter, r *http.Request, v any) (agentID string, ok bool) {
	a, found := auth.AgentFrom(r.Context())
	if !found {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return "", false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return "", false
	}
	return a.ID, true
}

func fail(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, hook.ErrInvalid):
		http.Error(w, err.Error(), http.StatusBadRequest)
	case errors.Is(err, hook.ErrConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		http.Error(w, "internal error", http.StatusInternalServerError)
	}
}

func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func (h *handlers) sessionStart(w http.ResponseWriter, r *http.Request) {
	var in hookapi.SessionStartRequest
	agent, ok := decode(w, r, &in)
	if !ok {
		return
	}
	ctxText, err := h.svc.SessionStart(r.Context(), agent, in.SessionID, in.Project)
	if err != nil {
		fail(w, err)
		return
	}
	write(w, hookapi.SessionStartResponse{Context: ctxText})
}

func (h *handlers) prompt(w http.ResponseWriter, r *http.Request) {
	var in hookapi.PromptRequest
	agent, ok := decode(w, r, &in)
	if !ok {
		return
	}
	if err := h.svc.Prompt(r.Context(), agent, in.SessionID, in.Project, in.Prompt); err != nil {
		fail(w, err)
		return
	}
	write(w, struct{}{})
}

func (h *handlers) stop(w http.ResponseWriter, r *http.Request) {
	var in hookapi.StopRequest
	agent, ok := decode(w, r, &in)
	if !ok {
		return
	}
	res, err := h.svc.Stop(r.Context(), agent, in.SessionID, in.Project, in.LastAssistantMessage, in.StopHookActive)
	if err != nil {
		fail(w, err)
		return
	}
	write(w, hookapi.StopResponse{Block: res.Block, Reason: res.Reason})
}
