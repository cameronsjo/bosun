package reconcile

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCommandBuffers_Write(t *testing.T) {
	const limit = commandOutputByteMax
	fill := func(s string, n int) string { return strings.Repeat(s, n) }
	tests := []struct {
		name     string
		writes   []string
		wantHead string
		wantTail string
	}{
		{name: "empty"},
		{name: "below the cap", writes: []string{"a\x1b\n", "b\n"}, wantHead: "a\x1b\nb\n", wantTail: "a\x1b\nb\n"},
		{
			name:     "exactly at the cap",
			writes:   []string{fill("a", limit)},
			wantHead: fill("a", limit),
			wantTail: fill("a", limit),
		},
		{
			name:     "one over the cap",
			writes:   []string{"H" + fill("a", limit-1) + "T"},
			wantHead: "H" + fill("a", limit-1) + "…",
			wantTail: "…" + fill("a", limit-1) + "T",
		},
		{
			name:     "a write straddles the cap",
			writes:   []string{fill("a", limit-2), "bbbb"},
			wantHead: fill("a", limit-2) + "bb…",
			wantTail: "…" + fill("a", limit-4) + "bbbb",
		},
		{
			name:     "writes continue after the cap",
			writes:   []string{fill("a", limit), "b", "", "c"},
			wantHead: fill("a", limit) + "…",
			wantTail: "…" + fill("a", limit-2) + "bc",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var head headBuffer
			tail := newStderrTail()
			for _, w := range tc.writes {
				n, err := head.Write([]byte(w))
				require.NoError(t, err)
				assert.Equal(t, len(w), n, "a short count makes os/exec fail the command")
				n, err = tail.Write([]byte(w))
				require.NoError(t, err)
				assert.Equal(t, len(w), n, "a short count makes os/exec fail the command")
			}
			// Not assert.Equal: a failure would print both 16 KiB strings.
			assert.True(t, tc.wantHead == head.String(), "head buffer kept the wrong bytes")
			assert.True(t, tc.wantTail == tail.raw(), "tail buffer kept the wrong bytes")
		})
	}
}

func TestTailBuffer_RawDropsSplitCharacter(t *testing.T) {
	b := &tailBuffer{limit: 4}
	_, _ = b.Write([]byte("x€ab")) // the cut lands inside the 3-byte "€"
	assert.Equal(t, "…ab", b.raw())
	assert.True(t, utf8.ValidString(b.raw()))
}

func TestTailBuffer_KeepsTail(t *testing.T) {
	b := &tailBuffer{limit: 4}
	_, _ = b.Write([]byte("ab"))
	assert.Equal(t, "ab", b.String())
	_, _ = b.Write([]byte("cdef"))
	assert.Equal(t, "[truncated] cdef", b.String())
}
