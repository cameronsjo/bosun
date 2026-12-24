package dockertest

import (
	"context"
	"sync"
	"testing"

	"github.com/moby/moby/client"
	"github.com/stretchr/testify/assert"
)

// TestMockDockerAPI_ResetDuringContainerStats pins that Reset takes the lock
// ContainerStats counts under. Without it the race detector fails this test.
func TestMockDockerAPI_ResetDuringContainerStats(t *testing.T) {
	m := NewMockDockerAPI()
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		for range 100 {
			_, _ = m.ContainerStats(context.Background(), "web", client.ContainerStatsOptions{})
		}
	}()
	go func() {
		defer wg.Done()
		for range 100 {
			m.Reset()
		}
	}()
	wg.Wait()

	m.Reset()
	assert.Zero(t, m.ContainerStatsCalls)
}
