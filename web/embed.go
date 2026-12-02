//go:build embed_ui

package web

import (
	"embed"
	"io/fs"
)

//go:embed dist
var dist embed.FS

var Assets, _ = fs.Sub(dist, "dist")
