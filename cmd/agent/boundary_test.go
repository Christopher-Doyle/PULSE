package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// PU-N01: the agent reads numeric counters only. These checks fail the
// build if it ever links code that inspects processes, connections or
// sessions, runs commands, or serves requests.

// forbiddenPackages must never be compiled into pulse-agent.
var forbiddenPackages = []string{
	"github.com/shirou/gopsutil/v4/process",     // process lists and command lines
	"github.com/shirou/gopsutil/v4/net",         // connections and per-process sockets
	"github.com/shirou/gopsutil/v4/host",        // users, sessions, boot details
	"github.com/shirou/gopsutil/v4/docker",      // container inspection
	"github.com/shirou/gopsutil/v4/winservices", // service control
	"github.com/shirou/gopsutil/v4/sensors",
	"net/rpc",
	"plugin",
}

// execImporters may import os/exec. gopsutil's shared helper package does,
// for platforms and functions the agent never calls (cpu.Times,
// mem.VirtualMemory and disk.Usage read counters through system calls or
// /proc); the agent's own code never does.
var execImporters = map[string]bool{"github.com/shirou/gopsutil/v4/internal/common": true}

func TestAgentLinksNoInspectionShellOrServerCode(t *testing.T) {
	if testing.Short() {
		t.Skip("runs go list")
	}
	for _, goos := range []string{"windows", "linux", "darwin"} {
		cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}} {{join .Imports \" \"}}", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos, "GOARCH=amd64", "CGO_ENABLED=0")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("go list for %s: %v", goos, err)
		}
		for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
			fields := strings.Fields(line)
			pkg, imports := fields[0], fields[1:]
			for _, f := range forbiddenPackages {
				if pkg == f {
					t.Errorf("%s: pulse-agent links %s", goos, f)
				}
			}
			for _, imp := range imports {
				if imp == "os/exec" && !execImporters[pkg] {
					t.Errorf("%s: %s imports os/exec", goos, pkg)
				}
			}
		}
	}
}

func TestAgentSourceNeverExecutesOrListens(t *testing.T) {
	banned := []string{`"os/exec"`, "net.Listen", "ListenAndServe", "http.Serve(", "syscall.Exec", "StartProcess", "ListenPacket"}
	for _, dir := range []string{".", "../../internal/agent", "../../internal/collector", "../../internal/buffer", "../../internal/health"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil || len(files) == 0 {
			t.Fatalf("no sources in %s: %v", dir, err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			src, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range banned {
				if strings.Contains(string(src), b) {
					t.Errorf("%s contains %s", f, b)
				}
			}
		}
	}
}
