package redact

import (
	"strings"
	"testing"
)

func TestRedactRules(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"private key", "a\n-----BEGIN OPENSSH PRIVATE KEY-----\nb3Blbn\nabc=\n-----END OPENSSH PRIVATE KEY-----\nb", "a\n[REDACTED:private_key]\nb"},
		{"private key cut off", "x -----BEGIN RSA PRIVATE KEY-----\nMIIEow", "x [REDACTED:private_key]"},
		{"github ghp", "t=ghp_" + strings.Repeat("a1", 18), "t=[REDACTED:github_token]"},
		{"github pat", "github_pat_" + strings.Repeat("A", 30) + "_x", "[REDACTED:github_token]"},
		{"github gho/ghs/ghu", "gho_" + strings.Repeat("b", 36) + " ghs_" + strings.Repeat("c", 36) + " ghu_" + strings.Repeat("d", 36),
			"[REDACTED:github_token] [REDACTED:github_token] [REDACTED:github_token]"},
		{"openai", "use sk-" + strings.Repeat("a", 40), "use [REDACTED:openai_key]"},
		{"openai proj", "sk-proj-" + strings.Repeat("a", 30) + "_-b", "[REDACTED:openai_key]"},
		{"anthropic", "sk-ant-api03-" + strings.Repeat("x", 40), "[REDACTED:anthropic_key]"},
		{"slack", "xoxb-1234567890-abcdefghij", "[REDACTED:slack_token]"},
		{"aws", "id AKIA" + "IOSFODNN7EXAMPLE end", "id [REDACTED:aws_access_key_id] end"},
		{"aws asia", "ASIA" + "IOSFODNN7EXAMPLE", "[REDACTED:aws_access_key_id]"},
		{"google", "key AIza" + strings.Repeat("A", 35), "key [REDACTED:google_api_key]"},
		{"jwt", "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N", "[REDACTED:jwt]"},
		{"tsumugi", "tsu_" + strings.Repeat("A", 43), "[REDACTED:tsumugi_token]"},
		{"url creds", "git clone https://user:p%40ss@github.com/a/b.git", "git clone https://[REDACTED:url_credentials]@github.com/a/b.git"},
		{"assign env", "export GITHUB_TOKEN=abc123xyz", "export GITHUB_TOKEN=[REDACTED:secret]"},
		{"assign colon", "password: hunter2", "password: [REDACTED:secret]"},
		{"assign quoted", `{"api_key": "abc 123"}`, `{"api_key": "[REDACTED:secret]"}`},
		{"assign single", "client_secret='zzz'", "client_secret='[REDACTED:secret]'"},
		{"assign access_key", "access_key = foo", "access_key = [REDACTED:secret]"},
		{"assign passwd", "PASSWD=x1", "PASSWD=[REDACTED:secret]"},
		{"assign apikey", "apikey: k", "apikey: [REDACTED:secret]"},
		{"bearer", "curl -H 'Authorization: Bearer abc.def-123'", "curl -H 'Authorization: Bearer [REDACTED:bearer]'"},
		{"bare bearer", "got Bearer " + strings.Repeat("a", 30), "got Bearer [REDACTED:bearer]"},
		{"yaml next line kept", "password:\nnext: line", "password:\nnext: line"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Redact(c.in)
			if got != c.want {
				t.Errorf("Redact(%q)\n got  %q\n want %q", c.in, got, c.want)
			}
			if again := Redact(got); again != got {
				t.Errorf("not idempotent: %q -> %q", got, again)
			}
		})
	}
}

func TestRedactLeavesOrdinaryText(t *testing.T) {
	for _, s := range []string{
		"",
		"今日は認証まで終わった。続きは明日。",
		"https://github.com/archfill/tsumugi/blob/main/v2/README.md?x=1#top",
		"ssh://git@github.com/archfill/tsumugi.git",
		"password=op://Vault/Item/password",
		"token=op://Private/GitHub/token",
		"commit 71a7306 and de81fcb28b6a7c9d0e1f2a3b4c5d6e7f8a9b0c1d",
		"id 550e8400-e29b-41d4-a716-446655440000",
		"/Volumes/Storage/archfill/git/tsumugi/v2/internal/redact/redact.go",
		"ULID 01JABCDEFGHJKMNPQRSTVWXYZ0",
		"token を発行して、secretary に渡す。tokenizer と tokens = 3 は別。",
		"The bearer of bad news arrived",
		"risk-assessment-for-the-quarter and task-force-alpha-bravo-charlie-delta",
		"[REDACTED:secret]",
		"password: [REDACTED:secret]",
	} {
		if got := Redact(s); got != s {
			t.Errorf("changed %q -> %q", s, got)
		}
	}
}
