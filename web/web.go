// Package web holds the files of the page, built into the API binary.
package web

import "embed"

// Files has everything the browser needs. The JavaScript tests in test/ are
// left out.
//
//go:embed index.html style.css favicon.svg *.js lib vendor
var Files embed.FS
