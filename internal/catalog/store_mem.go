package catalog

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"
)

// MemStore keeps songs in memory, for development and tests.
type MemStore struct {
	mu     sync.RWMutex
	nextID uint64
	songs  map[uint64]Song
	byHash map[string]uint64
}

// NewMemStore creates an empty in-memory store.
func NewMemStore() *MemStore {
	return &MemStore{songs: map[uint64]Song{}, byHash: map[string]uint64{}}
}

// Search implements Store.
func (s *MemStore) Search(_ context.Context, q string, limit, offset int) ([]Song, error) {
	terms := searchTerms(q)
	s.mu.RLock()
	var matches []Song
	for _, song := range s.songs {
		hay := strings.ToLower(song.Title + " " + song.Artist)
		ok := true
		for _, t := range terms {
			if !strings.Contains(hay, t) {
				ok = false
				break
			}
		}
		if ok {
			matches = append(matches, song)
		}
	}
	s.mu.RUnlock()

	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Title != matches[j].Title {
			return matches[i].Title < matches[j].Title
		}
		return matches[i].ID < matches[j].ID
	})
	if offset >= len(matches) {
		return nil, nil
	}
	matches = matches[offset:]
	if len(matches) > limit {
		matches = matches[:limit]
	}
	return matches, nil
}

// ByIDs implements Store.
func (s *MemStore) ByIDs(_ context.Context, ids []uint64) (map[uint64]Song, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uint64]Song, len(ids))
	for _, id := range ids {
		if song, ok := s.songs[id]; ok {
			out[id] = song
		}
	}
	return out, nil
}

// ByHashes implements Store.
func (s *MemStore) ByHashes(_ context.Context, hashes []string) (map[string]Song, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[string]Song, len(hashes))
	for _, h := range hashes {
		if id, ok := s.byHash[h]; ok {
			out[h] = s.songs[id]
		}
	}
	return out, nil
}

// Upsert implements Store.
func (s *MemStore) Upsert(_ context.Context, songs []Song) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, song := range songs {
		if id, ok := s.byHash[song.Hash]; ok {
			song.ID = id
			song.CreatedAt = s.songs[id].CreatedAt
		} else {
			s.nextID++
			song.ID = s.nextID
			song.CreatedAt = time.Now()
			s.byHash[song.Hash] = song.ID
		}
		s.songs[song.ID] = song
	}
	return nil
}

// UpdateMetadata implements Store.
func (s *MemStore) UpdateMetadata(_ context.Context, hash, title, artist, genre string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byHash[hash]
	if !ok {
		return false, nil
	}
	song := s.songs[id]
	if title != "" {
		song.Title = title
	}
	if artist != "" {
		song.Artist = artist
	}
	if genre != "" {
		song.Genre = genre
	}
	s.songs[id] = song
	return true, nil
}

// SetMetadata implements Store.
func (s *MemStore) SetMetadata(_ context.Context, hash, title, artist, genre string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byHash[hash]
	if !ok {
		return false, nil
	}
	song := s.songs[id]
	song.Title, song.Artist, song.Genre = title, artist, genre
	s.songs[id] = song
	return true, nil
}

// Delete implements Store.
func (s *MemStore) Delete(_ context.Context, hash string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id, ok := s.byHash[hash]
	if !ok {
		return false, nil
	}
	delete(s.byHash, hash)
	delete(s.songs, id)
	return true, nil
}

// Count implements Store.
func (s *MemStore) Count(context.Context) (int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return int64(len(s.songs)), nil
}
