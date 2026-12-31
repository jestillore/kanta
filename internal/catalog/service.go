package catalog

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"kanta/internal/httpx"
)

const (
	// DefaultPageSize is the number of songs per search page.
	DefaultPageSize = 25
	maxPageSize     = 100
	maxOffset       = 1000
)

// Service answers song searches and serves song files.
type Service struct {
	store     Store
	mediaDir  string
	soundFont string
}

// NewService creates the catalog service.
func NewService(store Store, mediaDir, soundFont string) *Service {
	return &Service{store: store, mediaDir: mediaDir, soundFont: soundFont}
}

// Search returns one page of matching songs.
func (s *Service) Search(ctx context.Context, q string, limit, offset int) (SearchResult, error) {
	if limit <= 0 || limit > maxPageSize {
		limit = DefaultPageSize
	}
	if offset < 0 || offset > maxOffset {
		return SearchResult{}, httpx.BadRequestError{Reason: "offset out of range"}
	}
	// Ask for one extra to know whether another page exists.
	songs, err := s.store.Search(ctx, q, limit+1, offset)
	if err != nil {
		return SearchResult{}, err
	}
	res := SearchResult{Songs: songs}
	if len(songs) > limit {
		res.Songs = songs[:limit]
		res.More = true
	}
	if res.Songs == nil {
		res.Songs = []Song{}
	}
	return res, nil
}

// Get returns one song.
func (s *Service) Get(ctx context.Context, id uint64) (Song, error) {
	songs, err := s.store.ByIDs(ctx, []uint64{id})
	if err != nil {
		return Song{}, err
	}
	song, ok := songs[id]
	if !ok {
		return Song{}, httpx.NotFoundError{What: "song"}
	}
	return song, nil
}

// ByIDs returns the songs that exist among ids.
func (s *Service) ByIDs(ctx context.Context, ids []uint64) (map[uint64]Song, error) {
	return s.store.ByIDs(ctx, ids)
}

// FilePath returns the absolute path of a song's MIDI or lyrics file.
func (s *Service) FilePath(ctx context.Context, id uint64, kind string) (string, error) {
	song, err := s.Get(ctx, id)
	if err != nil {
		return "", err
	}
	var rel string
	switch kind {
	case "midi":
		rel = MIDIPath(song.Hash)
	case "lyrics":
		rel = LyricsPath(song.Hash)
	default:
		return "", httpx.NotFoundError{What: "file"}
	}
	p := filepath.Join(s.mediaDir, rel)
	if _, err := os.Stat(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", httpx.NotFoundError{What: "song file"}
		}
		return "", err
	}
	return p, nil
}

// SoundFontPath returns the configured SF2 file, if it exists.
func (s *Service) SoundFontPath() (string, error) {
	if _, err := os.Stat(s.soundFont); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", httpx.NotFoundError{What: "soundfont"}
		}
		return "", err
	}
	return s.soundFont, nil
}
