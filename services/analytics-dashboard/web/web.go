// Package web holds the dashboard page. It is embedded in the binary, so the page
// loads no script or style from outside the cluster.
package web

import "embed"

//go:embed index.html app.js style.css
var Files embed.FS
