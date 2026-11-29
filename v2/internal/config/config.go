// Package config reads server settings from environment variables.
package config

import (
	"os"
	"strconv"
)

// Config holds the server settings.
type Config struct {
	Listen string // TSUMUGI_LISTEN
	DB     string // TSUMUGI_DB

	// UIListen is the address of the read-only pages (TSUMUGI_UI_LISTEN).
	// Empty (set but blank) turns the pages off.
	UIListen string

	// ReportEveryTurns is K: block Stop once this many turns passed since the
	// session's last report (TSUMUGI_REPORT_EVERY_TURNS).
	ReportEveryTurns int
}

// Load reads the settings from the environment, applying defaults.
func Load() Config {
	return Config{
		Listen: getenv("TSUMUGI_LISTEN", ":8080"),
		DB:     getenv("TSUMUGI_DB", "./tsumugi.db"),

		UIListen: lookup("TSUMUGI_UI_LISTEN", ":8081"),

		ReportEveryTurns: getint("TSUMUGI_REPORT_EVERY_TURNS", 5),
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// lookup is like getenv but keeps a variable that is set to the empty string.
func lookup(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}

func getint(key string, def int) int {
	if n, err := strconv.Atoi(os.Getenv(key)); err == nil && n > 0 {
		return n
	}
	return def
}
