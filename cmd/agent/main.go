// Command pulse-agent samples local system metrics and sends them to a
// PULSE server. It needs no elevated privileges and opens no listening
// port: it only makes outbound requests to the server it registered with.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/Christopher-Doyle/PULSE/internal/agent"
	"github.com/Christopher-Doyle/PULSE/internal/api"
	"github.com/Christopher-Doyle/PULSE/internal/collector"
	"github.com/Christopher-Doyle/PULSE/internal/health"
	"github.com/Christopher-Doyle/PULSE/internal/version"
)

const usage = `pulse-agent samples CPU, memory and disk utilisation and sends them to a
PULSE server. It needs no administrator rights.

Usage:
  pulse-agent register --server <url> --token <registration token> [--label <name>] [--replace]
  pulse-agent run [--volume <path>] [--allowlist <file>] [--log-level debug|info|warn]
  pulse-agent status
  pulse-agent version

Every command accepts --config <file> (default: %s,
or the %s environment variable).

The registration token can also be given in PULSE_REGISTRATION_TOKEN.

Service checks: the agent probes a URL configured on the dashboard only if
the same URL is also listed, one per line, in allowlist.txt next to the
credentials file (or --allowlist, or %s). To let a check reach a
loopback or private address, write the line as "local <url>" and turn on
Local network for the check on the dashboard.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		printUsage(stderr)
		return 2
	}
	var err error
	switch args[0] {
	case "register":
		err = register(args[1:], stdout)
	case "run":
		err = runAgent(args[1:], stderr)
	case "status":
		err = status(args[1:], stdout)
	case "version", "--version":
		v := version.Get()
		fmt.Fprintf(stdout, "pulse-agent %s (%s)\n", v.Version, v.Commit)
	case "help", "-h", "--help":
		printUsage(stdout)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n", args[0])
		printUsage(stderr)
		return 2
	}
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	return 0
}

func printUsage(w io.Writer) {
	path, err := agent.DefaultPath()
	if err != nil {
		path = "<user config dir>/pulse/agent.json"
	}
	fmt.Fprintf(w, usage, path, agent.ConfigEnv, agent.AllowlistEnv)
}

func flags(name string) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	cfg := fs.String("config", "", "credentials file")
	return fs, cfg
}

func configPath(flagValue string) (string, error) {
	if flagValue != "" {
		return flagValue, nil
	}
	return agent.DefaultPath()
}

func register(args []string, stdout io.Writer) error {
	fs, cfg := flags("register")
	server := fs.String("server", "", "server origin, for example http://127.0.0.1:4320")
	token := fs.String("token", "", "single-use registration token from Settings")
	label := fs.String("label", "", "device name shown on the dashboard (default: host name)")
	replace := fs.Bool("replace", false, "re-register this device with a new token, keeping its history")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *token == "" {
		*token = os.Getenv("PULSE_REGISTRATION_TOKEN")
	}
	if *server == "" || *token == "" {
		return errors.New("register needs --server and --token (or PULSE_REGISTRATION_TOKEN)")
	}
	path, err := configPath(*cfg)
	if err != nil {
		return err
	}
	req := api.RegisterRequest{RegistrationToken: *token, Label: strings.TrimSpace(*label),
		Platform: runtime.GOOS + "/" + runtime.GOARCH, AgentVersion: version.Get().Version}
	if *replace {
		prev, err := agent.LoadCredentials(path)
		if err != nil {
			return fmt.Errorf("--replace needs the existing credentials: %w", err)
		}
		req.ReplaceDeviceID = prev.DeviceID
		if req.Label == "" {
			req.Label = prev.Label
		}
	}
	if req.Label == "" {
		req.Label = defaultLabel()
	}
	client, err := agent.NewClient(*server, "", version.Get().Version)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	resp, err := client.Register(ctx, req)
	if err != nil {
		return fmt.Errorf("registration failed: %w", err)
	}
	creds := agent.Credentials{Server: client.Origin(), DeviceID: resp.DeviceID, AgentToken: resp.AgentToken,
		Label: req.Label, RegisteredAt: time.Now().UTC()}
	if err := agent.SaveCredentials(path, creds); err != nil {
		return fmt.Errorf("registered, but the credentials could not be saved to %s: %w", path, err)
	}
	fmt.Fprintf(stdout, "Registered %q as device %s.\nCredentials saved to %s (readable by this account only).\nStart sampling with: pulse-agent run\n",
		req.Label, resp.DeviceID, path)
	return nil
}

// defaultLabel is the host name, trimmed to the server's 64-character
// limit.
func defaultLabel() string {
	h, err := os.Hostname()
	if err != nil || strings.TrimSpace(h) == "" {
		return "pulse-agent"
	}
	for utf8.RuneCountInString(h) > 64 {
		_, size := utf8.DecodeLastRuneInString(h)
		h = h[:len(h)-size]
	}
	return h
}

func runAgent(args []string, stderr io.Writer) error {
	fs, cfg := flags("run")
	volume := fs.String("volume", collector.DefaultVolume(), "volume whose used space is reported")
	allowlistFlag := fs.String("allowlist", "", "file of URLs this agent may probe (default: allowlist.txt next to the credentials)")
	level := fs.String("log-level", "info", "debug, info, warn or error")
	if err := fs.Parse(args); err != nil {
		return err
	}
	var lv slog.Level
	if err := lv.UnmarshalText([]byte(*level)); err != nil {
		return fmt.Errorf("--log-level: %w", err)
	}
	log := slog.New(slog.NewTextHandler(stderr, &slog.HandlerOptions{Level: lv}))
	path, err := configPath(*cfg)
	if err != nil {
		return err
	}
	creds, err := agent.LoadCredentials(path)
	if err != nil {
		return err
	}
	client, err := agent.NewClient(creds.Server, creds.AgentToken, version.Get().Version)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// Check the volume once up front, so a typo fails loudly instead of
	// silently producing no disk readings.
	if _, _, err := (collector.System{}).Disk(ctx, *volume); err != nil {
		return fmt.Errorf("--volume %s cannot be read: %w", *volume, err)
	}
	allowPath := *allowlistFlag
	if allowPath == "" {
		allowPath = agent.AllowlistPath(path)
	}
	allow := agent.NewAllowlist(allowPath)
	problems, err := allow.Refresh()
	if err != nil {
		return fmt.Errorf("reading the allowlist %s: %w", allowPath, err)
	}
	for _, p := range problems {
		log.Warn("ignored an allowlist entry", "path", allowPath, "entry", p)
	}
	log.Info("pulse-agent starting", "version", version.Get().Version, "credentials", creds, "volume", *volume,
		"allowlist", allowPath, "allowlisted_urls", allow.Len())
	r := agent.NewRunner(client, collector.New(collector.System{}, *volume), agent.Options{
		DeviceID: creds.DeviceID, Version: version.Get().Version, Log: log,
		Prober: health.NewProber(allow.Allowed), Allowlist: allow,
	})
	return r.Run(ctx)
}

func status(args []string, stdout io.Writer) error {
	fs, cfg := flags("status")
	if err := fs.Parse(args); err != nil {
		return err
	}
	path, err := configPath(*cfg)
	if err != nil {
		return err
	}
	creds, err := agent.LoadCredentials(path)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Credentials  %s\nServer       %s\nDevice       %s (%s)\nRegistered   %s\n",
		path, creds.Server, creds.Label, creds.DeviceID, creds.RegisteredAt.Local().Format(time.RFC1123))
	client, err := agent.NewClient(creds.Server, creds.AgentToken, version.Get().Version)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := client.Config(ctx)
	if err != nil {
		return fmt.Errorf("the server did not accept this agent: %w", err)
	}
	fmt.Fprintf(stdout, "Connection   token accepted; sample interval %d s\n", c.SampleIntervalSec)
	allow := agent.NewAllowlist(agent.AllowlistPath(path))
	if _, err := allow.Refresh(); err != nil {
		return err
	}
	probed := 0
	for _, t := range c.Targets {
		if n, err := health.Normalize(t.URL); err == nil && allow.Allowed(n) {
			probed++
		}
	}
	fmt.Fprintf(stdout, "Checks       %d configured on the server, %d of them on the allowlist (%s)\n", len(c.Targets), probed, allow.Path())
	return nil
}
