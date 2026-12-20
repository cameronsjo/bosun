//go:build !windows

package reconcile

import (
	"errors"
	"os"
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// On some network and FUSE filesystems flock(2) returns success without
// locking, so two daemons both believe they hold the reconcile lock. These
// tests replace flockFn to simulate such a filesystem and pin the self-test
// that acquireLock runs after taking the lock.

func stubFlock(t *testing.T, fn func(fd, how int) error) {
	t.Helper()
	orig := flockFn
	flockFn = fn
	t.Cleanup(func() { flockFn = orig })
}

func TestAcquireLock_RefusesFilesystemWhereFlockIsNoop(t *testing.T) {
	lockFile := privateLockPath(t, t.TempDir(), "reconcile.lock")
	stubFlock(t, func(int, int) error { return nil })

	r := NewReconciler(DefaultConfig())
	r.lockFile = lockFile

	err := r.acquireLock()
	require.Error(t, err)
	assert.ErrorIs(t, err, ErrLockNotEnforced)
	assert.Contains(t, err.Error(), lockFile, "the error must name the lock path")
	assert.Contains(t, err.Error(), "must be on a local filesystem")
	assert.Nil(t, r.lockFd, "a lock that the filesystem does not enforce must not be kept")
	assert.FileExists(t, lockFile, "a refused lock must not remove the lock file")
}

func TestAcquireLock_SelfTestPassesOnEnforcingFilesystem(t *testing.T) {
	lockFile := privateLockPath(t, t.TempDir(), "reconcile.lock")
	var probes int
	stubFlock(t, func(fd, how int) error {
		if how == syscall.LOCK_EX|syscall.LOCK_NB {
			probes++
		}
		return syscall.Flock(fd, how)
	})

	r := NewReconciler(DefaultConfig())
	r.lockFile = lockFile

	require.NoError(t, r.acquireLock())
	defer r.releaseLock()
	assert.Equal(t, 2, probes, "acquireLock must take the lock and then probe it from a second descriptor")
}

func TestAcquireLock_SelfTestFailsClosedOnUnexpectedProbeError(t *testing.T) {
	lockFile := privateLockPath(t, t.TempDir(), "reconcile.lock")
	var calls int
	stubFlock(t, func(fd, how int) error {
		if how == syscall.LOCK_EX|syscall.LOCK_NB {
			calls++
			if calls == 2 {
				return syscall.ENOLCK
			}
		}
		return syscall.Flock(fd, how)
	})

	r := NewReconciler(DefaultConfig())
	r.lockFile = lockFile

	err := r.acquireLock()
	require.Error(t, err)
	assert.ErrorIs(t, err, syscall.ENOLCK)
	assert.False(t, errors.Is(err, ErrLockNotEnforced))
	assert.Contains(t, err.Error(), lockFile)
	assert.Contains(t, err.Error(), "cannot verify")
	assert.Nil(t, r.lockFd)

	// The failed acquire must have released its real lock.
	stubFlock(t, syscall.Flock)
	require.NoError(t, r.acquireLock())
	r.releaseLock()
}

func TestAcquireLock_ReleasesRealLockAfterNoopRefusal(t *testing.T) {
	lockFile := privateLockPath(t, t.TempDir(), "reconcile.lock")

	// First lock is real, the probe pretends to succeed.
	var calls int
	stubFlock(t, func(fd, how int) error {
		if how == syscall.LOCK_EX|syscall.LOCK_NB {
			calls++
			if calls == 2 {
				return nil
			}
		}
		return syscall.Flock(fd, how)
	})

	r := NewReconciler(DefaultConfig())
	r.lockFile = lockFile
	require.ErrorIs(t, r.acquireLock(), ErrLockNotEnforced)

	other, err := os.OpenFile(lockFile, os.O_RDWR, 0)
	require.NoError(t, err)
	defer func() { _ = other.Close() }()
	assert.NoError(t, syscall.Flock(int(other.Fd()), syscall.LOCK_EX|syscall.LOCK_NB),
		"a refused acquire must not leave the file locked")
}

func TestReleaseLock_LeavesLockFileInPlace(t *testing.T) {
	lockFile := privateLockPath(t, t.TempDir(), "reconcile.lock")
	r := NewReconciler(DefaultConfig())
	r.lockFile = lockFile

	require.NoError(t, r.acquireLock())
	r.releaseLock()
	assert.FileExists(t, lockFile, "removing a flock file races another holder; it must stay")
}

// stubFlockOnFirstLock runs inject just before the real first LOCK_EX, so
// the self-test's second open sees the injected state.
func stubFlockOnFirstLock(t *testing.T, inject func()) {
	t.Helper()
	done := false
	stubFlock(t, func(fd, how int) error {
		if !done && how == syscall.LOCK_EX|syscall.LOCK_NB {
			done = true
			inject()
		}
		return syscall.Flock(fd, how)
	})
}

func TestAcquireLock_SelfTestFailsWhenSecondDescriptorCannotOpen(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses the file mode that makes the second open fail")
	}
	lockFile := privateLockPath(t, t.TempDir(), "reconcile.lock")
	stubFlockOnFirstLock(t, func() { require.NoError(t, os.Chmod(lockFile, 0o000)) })

	r := NewReconciler(DefaultConfig())
	r.lockFile = lockFile

	err := r.acquireLock()
	require.Error(t, err)
	assert.ErrorIs(t, err, os.ErrPermission)
	assert.Contains(t, err.Error(), "cannot verify")
	assert.Contains(t, err.Error(), lockFile)
	assert.Nil(t, r.lockFd)
}

func TestAcquireLock_SelfTestRefusesReplacedLockPath(t *testing.T) {
	lockFile := privateLockPath(t, t.TempDir(), "reconcile.lock")
	stubFlockOnFirstLock(t, func() {
		require.NoError(t, os.Rename(lockFile, lockFile+".old"))
		require.NoError(t, os.WriteFile(lockFile, nil, 0o600))
	})

	r := NewReconciler(DefaultConfig())
	r.lockFile = lockFile

	err := r.acquireLock()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "identity changed during the lock self-test")
	assert.Nil(t, r.lockFd)
}
