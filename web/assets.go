//go:build dashboard

package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed dist
var bundle embed.FS

func assets() http.Handler {
	files, err := fs.Sub(bundle, "dist")
	if err != nil {
		panic(err)
	}
	return http.FileServerFS(files)
}
