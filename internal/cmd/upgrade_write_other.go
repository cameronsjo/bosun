//go:build !unix

package cmd

import "io/fs"

// replaceableByRename has no link count or ownership to compare off Unix, so
// the rename is attempted and a failure falls back to an in-place overwrite.
func replaceableByRename(fs.FileInfo, string) bool { return true }
