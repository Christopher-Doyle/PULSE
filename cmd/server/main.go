// Command pulse-server runs the PULSE ingestion server and dashboard.
//
//	pulse-server migrate   apply pending database migrations (backs up first)
//	pulse-server serve     run the server against the owner database
//	pulse-server demo      run with the synthetic demo source and a separate demo database
//	pulse-server version   print build information
package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Christopher-Doyle/PULSE/internal/app"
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
	fmt.Fprintln(os.Stderr, "usage: pulse-server <serve|demo|migrate|version>")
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
