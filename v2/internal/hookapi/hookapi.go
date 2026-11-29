// Package hookapi defines the JSON wire format between tsumugi-hook and the
// server's /hook/* endpoints.
package hookapi

// Endpoint paths.
const (
	PathSessionStart = "/hook/session-start"
	PathPrompt       = "/hook/prompt"
	PathStop         = "/hook/stop"
)

// SessionStartRequest is the body of POST /hook/session-start.
type SessionStartRequest struct {
	SessionID string `json:"session_id"`
	Project   string `json:"project"`
	Source    string `json:"source,omitempty"`
}

// SessionStartResponse carries the text to inject at session start.
type SessionStartResponse struct {
	Context string `json:"context"`
}

// PromptRequest is the body of POST /hook/prompt.
type PromptRequest struct {
	SessionID string `json:"session_id"`
	Project   string `json:"project"`
	Prompt    string `json:"prompt"`
}

// StopRequest is the body of POST /hook/stop.
type StopRequest struct {
	SessionID            string `json:"session_id"`
	Project              string `json:"project"`
	LastAssistantMessage string `json:"last_assistant_message"`
	StopHookActive       bool   `json:"stop_hook_active"`
}

// StopResponse says whether to block the stop and why.
type StopResponse struct {
	Block  bool   `json:"block"`
	Reason string `json:"reason,omitempty"`
}
