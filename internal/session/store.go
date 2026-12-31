package session

import (
	"context"
	"errors"
	"time"
)

// ErrCodeTaken is returned by Create when the code already exists.
var ErrCodeTaken = errors.New("session code taken")

// ErrNotFound is returned when no session has the code.
var ErrNotFound = errors.New("session not found")

// Store keeps sessions and their queues.
type Store interface {
	// Create stores a new session.
	Create(ctx context.Context, s Session) (Session, error)
	// Load returns the session and its active entries.
	Load(ctx context.Context, code string) (*Data, error)
	// Update loads the session with a lock, calls fn, and saves what fn
	// changed with the version raised by one, all atomically. If fn returns
	// an error nothing is saved.
	Update(ctx context.Context, code string, fn func(*Data) error) (*Data, error)
	// DeleteIdle removes sessions not changed since before.
	DeleteIdle(ctx context.Context, before time.Time) (int64, error)
}

// Remove deletes an entry from the change.
func (d *Data) Remove(id uint64) bool {
	for i, e := range d.Entries {
		if e.ID == id {
			d.Entries = append(d.Entries[:i], d.Entries[i+1:]...)
			if id != 0 {
				d.removed = append(d.removed, id)
			}
			return true
		}
	}
	return false
}
