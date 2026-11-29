// Package redact replaces secrets in text with [REDACTED:<kind>] markers.
//
// The rules lean toward missing nothing rather than avoiding false hits, but
// they only match known shapes, so ordinary prose, URLs, commit hashes, UUIDs
// and file paths pass through unchanged.
package redact

import (
	"regexp"
	"strings"
)

type rule struct {
	re   *regexp.Regexp
	repl string
}

// Whole-match rules, applied in order.
var rules = []rule{
	{regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?-----END [A-Z ]*PRIVATE KEY-----`), "[REDACTED:private_key]"},
	// A block whose END line was cut off.
	{regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----[A-Za-z0-9+/=\s]*`), "[REDACTED:private_key]"},
	{regexp.MustCompile(`\btsu_[A-Za-z0-9_-]{43}`), "[REDACTED:tsumugi_token]"},
	{regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{20,}`), "[REDACTED:anthropic_key]"},
	{regexp.MustCompile(`\bsk-(?:proj-)?[A-Za-z0-9_-]{20,}`), "[REDACTED:openai_key]"},
	{regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{22,}`), "[REDACTED:github_token]"},
	{regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`), "[REDACTED:github_token]"},
	{regexp.MustCompile(`\bxox[abpr]-[A-Za-z0-9-]{10,}`), "[REDACTED:slack_token]"},
	{regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`), "[REDACTED:aws_access_key_id]"},
	{regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`), "[REDACTED:google_api_key]"},
	{regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]{5,}`), "[REDACTED:jwt]"},
}

// scheme://user:pass@host — only user:pass is replaced.
var urlCreds = regexp.MustCompile(`([A-Za-z][A-Za-z0-9+.-]*://)[^\s/@:]+:[^\s/@]+@`)

// Authorization: Bearer <value>, and a bare long "Bearer <value>".
var (
	authBearer = regexp.MustCompile(`(?i)(authorization["']?[ \t]*[:=][ \t]*["']?bearer[ \t]+)[^\s"']+`)
	bareBearer = regexp.MustCompile(`(?i)(\bbearer[ \t]+)[A-Za-z0-9._~+/=-]{20,}`)
)

// key = value / key: value / "key": "value". Group 1 is the key, group 2 the
// separator, group 3 the value. The key may carry a prefix (GITHUB_TOKEN) or a
// suffix after a separator (token_value) but is not a longer word (tokenizer).
var assign = regexp.MustCompile(`(?i)\b([a-z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key|apikey|access[_-]?key|client[_-]?secret)(?:[_.-][a-z0-9_.-]*)?)(["']?[ \t]*[:=][ \t]*)("[^"\n]*"|'[^'\n]*'|[^\s"',;]+)`)

// Redact returns s with secrets replaced by [REDACTED:<kind>] markers.
// It is idempotent.
func Redact(s string) string {
	if s == "" {
		return s
	}
	for _, r := range rules {
		s = r.re.ReplaceAllString(s, r.repl)
	}
	s = urlCreds.ReplaceAllString(s, "${1}[REDACTED:url_credentials]@")
	s = authBearer.ReplaceAllString(s, "${1}[REDACTED:bearer]")
	s = bareBearer.ReplaceAllString(s, "${1}[REDACTED:bearer]")
	s = assign.ReplaceAllStringFunc(s, func(m string) string {
		sub := assign.FindStringSubmatch(m)
		key, sep, val := sub[1], sub[2], sub[3]
		inner := strings.Trim(val, `"'`)
		// Leave references and already-redacted values alone.
		if inner == "" || strings.HasPrefix(inner, "op://") || strings.HasPrefix(inner, "[REDACTED:") {
			return m
		}
		if q := val[0]; q == '"' || q == '\'' {
			return key + sep + string(q) + "[REDACTED:secret]" + string(q)
		}
		return key + sep + "[REDACTED:secret]"
	})
	return s
}
