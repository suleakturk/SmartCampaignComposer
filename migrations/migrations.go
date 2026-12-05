// Package migrations embeds the SQL migrations of both databases so binaries
// and tests apply exactly the files in this directory.
package migrations

import (
	"embed"
	"io/fs"
)

//go:embed scc/*.sql provider/*.sql
var files embed.FS

// SCC returns the migrations of the application database.
func SCC() fs.FS { return sub("scc") }

// Provider returns the migrations of the mock provider database.
func Provider() fs.FS { return sub("provider") }

func sub(dir string) fs.FS {
	f, err := fs.Sub(files, dir)
	if err != nil {
		// Only possible if the embed pattern and dir disagree: a programming error.
		panic(err)
	}
	return f
}
