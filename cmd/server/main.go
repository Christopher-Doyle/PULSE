// Command pulse-server runs the PULSE ingestion server and dashboard.
//
//	pulse-server migrate   apply pending database migrations (backs up first)
//	pulse-server reset-owner --yes   delete the owner account (lost password)
//	pulse-server serve     run the server against the owner database
//	pulse-server demo      run with the synthetic demo source and a separate demo database
//	pulse-server version   print build information
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/app"
	"github.com/Christopher-Doyle/PULSE/internal/auth"
	"github.com/Christopher-Doyle/PULSE/internal/config"
	"github.com/Christopher-Doyle/PULSE/internal/demo"
	"github.com/Christopher-Doyle/PULSE/internal/store"
	"github.com/Christopher-Doyle/PULSE/internal/version"
	"github.com/Christopher-Doyle/PULSE/internal/webui"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var err error
	switch os.Args[1] {
	case "version":
		v := version.Get()
		fmt.Printf("pulse-server %s (%s)\n", v.Version, v.Commit)
	case "migrate":
		err = runMigrate(ctx)
	case "reset-owner":
		err = runResetOwner(ctx, os.Args[2:])
	case "serve":
		err = runServe(ctx)
	case "demo":
		err = runDemo(ctx)
	default:
		usage()
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "pulse-server:", err)
		os.Exit(1)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: pulse-server <serve|demo|migrate|reset-owner|version>")
	os.Exit(2)
}

func runMigrate(ctx context.Context) error {
	cfg, err := config.Load(".env", false)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DatabasePath, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	res, err := st.Migrate(ctx)
	if err != nil {
		return err
	}
	if res.BackupPath != "" {
		fmt.Printf("backup written to %s\n", res.BackupPath)
	}
	if len(res.Applied) == 0 {
		fmt.Printf("%s is up to date\n", cfg.DatabasePath)
		return nil
	}
	for _, name := range res.Applied {
		fmt.Printf("applied %s\n", name)
	}
	return nil
}

// runResetOwner deletes the owner account so the dashboard offers first-run
// setup again: the way back in after a lost password. It needs access to
// the data directory, which already allows reading everything stored.
func runResetOwner(ctx context.Context, args []string) error {
	if len(args) != 1 || args[0] != "--yes" {
		return errors.New("reset-owner deletes the owner account and signs the owner out; devices, data and settings are kept, " +
			"and a new owner is created on the dashboard with a new setup code. Run it again with --yes to confirm")
	}
	cfg, err := config.Load(".env", false)
	if err != nil {
		return err
	}
	st, err := store.Open(cfg.DatabasePath, store.Options{})
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.CheckSchema(ctx); err != nil {
		return fmt.Errorf("%s: %w (run pulse-server migrate first)", cfg.DatabasePath, err)
	}
	had, err := st.ResetOwner(ctx)
	if err != nil {
		return err
	}
	if !had {
		fmt.Println("there is no owner account; the dashboard already offers setup (the setup code is in " +
			filepath.Join(cfg.DataDir, auth.SetupCodeFile) + " once the server has started)")
		return nil
	}
	if err := st.Audit(ctx, store.AuditEvent{Actor: "cli", Action: "owner.reset"}); err != nil {
		return err
	}
	code := auth.SetupCode{Path: filepath.Join(cfg.DataDir, auth.SetupCodeFile)}
	if err := code.Renew(); err != nil {
		return err
	}
	fmt.Printf("owner account deleted. Open the dashboard and create a new owner with the setup code in %s\n", code.Path)
	return nil
}

func newLogger(cfg config.Config) *slog.Logger {
	return slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: cfg.LogLevel}))
}

func runServe(ctx context.Context) error {
	cfg, err := config.Load(".env", false)
	if err != nil {
		return err
	}
	return app.Run(ctx, app.Options{Config: cfg, Log: newLogger(cfg), Static: webui.Dist()})
}

// runDemo serves a SYNTHETIC fleet from its own database file. The fleet is
// reseeded on every start so the history always ends at the current time.
func runDemo(ctx context.Context) error {
	cfg, err := config.Load(".env", true)
	if err != nil {
		return err
	}
	log := newLogger(cfg)
	return app.Run(ctx, app.Options{
		Config: cfg, Log: log, Static: webui.Dist(),
		Prepare: func(ctx context.Context, c *app.Components) error {
			start := c.Now()
			log.Info("seeding SYNTHETIC demo fleet", "database", cfg.DatabasePath)
			stats, err := demo.SeedFleet(ctx, c.Store, start, demo.DefaultHistory)
			if err != nil {
				return err
			}
			log.Info("SYNTHETIC demo fleet ready", "devices", stats.Devices, "raw_samples", stats.RawSamples,
				"minute_buckets", stats.MinuteBuckets, "hour_buckets", stats.HourBuckets, "checks", stats.Checks,
				"took", time.Since(start).Round(time.Millisecond))
			fired, err := demo.SeedAlerts(ctx, c.Store, c.Alerts, start, demo.DefaultHistory)
			if err != nil {
				return err
			}
			log.Info("SYNTHETIC alert history replayed", "rules", len(demo.Rules), "alerts", fired)
			src := &demo.Source{Ingest: c.Ingest, Store: c.Store, Now: c.Now, Log: log}
			if err := src.Start(ctx, start); err != nil {
				return err
			}
			c.Background = append(c.Background, src.Run)
			return nil
		},
	})
}
