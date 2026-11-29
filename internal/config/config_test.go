package config

import (
	"os"
	"testing"
)

func TestUIListen(t *testing.T) {
	t.Setenv("TSUMUGI_UI_LISTEN", "") // registers restore, then we unset
	os.Unsetenv("TSUMUGI_UI_LISTEN")
	if got := Load().UIListen; got != ":8081" {
		t.Errorf("default = %q, want :8081", got)
	}
	t.Setenv("TSUMUGI_UI_LISTEN", "")
	if got := Load().UIListen; got != "" {
		t.Errorf("empty must turn the pages off, got %q", got)
	}
	t.Setenv("TSUMUGI_UI_LISTEN", "127.0.0.1:9000")
	if got := Load().UIListen; got != "127.0.0.1:9000" {
		t.Errorf("got %q", got)
	}
}
