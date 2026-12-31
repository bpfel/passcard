// Command passcard serves a digital business card from a content directory.
//
// Configuration (environment):
//
//	PASSCARD_BASE_URL   public origin, e.g. https://card.example.org (required in production)
//	PASSCARD_CONTENT    content directory (default /content)
//	PASSCARD_DATA       data directory for the database (default /data)
//	PASSCARD_LISTEN     listen address (default :8080)
//	PASSCARD_PROXY_SECRET  shared with the reverse proxy (X-Passcard-Proxy), see READMORE.md
//
// See READMORE.md for mail, push and GeoIP settings.
//
// "passcard healthcheck" asks the running server for /healthz and exits 0 or 1,
// so the container image needs no shell tools. "passcard check" validates the
// content directory and exits, for CI in the content repository.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/bpfel/passcard/internal/config"
	"github.com/bpfel/passcard/internal/content"
	"github.com/bpfel/passcard/internal/store"
	"github.com/bpfel/passcard/internal/web"
)

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(healthcheck(env("PASSCARD_LISTEN", ":8080")))
	}
	if len(os.Args) > 1 && os.Args[1] == "check" {
		if err := check(); err != nil {
			log.Error("content is not valid", "err", err)
			os.Exit(1)
		}
		log.Info("content is valid")
		return
	}
	if err := run(log); err != nil {
		log.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	if limit := memoryLimit(); limit > 0 {
		log.Info("memory limit", "bytes", limit)
	}
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	dir, addr := cfg.ContentDir, cfg.Listen

	profile, err := content.Load(dir)
	if err != nil {
		return err
	}
	db, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := writeSetupCode(context.Background(), db, cfg.DataDir, log); err != nil {
		return err
	}
	site, err := web.New(web.Deps{Profile: profile, Config: cfg, Store: db, Log: log})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           site.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go site.Background(ctx)
	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "addr", addr, "content", dir, "base_url", cfg.Origin(), "languages", profile.Languages)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	log.Info("stopped")
	return nil
}

// writeSetupCode puts the one-time setup code where only the server's
// operator can read it, until the first passkey is registered.
func writeSetupCode(ctx context.Context, db *store.Store, dataDir string, log *slog.Logger) error {
	path := filepath.Join(dataDir, "setup-code.txt")
	code, err := db.SetupCode(ctx)
	if err != nil {
		return err
	}
	if code == "" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	log.Info("no Owner passkey yet: open /owner/ and enter the setup code", "file", path)
	return os.WriteFile(path, []byte(code+"\n"), 0o600)
}

// check loads everything the server would load from the content directory.
func check() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}
	_, err = content.Load(cfg.ContentDir)
	return err
}

func healthcheck(addr string) int {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return 1
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	c := http.Client{Timeout: 3 * time.Second}
	resp, err := c.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return 1
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// memoryLimit keeps the garbage collector inside the container's memory limit,
// so a burst makes it collect harder instead of getting the process killed.
// GOMEMLIMIT, if set, wins; otherwise 80% of the cgroup's memory.max is used.
// It returns the limit it set, or 0.
func memoryLimit() int64 {
	if os.Getenv("GOMEMLIMIT") != "" {
		return 0
	}
	b, err := os.ReadFile("/sys/fs/cgroup/memory.max") // cgroup v2
	if err != nil {
		return 0
	}
	max, err := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64) // "max" means none
	if err != nil || max <= 0 {
		return 0
	}
	limit := max / 10 * 8
	debug.SetMemoryLimit(limit)
	return limit
}
