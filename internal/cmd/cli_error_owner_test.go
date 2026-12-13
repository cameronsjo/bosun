package cmd

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fatih/color"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/cameronsjo/bosun/internal/config"
	"github.com/cameronsjo/bosun/internal/log"
	updatepkg "github.com/cameronsjo/bosun/internal/update"
)

// captureAllOutput runs fn with every place a command can print redirected
// into one buffer: os.Stdout, fatih/color's writer (the ui package), and the
// console logger the ui helpers fall back to. Cobra's own "Error:" line goes to
// the command's err writer, which the caller adds.
func captureAllOutput(t *testing.T, fn func()) string {
	t.Helper()

	log.Init(&log.Options{Format: log.FormatConsole})
	t.Cleanup(func() { log.Init(nil) })

	r, w, err := os.Pipe()
	require.NoError(t, err)
	oldStdout, oldColor := os.Stdout, color.Output
	os.Stdout, color.Output = w, w

	var buf bytes.Buffer
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&buf, r)
		close(done)
	}()

	defer func() {
		os.Stdout, color.Output = oldStdout, oldColor
	}()
	fn()
	_ = w.Close()
	<-done
	return buf.String()
}

// assertErrorPrintedOnce checks that the returned error's text reaches the
// user exactly once: in cobra's "Error:" line, with no copy of it printed by
// the command itself.
func assertErrorPrintedOnce(t *testing.T, printed, cobraOutput, fragment string) {
	t.Helper()
	all := printed + cobraOutput
	// Case-insensitive: a copy that only differs in its capital letter is
	// still a copy ("No alert providers..." and "no alert providers...").
	assert.Equal(t, 1, strings.Count(strings.ToLower(all), strings.ToLower(fragment)),
		"%q should be printed once, by cobra; output was:\n%s", fragment, all)
	assert.Contains(t, cobraOutput, "Error: ", "cobra owns the error line")
}

// TestCLIErrorsPrintedOnce pins one owner per command for the error message:
// cobra prints the returned error, and alert, drift, update and upgrade print
// no line of their own that repeats it. Before the fix, alert and upgrade
// printed their own copy first.
func TestCLIErrorsPrintedOnce(t *testing.T) {
	t.Run("alert test with no providers", func(t *testing.T) {
		cmd := newAlertTestCommand(alertTestDependencies{
			loadConfig: func() (config.AlertConfig, error) { return config.AlertConfig{}, nil },
			getenv:     envGetter(nil),
		})
		cmd.SetArgs(nil)
		cobraOut := new(bytes.Buffer)
		cmd.SetOut(cobraOut)
		cmd.SetErr(cobraOut)

		var err error
		printed := captureAllOutput(t, func() { err = cmd.Execute() })

		require.Error(t, err)
		assertErrorPrintedOnce(t, printed, cobraOut.String(), "no alert providers configured to test")
	})

	t.Run("upgrade traefik with a missing compose file", func(t *testing.T) {
		resetUpgradeTraefikFlags(t)
		missing := filepath.Join(t.TempDir(), "does-not-exist.yml")

		var cobraOut string
		var err error
		printed := captureAllOutput(t, func() {
			cobraOut, err = executeCmd(t, "upgrade", "traefik", "--help=false", "--compose", missing)
		})

		require.Error(t, err)
		assertErrorPrintedOnce(t, printed, cobraOut, "compose file not found")
		assert.Contains(t, cobraOut, "--compose <path>", "the hint travels with the error")
	})

	t.Run("upgrade traefik with a fix that cannot be applied", func(t *testing.T) {
		resetUpgradeTraefikFlags(t)
		dir := t.TempDir()
		compose := filepath.Join(dir, "compose.yml")
		require.NoError(t, os.WriteFile(compose, []byte("services:\n  traefik:\n    image: traefik:v3.2\n"), 0o644))
		dynamic := filepath.Join(dir, "dynamic")
		require.NoError(t, os.Mkdir(dynamic, 0o755))
		broken := "http:\n  middlewares: [unclosed\n"
		require.NoError(t, os.WriteFile(filepath.Join(dynamic, "middlewares.yml"), []byte(broken), 0o644))
		var probe yaml.Node
		parseErr := yaml.Unmarshal([]byte(broken), &probe)
		require.Error(t, parseErr)

		var cobraOut string
		var err error
		printed := captureAllOutput(t, func() {
			cobraOut, err = executeCmd(t, "upgrade", "traefik", "--help=false", "--compose", compose, "--dynamic", dynamic, "--yes")
		})

		require.Error(t, err)
		assertErrorPrintedOnce(t, printed, cobraOut, parseErr.Error())
	})

	t.Run("update check failure", func(t *testing.T) {
		cmd := &cobra.Command{Use: "update", RunE: func(cmd *cobra.Command, _ []string) error {
			return runUpdateWithDependencies(cmd, "1.2.3", true, updateCommandDependencies{
				check: func(context.Context, string) (*updatepkg.Release, bool, error) {
					return nil, false, errors.New("release lookup failed")
				},
			})
		}}
		cmd.SetArgs(nil)
		cobraOut := new(bytes.Buffer)
		cmd.SetOut(cobraOut)
		cmd.SetErr(cobraOut)

		var err error
		printed := captureAllOutput(t, func() { err = cmd.ExecuteContext(context.Background()) })

		require.Error(t, err)
		assertErrorPrintedOnce(t, printed, cobraOut.String(), "release lookup failed")
	})

	t.Run("drift with no deployment state", func(t *testing.T) {
		saveDriftFlags(t)
		driftJSON, driftLive, driftTarget, driftProjectName = false, false, "", ""
		stateFile := filepath.Join(t.TempDir(), "state.json")

		var stdout, cobraOut string
		var err error
		printed := captureAllOutput(t, func() {
			stdout, cobraOut, err = executeDriftCLI(t, "--state-file", stateFile)
		})

		require.Error(t, err)
		assertErrorPrintedOnce(t, printed+stdout, cobraOut, "no deployment state found")
	})
}
