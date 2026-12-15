// Command pulse-server runs the PULSE ingestion server and dashboard.
package main

import (
	"fmt"
	"os"

	"github.com/Christopher-Doyle/PULSE/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		v := version.Get()
		fmt.Printf("pulse-server %s (%s)\n", v.Version, v.Commit)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: pulse-server <serve|demo|migrate|version>")
	os.Exit(2)
}
