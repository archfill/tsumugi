// Command tsumugi-server runs the tsumugi report channel and manages agent tokens.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"text/tabwriter"
	"time"

	"github.com/archfill/tsumugi/v2/internal/auth"
	"github.com/archfill/tsumugi/v2/internal/config"
	"github.com/archfill/tsumugi/v2/internal/hook"
	"github.com/archfill/tsumugi/v2/internal/hookhttp"
	"github.com/archfill/tsumugi/v2/internal/mcpserver"
	"github.com/archfill/tsumugi/v2/internal/report"
	"github.com/archfill/tsumugi/v2/internal/store"
	"github.com/archfill/tsumugi/v2/internal/ui"
)

const usage = `usage:
  tsumugi-server serve
  tsumugi-server agent add --harness <name> --device <name>
  tsumugi-server agent list
  tsumugi-server agent revoke <agent-id>
  tsumugi-server healthcheck
environment: TSUMUGI_LISTEN (default :8080), TSUMUGI_DB (default ./tsumugi.db),
  TSUMUGI_REPORT_EVERY_TURNS (default 5),
  TSUMUGI_UI_LISTEN (default :8081, empty = no pages; keep it behind forward auth)`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg := config.Load()
	switch args[0] {
	case "serve":
		return serve(ctx, cfg)
	case "healthcheck":
		return healthcheck(ctx, cfg.Listen, 2*time.Second)
	case "agent":
		if len(args) < 2 {
			return errors.New(usage)
		}
		return agentCmd(ctx, cfg, args[1], args[2:])
	}
	return errors.New(usage)
}

// healthcheck asks the local API listener for /healthz. It exists because the
// runtime image has no curl.
func healthcheck(ctx context.Context, listen string, timeout time.Duration) error {
	_, port, err := net.SplitHostPort(listen)
	if err != nil || port == "" {
		return fmt.Errorf("cannot find the port in TSUMUGI_LISTEN %q", listen)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort("127.0.0.1", port)+"/healthz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("healthz returned %d", resp.StatusCode)
	}
	return nil
}

// checkDBDir stops early, with a clear message, when the directory of the
// database file is missing or cannot be written.
func checkDBDir(dbPath string) error {
	dir := filepath.Dir(dbPath)
	info, err := os.Stat(dir)
	if err != nil {
		return fmt.Errorf("database directory %q is not usable (TSUMUGI_DB=%q): %w", dir, dbPath, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("database directory %q is not a directory (TSUMUGI_DB=%q)", dir, dbPath)
	}
	f, err := os.CreateTemp(dir, ".tsumugi-write-check-*")
	if err != nil {
		return fmt.Errorf("database directory %q is not writable by this user (TSUMUGI_DB=%q): %w", dir, dbPath, err)
	}
	name := f.Name()
	f.Close()
	return os.Remove(name)
}

func serve(ctx context.Context, cfg config.Config) error {
	if err := checkDBDir(cfg.DB); err != nil {
		return err
	}
	st, err := store.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer st.Close()

	servers := []*http.Server{{
		Addr: cfg.Listen, Handler: apiHandler(st, cfg), ReadHeaderTimeout: 10 * time.Second,
	}}
	if cfg.UIListen != "" {
		servers = append(servers, &http.Server{
			Addr: cfg.UIListen, Handler: uiHandler(st), ReadHeaderTimeout: 10 * time.Second,
		})
	}
	errCh := make(chan error, len(servers))
	for _, srv := range servers {
		go func() { errCh <- srv.ListenAndServe() }()
	}
	log.Printf("listening on %s (db %s)", cfg.Listen, cfg.DB)
	if cfg.UIListen != "" {
		log.Printf("pages on %s (no login: keep it behind forward auth)", cfg.UIListen)
	}
	var runErr error
	select {
	case runErr = <-errCh:
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, srv := range servers {
		if err := srv.Shutdown(shutdownCtx); runErr == nil {
			runErr = err
		}
	}
	return runErr
}

// apiHandler serves /mcp and /hook (Bearer token) and the health check.
func apiHandler(st *store.Store, cfg config.Config) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "ok")
	})
	mcpHandler := mcpserver.Handler(mcpserver.New(report.New(st)))
	mux.Handle("/mcp", auth.Middleware(st)(mcpHandler))
	mux.Handle("/hook/", auth.Middleware(st)(hookhttp.Handler(hook.New(st, cfg.ReportEveryTurns))))
	return mux
}

// uiHandler serves the read-only pages. It has no login, so it must be
// exposed only behind forward auth and never on the API listener.
func uiHandler(st *store.Store) http.Handler {
	return ui.Handler(st, report.New(st))
}

func agentCmd(ctx context.Context, cfg config.Config, sub string, args []string) error {
	st, err := store.Open(ctx, cfg.DB)
	if err != nil {
		return err
	}
	defer st.Close()
	switch sub {
	case "add":
		fs := flag.NewFlagSet("agent add", flag.ContinueOnError)
		harness := fs.String("harness", "", "harness name (claude-code, codex, ...)")
		device := fs.String("device", "", "device name (mac, archfill-nixos, ...)")
		if err := fs.Parse(args); err != nil {
			return err
		}
		if *harness == "" || *device == "" {
			return errors.New("--harness and --device are required")
		}
		token, hash, err := auth.NewToken()
		if err != nil {
			return err
		}
		a, err := st.InsertAgent(ctx, *harness, *device, hash)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "agent %s (%s on %s) created. The token is shown only once:\n", a.ID, a.Harness, a.Device)
		fmt.Println(token)
		return nil
	case "list":
		as, err := st.ListAgents(ctx)
		if err != nil {
			return err
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
		fmt.Fprintln(w, "ID\tHARNESS\tDEVICE\tCREATED\tREVOKED")
		for _, a := range as {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", a.ID, a.Harness, a.Device, a.CreatedAt, a.RevokedAt)
		}
		return w.Flush()
	case "revoke":
		if len(args) != 1 {
			return errors.New("usage: tsumugi-server agent revoke <agent-id>")
		}
		if err := st.RevokeAgent(ctx, args[0]); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return fmt.Errorf("no active agent %q", args[0])
			}
			return err
		}
		fmt.Printf("agent %s revoked\n", args[0])
		return nil
	}
	return errors.New(usage)
}
