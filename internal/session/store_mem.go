package session

import (
	"context"
	"sort"
	"sync"
	"time"
)

// MemStore keeps sessions in memory, for development and tests.
type MemStore struct {
	mu        sync.Mutex
	nextID    uint64
	nextEntry uint64
	sessions  map[string]Session
	entries   map[uint64][]Entry // by session id, every status
	now       func() time.Time
}

// NewMemStore creates an empty in-memory store.
func NewMemStore() *MemStore {
	return &MemStore{sessions: map[string]Session{}, entries: map[uint64][]Entry{}, now: time.Now}
}

// Create implements Store.
func (s *MemStore) Create(_ context.Context, sess Session) (Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.sessions[sess.Code]; ok {
		return Session{}, ErrCodeTaken
	}
	s.nextID++
	sess.ID = s.nextID
	sess.CreatedAt = s.now()
	sess.UpdatedAt = sess.CreatedAt
	s.sessions[sess.Code] = sess
	return sess, nil
}

func (s *MemStore) load(code string) (*Data, error) {
	sess, ok := s.sessions[code]
	if !ok {
		return nil, ErrNotFound
	}
	d := &Data{Session: sess}
	for _, e := range s.entries[sess.ID] {
		if e.Status == StatusQueued || e.Status == StatusPlaying {
			d.Entries = append(d.Entries, e)
		}
	}
	sortEntries(d.Entries)
	return d, nil
}

// Load implements Store.
func (s *MemStore) Load(_ context.Context, code string) (*Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load(code)
}

// Update implements Store.
func (s *MemStore) Update(_ context.Context, code string, fn func(*Data) error) (*Data, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.load(code)
	if err != nil {
		return nil, err
	}
	if err := fn(d); err != nil {
		return nil, err
	}

	now := s.now()
	d.Session.Version++
	d.Session.UpdatedAt = now
	s.sessions[code] = d.Session

	all := s.entries[d.Session.ID]
	removed := map[uint64]bool{}
	for _, id := range d.removed {
		removed[id] = true
	}
	byID := map[uint64]int{}
	kept := all[:0]
	for _, e := range all {
		if !removed[e.ID] {
			byID[e.ID] = len(kept)
			kept = append(kept, e)
		}
	}
	for i := range d.Entries {
		e := &d.Entries[i]
		e.Position = int64(i)
		e.SessionID = d.Session.ID
		e.UpdatedAt = now
		if e.ID == 0 {
			s.nextEntry++
			e.ID = s.nextEntry
			e.CreatedAt = now
			kept = append(kept, *e)
			continue
		}
		if idx, ok := byID[e.ID]; ok {
			kept[idx] = *e
		}
	}
	s.entries[d.Session.ID] = kept
	d.removed = nil
	return d, nil
}

// DeleteIdle implements Store.
func (s *MemStore) DeleteIdle(_ context.Context, before time.Time) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var n int64
	for code, sess := range s.sessions {
		if sess.UpdatedAt.Before(before) {
			delete(s.sessions, code)
			delete(s.entries, sess.ID)
			n++
		}
	}
	return n, nil
}

// sortEntries puts the playing entry first, then queued ones by position.
func sortEntries(entries []Entry) {
	sort.SliceStable(entries, func(i, j int) bool {
		pi, pj := entries[i].Status == StatusPlaying, entries[j].Status == StatusPlaying
		if pi != pj {
			return pi
		}
		if entries[i].Position != entries[j].Position {
			return entries[i].Position < entries[j].Position
		}
		return entries[i].ID < entries[j].ID
	})
}
