// Command tsumugi-hook is the hook command for Claude Code and Codex. It
// always exits 0 so that a tsumugi problem never stops the agent's work.
package main

import (
	"context"
	"os"
	"time"

	"github.com/archfill/tsumugi/v2/internal/hookcli"
)

func main() {
	home, _ := os.UserHomeDir()
	hookcli.Run(context.Background(), hookcli.Env{
		Args:    os.Args[1:],
		Stdin:   os.Stdin,
		Stdout:  os.Stdout,
		Getenv:  os.Getenv,
		HomeDir: home,
		Now:     time.Now,
	})
}
