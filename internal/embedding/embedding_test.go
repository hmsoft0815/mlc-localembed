// Copyright (c) 2026 Michael Lechner
// Licensed under the MIT License. See LICENSE file in the project root for full license information.

package embedding

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

type mockEmbedder struct {
	closed  atomic.Bool
	blockCh chan struct{}
	started chan struct{}
}

func (m *mockEmbedder) Embed(documents []string) ([][]float32, error) {
	if m.started != nil {
		select {
		case m.started <- struct{}{}:
		default:
		}
	}
	if m.blockCh != nil {
		<-m.blockCh
	}
	out := make([][]float32, len(documents))
	for i := range documents {
		out[i] = []float32{1, 0, 0}
	}
	return out, nil
}

func (m *mockEmbedder) Close() error {
	m.closed.Store(true)
	return nil
}

func (m *mockEmbedder) SetPooling(string) {}

func TestNewManager(t *testing.T) {
	cacheDir := "./test_cache"
	m := NewManager(cacheDir)
	assert.NotNil(t, m)
	assert.Equal(t, cacheDir, m.cacheDir)
	assert.NotNil(t, m.models)
}

func TestManagerSetOnnxOptions(t *testing.T) {
	m := NewManager("./cache")
	m.SetOnnxOptions(2, 4)
	assert.Equal(t, 2, m.onnxIntraThreads)
	assert.Equal(t, 4, m.onnxInterThreads)
}

func TestManagerClose(t *testing.T) {
	m := NewManager("./cache")
	// Manager should handle empty models map on close
	assert.NotPanics(t, func() {
		m.Close()
	})
	assert.Equal(t, 0, len(m.models))
}

func TestManagerIdleUnload(t *testing.T) {
	m := NewManager("./cache")
	defer m.Close()

	mock := &mockEmbedder{}
	m.mu.Lock()
	m.models["test-model"] = &loadedModel{
		embedder: mock,
		lastUsed: time.Now(),
	}
	m.mu.Unlock()

	m.startIdleReaper(40*time.Millisecond, 10*time.Millisecond)

	assert.Eventually(t, func() bool {
		return mock.closed.Load() && len(m.GetActiveModels()) == 0
	}, 500*time.Millisecond, 10*time.Millisecond, "idle model should be unloaded and closed")
}

func TestManagerIdleUnloadRespectsInFlight(t *testing.T) {
	m := NewManager("./cache")
	defer m.Close()

	blockCh := make(chan struct{})
	started := make(chan struct{}, 1)
	mock := &mockEmbedder{blockCh: blockCh, started: started}

	m.mu.Lock()
	m.models["busy-model"] = &loadedModel{
		embedder: mock,
		lastUsed: time.Now(),
	}
	m.mu.Unlock()

	m.startIdleReaper(30*time.Millisecond, 10*time.Millisecond)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, err := m.Embed("busy-model", []string{"hello"})
		assert.NoError(t, err)
	}()

	<-started
	// Wait longer than the idle timeout while Embed is still running
	time.Sleep(80 * time.Millisecond)
	assert.False(t, mock.closed.Load(), "in-flight model must NOT be unloaded")
	assert.Len(t, m.GetActiveModels(), 1)

	// Unblock Embed and confirm it gets unloaded once idle
	close(blockCh)
	wg.Wait()

	assert.Eventually(t, func() bool {
		return mock.closed.Load() && len(m.GetActiveModels()) == 0
	}, 500*time.Millisecond, 10*time.Millisecond, "model should unload after in-flight request completes")
}
