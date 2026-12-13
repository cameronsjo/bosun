package cmd

import (
	"bytes"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/cameronsjo/bosun/internal/log"
)

// lockedBuffer is a bytes.Buffer safe for the receiver goroutine's writes and
// the test's reads.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// TestRunWebhook_StopsSignalNotification pins runWebhook's deferred
// stopSignals: once a shutdown signal stops the receiver, its signal
// registration is released exactly once before runWebhook returns. Without it,
// the channel would stay registered and keep swallowing SIGTERM/SIGINT. The
// signal is sent on a fake channel, so the test binary is never signalled.
func TestRunWebhook_StopsSignalNotification(t *testing.T) {
	sigCh := make(chan os.Signal, 1)
	var stopCalls atomic.Int32
	originalNotify := notifyWebhookShutdown
	notifyWebhookShutdown = func() (<-chan os.Signal, func()) {
		return sigCh, func() { stopCalls.Add(1) }
	}
	t.Cleanup(func() { notifyWebhookShutdown = originalNotify })

	// Port 0 lets the kernel pick a free port; --secret and --branch keep
	// runWebhook from asking a daemon for either.
	origPort, origSocket, origSecret, origBranch, origFetch := webhookPort, webhookSocket, webhookSecret, webhookBranch, webhookFetchSecret
	webhookPort, webhookSocket, webhookSecret, webhookBranch, webhookFetchSecret = 0, "/nonexistent/bosun.sock", "test-secret", "main", false
	t.Cleanup(func() {
		webhookPort, webhookSocket, webhookSecret, webhookBranch, webhookFetchSecret = origPort, origSocket, origSecret, origBranch, origFetch
	})

	// ui writes through the logger outside console mode, and other tests in
	// this package change the format, so pin JSON output to a buffer here.
	out := &lockedBuffer{}
	originalFormat := log.GetFormat()
	log.Init(&log.Options{Format: log.FormatJSON, Output: out})
	t.Cleanup(func() { log.Init(&log.Options{Format: originalFormat}) })

	done := make(chan struct{})
	go func() {
		defer close(done)
		runWebhook(webhookCmd, nil)
	}()

	// The server goroutine reads the flag globals before this line; waiting for
	// it orders those reads before the cleanup above restores them.
	require.Eventually(t, func() bool {
		return bytes.Contains([]byte(out.String()), []byte("Forwarding to daemon at"))
	}, 5*time.Second, 10*time.Millisecond, "receiver never started")
	assert.Zero(t, stopCalls.Load(), "the registration must stay live while the receiver serves")

	sigCh <- syscall.SIGTERM
	select {
	case <-done:
	case <-time.After(35 * time.Second):
		t.Fatal("runWebhook did not return after a shutdown signal")
	}

	assert.Equal(t, int32(1), stopCalls.Load(), "runWebhook must stop signal notification exactly once before returning")
	assert.Contains(t, out.String(), "Webhook server stopped")
}
