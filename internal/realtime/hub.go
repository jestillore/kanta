// Package realtime tells every replica that a session changed. Messages only
// carry the session code and its new version; listeners load the state
// themselves, so a lost message is repaired by the next one or by a resync.
package realtime

import (
	"context"
	"sync"
)

// Hub publishes session changes and lets connections wait for them.
type Hub interface {
	// Publish announces that the session now has this version.
	Publish(ctx context.Context, code string, version int64) error
	// Subscribe returns a channel that receives new versions of the session,
	// and a function that must be called to stop listening. The channel keeps
	// only the latest version, so a slow reader never blocks publishers.
	Subscribe(code string) (<-chan int64, func())
}

// MemHub delivers changes within one process.
type MemHub struct {
	mu   sync.Mutex
	subs map[string]map[chan int64]struct{}
}

// NewMemHub creates an in-process hub.
func NewMemHub() *MemHub {
	return &MemHub{subs: map[string]map[chan int64]struct{}{}}
}

// Publish implements Hub.
func (h *MemHub) Publish(_ context.Context, code string, version int64) error {
	h.deliver(code, version)
	return nil
}

func (h *MemHub) deliver(code string, version int64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[code] {
		// Replace any unread version with the newer one.
		select {
		case ch <- version:
		default:
			select {
			case <-ch:
			default:
			}
			select {
			case ch <- version:
			default:
			}
		}
	}
}

// Subscribe implements Hub.
func (h *MemHub) Subscribe(code string) (<-chan int64, func()) {
	ch := make(chan int64, 1)
	h.mu.Lock()
	if h.subs[code] == nil {
		h.subs[code] = map[chan int64]struct{}{}
	}
	h.subs[code][ch] = struct{}{}
	h.mu.Unlock()

	var once sync.Once
	return ch, func() {
		once.Do(func() {
			h.mu.Lock()
			delete(h.subs[code], ch)
			if len(h.subs[code]) == 0 {
				delete(h.subs, code)
			}
			h.mu.Unlock()
		})
	}
}
