package web

import (
	"embed"
	"io/fs"
)

//go:embed all:build
var embedded embed.FS

// StaticFS returns the embedded SvelteKit static build directory.
func StaticFS() fs.FS {
	sub, err := fs.Sub(embedded, "build")
	if err != nil {
		panic(err)
	}
	return sub
}
