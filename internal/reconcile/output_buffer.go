package reconcile

import (
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/cameronsjo/bosun/internal/log"
)

// Diagnostic output comes from remote hosts and third-party tools, so captures
// kept for errors, logs and failure decisions are bounded. Two buffers do this,
// and they are separate on purpose because each keeps a different end:
//
//   - headBuffer keeps the first commandOutputByteMax bytes. The remote
//     transfer steps use it: their scripts are short and stop at the first
//     problem.
//   - tailBuffer keeps the last limit bytes. Compose, tar, ssh and pre-deploy
//     hooks can print a lot of progress and warnings before the failure.
//
// Both report every write as fully consumed, so os/exec does not turn
// truncation into a command I/O failure. Use neither for output that is parsed
// as a document: a cut document is invalid. `docker compose ps` JSON on stdout
// is therefore still captured without a limit.

// headBuffer keeps the first commandOutputByteMax bytes written to it.
type headBuffer struct {
	data      []byte
	truncated bool
}

func (b *headBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := commandOutputByteMax - len(b.data)
	if remaining > 0 {
		if remaining > len(p) {
			remaining = len(p)
		}
		b.data = append(b.data, p[:remaining]...)
	}
	if remaining < len(p) {
		b.truncated = true
	}
	return n, nil
}

func (b *headBuffer) String() string {
	if b.truncated {
		return string(b.data) + "…"
	}
	return string(b.data)
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	mu        sync.Mutex
	limit     int
	buf       []byte
	truncated bool
}

// newStderrTail returns the bounded capture for a command's stderr. Use it where
// the end of the text matters: compose health tolerance and ssh retry both
// search it, and it is what an operator reads in the error or log.
func newStderrTail() *tailBuffer {
	return &tailBuffer{limit: commandOutputByteMax}
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.limit; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
		b.truncated = true
	}
	return len(p), nil
}

// raw returns the kept output unchanged, with a leading "…" when earlier output
// was dropped. Output within the limit is returned byte for byte.
func (b *tailBuffer) raw() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.truncated {
		return string(b.buf)
	}
	tail := b.buf
	// The cut can land inside a multi-byte character; drop its remainder.
	for i := 0; i < utf8.UTFMax-1 && len(tail) > 0 && !utf8.RuneStart(tail[0]); i++ {
		tail = tail[1:]
	}
	return "…" + string(tail)
}

// String returns the kept output with control characters removed. Line
// breaks become " | " so the output stays one readable log field.
func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	lines := strings.Split(strings.ReplaceAll(string(b.buf), "\r\n", "\n"), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		if clean := log.SanitizeForOutput(line); clean != "" {
			kept = append(kept, clean)
		}
	}
	out := strings.Join(kept, " | ")
	if b.truncated {
		return "[truncated] " + out
	}
	return out
}
