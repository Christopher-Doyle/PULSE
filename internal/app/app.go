// Package app assembles the PULSE server from its components and runs it
// until the context ends. It is shared by `pulse-server serve` and
// `pulse-server demo`.
package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/Christopher-Doyle/PULSE/internal/alerts"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/auth"
	"github.com/Christopher-Doyle/PULSE/internal/config"
	"github.com/Christopher-Doyle/PULSE/internal/httpx"
	"github.com/Christopher-Doyle/PULSE/internal/ingest"
	"github.com/Christopher-Doyle/PULSE/internal/maintenance"
	"github.com/Christopher-Doyle/PULSE/internal/server"
	"github.com/Christopher-Doyle/PULSE/internal/settings"
	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/stream"
	"github.com/Christopher-Doyle/PULSE/internal/version"
)

// Components are the assembled services, handed to Options.Prepare so a
// caller (the demo) can attach extra behaviour before the server starts.
type Components struct {
	Config   config.Config
	Log      *slog.Logger
	Now      func() time.Time
	Store    *store.Store
	Settings *settings.Service
	Ingest   *ingest.Service
	Auth     *auth.Manager
	Hub      *stream.Hub
	Tracker  *stream.Tracker

	// Set by Prepare when present.
	Alerts *alerts.Service
	Extra  func(mux *http.ServeMux, wrap func(httpx.Handler) http.Handler)
	// Background goroutines started after the listener is up; they must
	// return when ctx ends.
	Background []func(ctx context.Context)
}

// Options configure Run.
type Options struct {
	Config config.Config
	Log    *slog.Logger
	Static fs.FS
	// Now overrides the clock (tests).
	Now func() time.Time
	// Prepare runs after the services exist and before the listener opens.
	Prepare func(ctx context.Context, c *Components) error
	// Listener, when set, is used instead of listening on Config.Addr() (tests).
	Listener net.Listener
	// Ready is called with the base URL once the server accepts connections.
	Ready func(baseURL string)
}

// devOrigins are the Vite dev server origins accepted in development.
var devOrigins = []string{"http://localhost:4321", "http://127.0.0.1:4321"}

// Open builds the components without starting anything.
func Open(ctx context.Context, opts Options) (*Components, error) {
	cfg := opts.Config
	log := opts.Log
	if log == nil {
		log = slog.Default()
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	if err := os.MkdirAll(cfg.DataDir, 0o700); err != nil {
		return nil, fmt.Errorf("creating data directory: %w", err)
	}
	st, err := store.Open(cfg.DatabasePath, store.Options{Now: now, Disposable: cfg.DemoMode})
	if err != nil {
		return nil, err
	}
	fail := func(err error) (*Components, error) {
		st.Close()
		return nil, err
	}
	res, err := st.Migrate(ctx)
	if err != nil {
		return fail(fmt.Errorf("migrating %s: %w", cfg.DatabasePath, err))
	}
	if res.BackupPath != "" {
		log.Info("database backed up before migration", "backup", res.BackupPath)
	}
	for _, name := range res.Applied {
		log.Info("migration applied", "name", name)
	}

	set := settings.New(st, settings.Values{
		RetentionRawHours:        cfg.RetentionRawHours,
		RetentionMinuteDays:      cfg.RetentionMinuteDays,
		RetentionHourDays:        cfg.RetentionHourDays,
		DiskQuotaMB:              cfg.DiskQuotaMB,
		DefaultSampleIntervalSec: 5,
	})
	if err := set.Load(ctx); err != nil {
		return fail(err)
	}
	ing := ingest.NewService(st, set, now)
	if err := ing.LoadDefinitions(ctx); err != nil {
		return fail(err)
	}
	hub := stream.New(stream.Options{Now: now, Log: log})
	tracker := stream.NewTracker(hub, st, now, log, 0)
	ing.AddObserver(tracker)
	al, err := alerts.New(ctx, st, hub, log, now)
	if err != nil {
		return fail(err)
	}
	ing.AddObserver(al)
	return &Components{
		Config: cfg, Log: log, Now: now, Store: st, Settings: set, Ingest: ing,
		Auth: auth.NewManager(st, cfg.TLSEnabled(), now).
			WithSetupCode(auth.SetupCode{Path: filepath.Join(cfg.DataDir, auth.SetupCodeFile)}),
		Hub: hub, Tracker: tracker, Alerts: al,
	}, nil
}

// Run serves until ctx ends, then shuts down gracefully.
func Run(ctx context.Context, opts Options) error {
	c, err := Open(ctx, opts)
	if err != nil {
		return err
	}
	defer c.Store.Close()
	cfg := c.Config

	if opts.Prepare != nil {
		if err := opts.Prepare(ctx, c); err != nil {
			return err
		}
	}

	hosts := server.AllowedHosts(cfg.Host, cfg.Port, cfg.AllowedHosts)
	var extraOrigins []string
	if cfg.Env == config.EnvDevelopment {
		extraOrigins = devOrigins
	}
	srv := server.New(server.Deps{
		Store: c.Store, Settings: c.Settings, Ingest: c.Ingest, Auth: c.Auth,
		Live: c.Hub, Alerts: c.Alerts, Extra: c.Extra, Static: opts.Static,
		Logger: c.Log, Now: c.Now, Hosts: hosts,
		Origins: server.AllowedOrigins(hosts, cfg.TLSEnabled(), extraOrigins),
		TLS:     cfg.TLSEnabled(), Demo: cfg.DemoMode,
	})

	hs := &http.Server{
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		// Bounds a client that reads a response too slowly. The event
		// stream moves its own deadline forward on every write.
		WriteTimeout:   60 * time.Second,
		IdleTimeout:    120 * time.Second,
		MaxHeaderBytes: 16 << 10,
		HTTP2: &http.HTTP2Config{MaxConcurrentStreams: 100, MaxReadFrameSize: 1 << 16,
			WriteByteTimeout: 30 * time.Second, SendPingTimeout: 60 * time.Second, PingTimeout: 15 * time.Second},
		ErrorLog:    slog.NewLogLogger(c.Log.Handler(), slog.LevelWarn),
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	ln := opts.Listener
	if ln == nil {
		if ln, err = net.Listen("tcp", cfg.Addr()); err != nil {
			return fmt.Errorf("listening on %s: %w", cfg.Addr(), err)
		}
	}
	scheme := "http"
	if cfg.TLSEnabled() {
		scheme = "https"
	}
	base := scheme + "://" + ln.Addr().String()

	worker := &maintenance.Worker{
		Store: c.Store, Settings: c.Settings, Quota: c.Ingest, Log: c.Log, Now: c.Now,
		OnRollup: srv.RecordRollup,
	}
	bgCtx, stopBG := context.WithCancel(ctx)
	defer stopBG()
	var bg sync.WaitGroup
	for _, task := range append([]func(context.Context){worker.Run, c.Tracker.Run}, c.Background...) {
		bg.Go(func() { task(bgCtx) })
	}

	if !cfg.DemoMode {
		if need, err := c.Auth.NeedsSetup(ctx); err != nil {
			return err
		} else if need {
			if _, err := c.Auth.SetupCode().Ensure(); err != nil {
				return err
			}
			c.Log.Warn("no owner account yet: open the dashboard and enter the setup code from this file",
				"file", c.Auth.SetupCode().Path)
		}
	}

	v := version.Get()
	c.Log.Info("pulse-server listening", "url", base, "version", v.Version, "commit", v.Commit,
		"env", cfg.Env, "demo", cfg.DemoMode, "database", cfg.DatabasePath)
	if opts.Ready != nil {
		opts.Ready(base)
	}

	serveErr := make(chan error, 1)
	go func() {
		if cfg.TLSEnabled() {
			serveErr <- hs.ServeTLS(ln, cfg.TLSCert, cfg.TLSKey)
		} else {
			serveErr <- hs.Serve(ln)
		}
	}()

	select {
	case err = <-serveErr:
	case <-ctx.Done():
		c.Log.Info("shutting down")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = hs.Shutdown(shutCtx)
		cancel()
		<-serveErr
	}
	stopBG()
	bg.Wait()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}
