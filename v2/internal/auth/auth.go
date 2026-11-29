// Package auth issues agent tokens and verifies Bearer tokens on requests.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strings"

	"github.com/archfill/tsumugi/v2/internal/store"
)

type ctxKey struct{}

// NewToken returns a fresh random token and its sha256 hex digest.
func NewToken() (token, hash string, err error) {
	var b [32]byte
	if _, err = rand.Read(b[:]); err != nil {
		return "", "", err
	}
	token = "tsu_" + base64.RawURLEncoding.EncodeToString(b[:])
	return token, Hash(token), nil
}

// Hash returns the sha256 hex digest stored in the database.
func Hash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// Middleware rejects requests without a valid Bearer token of an active agent
// and puts the agent in the request context.
func Middleware(s *store.Store) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := r.Header.Get("Authorization")
			scheme, token, ok := strings.Cut(h, " ")
			token = strings.TrimSpace(token)
			if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
				unauthorized(w)
				return
			}
			agent, err := s.ActiveAgentByTokenHash(r.Context(), Hash(token))
			if err != nil {
				unauthorized(w)
				return
			}
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, agent)))
		})
	}
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="tsumugi"`)
	http.Error(w, "unauthorized", http.StatusUnauthorized)
}

// AgentFrom returns the authenticated agent set by Middleware.
func AgentFrom(ctx context.Context) (store.Agent, bool) {
	a, ok := ctx.Value(ctxKey{}).(store.Agent)
	return a, ok
}
