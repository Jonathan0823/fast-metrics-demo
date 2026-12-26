package main

import (
	"io/fs"
	"net/http"

	"github.com/Jonathan0823/fast-metrics-demo/web"
	"github.com/gin-gonic/gin"
)

// csp lets the page load things from this server only.
const csp = "default-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'"

// addPage adds one route for each embedded file, with index.html at /.
func addPage(router *gin.Engine) {
	files := http.FileServerFS(web.Files)
	serve := func(c *gin.Context) {
		c.Header("Content-Security-Policy", csp)
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("Cache-Control", "no-cache") // a rebuilt binary shows up on reload
		files.ServeHTTP(c.Writer, c.Request)
	}
	// Walking an embedded file system cannot fail.
	_ = fs.WalkDir(web.Files, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		if path == "index.html" {
			path = "" // the file server answers / with index.html
		}
		router.GET("/"+path, serve)
		return nil
	})
}
