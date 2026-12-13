package daemon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeShutdownSignals replaces Run's signal registration for one test. Run
// receives a channel the test can send on, and stopCalls counts how often Run
// called the stop func. No real signal is raised, so the test binary is safe.
func fakeShutdownSignals(t *testing.T) (sigCh chan os.Signal, stopCalls *atomic.Int32) {
	t.Helper()
	sigCh = make(chan os.Signal, 1)
	stopCalls = &atomic.Int32{}
	original := notifyShutdownSignals
	notifyShutdownSignals = func(...os.Signal) (<-chan os.Signal, func()) {
		return sigCh, func() { stopCalls.Add(1) }
	}
	t.Cleanup(func() { notifyShutdownSignals = original })
	return sigCh, stopCalls
}

func waitRun(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("Run() did not return")
		return nil
	}
}

// TestRun_StopsSignalNotification pins Run's deferred stopSignals: on every way
// out of Run (signal, context cancel, server failure) the signal registration
// is released exactly once before Run returns. Without it, the channel would
// stay registered and keep swallowing SIGTERM/SIGINT after Run returned.
func TestRun_StopsSignalNotification(t *testing.T) {
	tests := []struct {
		name    string
		exit    func(t *testing.T, sigCh chan<- os.Signal, cancel context.CancelFunc)
		badPath bool
		wantErr bool
	}{
		{
			name: "shutdown signal",
			exit: func(_ *testing.T, sigCh chan<- os.Signal, _ context.CancelFunc) {
				sigCh <- syscall.SIGTERM
			},
		},
		{
			name: "context cancel",
			exit: func(_ *testing.T, _ chan<- os.Signal, cancel context.CancelFunc) {
				cancel()
			},
		},
		{
			name:    "server start failure",
			exit:    func(*testing.T, chan<- os.Signal, context.CancelFunc) {},
			badPath: true,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDaemonLogs(t)
			sigCh, stopCalls := fakeShutdownSignals(t)

			dir := shortSocketDir(t)
			socketPath := filepath.Join(dir, "d.sock")
			if tt.badPath {
				parent := filepath.Join(dir, "not-a-dir")
				require.NoError(t, os.WriteFile(parent, []byte("file"), 0o600))
				socketPath = filepath.Join(parent, "d.sock")
			}
			d := socketOnlyDaemon(t, socketPath)

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- d.Run(ctx) }()

			if !tt.badPath {
				require.Eventually(t, func() bool {
					_, err := os.Lstat(socketPath)
					return err == nil
				}, 5*time.Second, 10*time.Millisecond, "socket server never published its socket")
			}
			tt.exit(t, sigCh, cancel)

			err := waitRun(t, done)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, int32(1), stopCalls.Load(), "Run must stop signal notification exactly once before returning")
			if tt.name == "shutdown signal" {
				assert.Contains(t, logs.messages(), "Received shutdown signal",
					"the fake channel must be the one Run waits on, or this case proves nothing")
			}
		})
	}
}

// TestRun_InitialReconcileLog pins the startup log against the coalesced loop
// outcome. reconcileLoop returns the most recent failing cycle's error even when
// a later coalesced cycle succeeds; the startup log must not call that daemon
// "failed". The startup cycle blocks until a second trigger is queued, so the
// follow-up cycle is coalesced into the same loop.
func TestRun_InitialReconcileLog(t *testing.T) {
	tests := []struct {
		name         string
		followupErr  error
		wantMsg      string
		wantReady    bool
		forbiddenMsg string
	}{
		{
			name:         "coalesced cycle recovers",
			followupErr:  nil,
			wantMsg:      "Initial reconciliation recovered: a coalesced cycle succeeded after a failed cycle",
			wantReady:    true,
			forbiddenMsg: "Initial reconciliation failed",
		},
		{
			name:         "coalesced cycle also fails",
			followupErr:  errors.New("follow-up cycle failed"),
			wantMsg:      "Initial reconciliation failed",
			wantReady:    false,
			forbiddenMsg: "Initial reconciliation recovered: a coalesced cycle succeeded after a failed cycle",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			logs := captureDaemonLogs(t)
			fakeShutdownSignals(t)
			d := socketOnlyDaemon(t, filepath.Join(shortSocketDir(t), "d.sock"))
			d.config.InitialDelay = 0

			startupStarted := make(chan struct{})
			releaseStartup := make(chan struct{})
			followupDone := make(chan struct{})
			d.reconcileCycleFn = func(_ context.Context, trigger reconcileTrigger) error {
				if trigger.source == "startup" {
					close(startupStarted)
					<-releaseStartup
					return errors.New("startup cycle failed")
				}
				defer close(followupDone)
				assert.Equal(t, "queued", trigger.source)
				return tt.followupErr
			}

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- d.Run(ctx) }()

			select {
			case <-startupStarted:
			case <-time.After(5 * time.Second):
				t.Fatal("startup reconcile never ran")
			}
			// The startup cycle is still running, so this trigger is queued and
			// becomes the coalesced follow-up cycle of the same loop.
			require.NoError(t, d.TriggerReconcile(ctx, "queued", false))
			close(releaseStartup)
			select {
			case <-followupDone:
			case <-time.After(5 * time.Second):
				t.Fatal("coalesced follow-up cycle never ran")
			}

			require.Eventually(t, func() bool {
				for _, msg := range logs.messages() {
					if msg == tt.wantMsg {
						return true
					}
				}
				return false
			}, 5*time.Second, 10*time.Millisecond, "startup never logged %q", tt.wantMsg)

			cancel()
			require.NoError(t, waitRun(t, done))

			messages := logs.messages()
			assert.Contains(t, messages, "Reconciliation loop completed with error",
				"the loop must still report the earlier failure; only the startup log distinguishes recovery")
			assert.NotContains(t, messages, tt.forbiddenMsg)
			if tt.wantReady {
				assert.Contains(t, messages, "Daemon ready to serve requests")
			} else {
				assert.NotContains(t, messages, "Daemon ready to serve requests")
			}
		})
	}
}

// TestRunReconcileLoop_OutcomeKeepsReconcileLoopContract pins that the outcome
// split leaves reconcileLoop's return value unchanged: a loop whose last
// coalesced cycle recovered still returns the earlier error.
func TestRunReconcileLoop_OutcomeKeepsReconcileLoopContract(t *testing.T) {
	d := newConcurrencyDaemon(t)
	startupErr := errors.New("first cycle failed")

	started := make(chan struct{})
	release := make(chan struct{})
	execute := func(_ context.Context, trigger reconcileTrigger) error {
		if trigger.source == "initial" {
			close(started)
			<-release
			return startupErr
		}
		return nil
	}

	d.reconcileMu.Lock()
	d.reconciling = true
	d.reconcileMu.Unlock()

	done := make(chan reconcileLoopOutcome, 1)
	go func() {
		done <- d.runReconcileLoop(context.Background(), newReconcileTrigger("initial", false), execute)
	}()
	<-started
	require.NoError(t, d.TriggerReconcile(context.Background(), "queued", false))
	close(release)

	outcome := <-done
	require.ErrorIs(t, outcome.err, startupErr, "err keeps reconcileLoop's most-recent-failure contract")
	assert.NoError(t, outcome.finalErr)
	assert.True(t, outcome.recovered())
}
