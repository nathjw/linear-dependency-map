// Package web embeds the browser shell. Lane 3 owns this package after F0.
package web

import (
	"embed"
	"io/fs"
)

//go:embed index.html app.js snapshot.js graph.js layout-worker.js style.css graph.css vendor
var assets embed.FS

func Assets() fs.FS { return assets }
