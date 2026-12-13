//go:build unix

package cmd

import (
	"io/fs"
	"os"
	"syscall"
)

// replaceableByRename reports whether renaming the temp file over the target
// keeps everything a reader of the target sees: it must be the target's only
// link, and the temp file must carry the target's owner and group (it is
// chowned to them when they differ, which needs privilege).
func replaceableByRename(target fs.FileInfo, tmpName string) bool {
	st, ok := target.Sys().(*syscall.Stat_t)
	if !ok {
		return true
	}
	if st.Nlink != 1 {
		return false
	}
	tmpInfo, err := os.Stat(tmpName)
	if err != nil {
		return false
	}
	tmpSt, ok := tmpInfo.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	if tmpSt.Uid == st.Uid && tmpSt.Gid == st.Gid {
		return true
	}
	return os.Chown(tmpName, int(st.Uid), int(st.Gid)) == nil
}
