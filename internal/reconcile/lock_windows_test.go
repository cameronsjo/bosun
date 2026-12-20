//go:build windows

package reconcile

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/sys/windows"
)

func TestAcquireLockCreatesNestedParentWindows(t *testing.T) {
	base := t.TempDir()
	lockFile := filepath.Join(base, "nested", "locks", "reconcile.lock")
	r := NewReconciler(&Config{LockFile: lockFile})

	require.NoError(t, r.acquireLock())
	assert.FileExists(t, lockFile)
	assert.DirExists(t, filepath.Dir(lockFile))

	r.releaseLock()
	assert.Nil(t, r.lockFd)
}

func TestAcquireLockRefusesNoopLockingWindows(t *testing.T) {
	orig := lockFileExFn
	lockFileExFn = func(windows.Handle, uint32, uint32, uint32, uint32, *windows.Overlapped) error { return nil }
	t.Cleanup(func() { lockFileExFn = orig })

	lockFile := filepath.Join(t.TempDir(), "reconcile.lock")
	r := NewReconciler(&Config{LockFile: lockFile})

	err := r.acquireLock()
	require.ErrorIs(t, err, ErrLockNotEnforced)
	assert.Contains(t, err.Error(), lockFile)
	assert.Nil(t, r.lockFd)
}

func TestAcquireLockSelfTestPassesWindows(t *testing.T) {
	lockFile := filepath.Join(t.TempDir(), "reconcile.lock")
	r := NewReconciler(&Config{LockFile: lockFile})

	require.NoError(t, r.acquireLock())
	r.releaseLock()
	assert.FileExists(t, lockFile)
}
