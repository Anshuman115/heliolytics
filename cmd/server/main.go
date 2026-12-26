package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Anshuman115/heliolytics/internal/api"
	"github.com/Anshuman115/heliolytics/internal/config"
	"github.com/Anshuman115/heliolytics/internal/ingest"
	"github.com/Anshuman115/heliolytics/internal/rollup"
	"github.com/Anshuman115/heliolytics/internal/store"
)

// Set with -ldflags '-X main.version=... -X main.commit=... -X main.builtAt=...'.
var version, commit, builtAt string

const (
	healthcheckTimeout = 2 * time.Second
	shutdownTimeout    = 30 * time.Second
	fillRetryAfter     = time.Minute

	readHeaderTimeout = 5 * time.Second
	readTimeout       = config.MaxRequestTimeout + 5*time.Second
	writeTimeout      = config.MaxRequestTimeout + 5*time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 16 << 10
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	logger := log.New(stderr, "", log.LstdFlags)
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		return admin(args, stdin, stdout, stderr)
	}

	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(stderr)
	healthcheck := flags.Bool("healthcheck", false, "probe the local health endpoint and exit")
	if err := flags.Parse(args); err != nil {
		return 2
	}
	if flags.NArg() > 0 {
		logger.Printf("unexpected positional arguments: %d", flags.NArg())
		return 2
	}
	if *healthcheck {
		return healthcheckExit(logger)
	}

	cfg, err := config.Load()
	if err != nil {
		logger.Printf("config: %v", err)
		return 1
	}
	applyBuildInfo(&cfg)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	return serve(ctx, cfg, logger)
}

func applyBuildInfo(cfg *config.Config) {
	cfg.Version = version
	cfg.Commit = commit
	cfg.BuiltAt = builtAt
}

func serve(ctx context.Context, cfg config.Config, logger *log.Logger) int {
	st, err := store.New(ctx, cfg.DBURL)
	if err != nil {
		logger.Printf("store: %v", err)
		return 1
	}
	defer st.Close()

	// Work outside a request ends before the store closes.
	workCtx, stopWork := context.WithCancel(ctx)
	var work sync.WaitGroup
	defer work.Wait()
	defer stopWork()

	mux := newHandler(st, cfg)
	srv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           mux,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	listener, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		logger.Printf("listen: %v", err)
		return 1
	}
	logger.Printf("api listening on %s", listener.Addr())

	work.Go(func() { fillHabits(workCtx, st, logger) })
	work.Go(func() { mux.Run(workCtx) })

	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()

	exit := 0
	select {
	case err := <-served:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Printf("serve: %v", err)
			exit = 1
		}
		_ = srv.Close()
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Printf("shutdown: %v", err)
			exit = 1
		}
		cancel()
	}
	return exit
}

func fillHabits(ctx context.Context, st *store.Store, logger *log.Logger) {
	for {
		filled, err := rollup.FillHabits(ctx, st)
		if filled > 0 {
			logger.Printf("habit inputs: filled %d days", filled)
		}
		if err == nil || ctx.Err() != nil {
			return
		}
		logger.Printf("habit inputs: %v", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(fillRetryAfter):
		}
	}
}

func newHandler(st *store.Store, cfg config.Config) *api.Mux {
	return api.NewMux(st, cfg,
		func(ctx context.Context, meta store.SessionMeta, catalog []byte,
			blobs map[string][]byte) (ingest.Result, error) {
			return ingest.Run(ctx, st, meta, catalog, blobs)
		},
		func(ctx context.Context, patch store.ProfilePatch) error {
			return ingest.UpdateProfile(ctx, st, patch)
		},
	)
}

func healthcheckExit(logger *log.Logger) int {
	ctx, cancel := context.WithTimeout(context.Background(), healthcheckTimeout)
	defer cancel()
	target, err := config.HealthURL()
	if err == nil {
		err = checkHealth(ctx, target)
	}
	if err != nil {
		logger.Printf("healthcheck: %v", err)
		return 1
	}
	return 0
}

func checkHealth(ctx context.Context, target string) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: healthcheckTimeout}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 64))
	if err != nil {
		return err
	}
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("status %d", response.StatusCode)
	}
	if text := string(body); text != "ok" && text != "ok\n" {
		return errors.New("body is not ok")
	}
	return nil
}
