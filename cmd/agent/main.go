// Command pulse-agent samples local system metrics and sends them to a
// PULSE server. It needs no elevated privileges.
package main

import (
	"fmt"
	"os"

	"github.com/Christopher-Doyle/PULSE/internal/version"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		v := version.Get()
		fmt.Printf("pulse-agent %s (%s)\n", v.Version, v.Commit)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: pulse-agent <register|run|version>")
	os.Exit(2)
}
