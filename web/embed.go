// Package web embeds the built dashboard so a single pulse-server binary can
// serve both the API and the UI. Run `npm run build` in this directory first;
// without a build only the placeholder is embedded.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Dist returns the built dashboard file tree rooted at dist/.
func Dist() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
