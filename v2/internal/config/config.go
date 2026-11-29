// Package config reads server settings from environment variables.
package config

import "os"

// Config holds the server settings.
type Config struct {
	Listen string // TSUMUGI_LISTEN
	DB     string // TSUMUGI_DB
}

// Load reads the settings from the environment, applying defaults.
func Load() Config {
	return Config{
		Listen: getenv("TSUMUGI_LISTEN", ":8080"),
		DB:     getenv("TSUMUGI_DB", "./tsumugi.db"),
	}
}

func getenv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
