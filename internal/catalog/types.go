// Package catalog is the song library: search, metadata, and the MIDI and
// lyrics files of each song.
package catalog

import (
	"path/filepath"
	"time"
)

// Song is one karaoke song. Its files live under the media directory at paths
// derived from Hash, so the database only stores metadata.
type Song struct {
	ID           uint64    `gorm:"primaryKey" json:"id"`
	Hash         string    `gorm:"size:32;not null;uniqueIndex" json:"-"`
	Title        string    `gorm:"size:255;not null;index:idx_songs_search,class:FULLTEXT;index:idx_songs_title" json:"title"`
	Artist       string    `gorm:"size:255;not null;default:'';index:idx_songs_search,class:FULLTEXT" json:"artist"`
	Genre        string    `gorm:"size:64;not null;default:''" json:"genre,omitempty"`
	DurationMs   int64     `gorm:"not null" json:"durationMs"`
	LyricsSource string    `gorm:"size:8;not null" json:"-"`
	LyricLines   int       `gorm:"not null" json:"-"`
	CreatedAt    time.Time `json:"-"`
}

// SearchResult is one page of songs.
type SearchResult struct {
	Songs []Song `json:"songs"`
	// More is true when another page exists.
	More bool `json:"more"`
}

// MIDIPath is where a song's MIDI file is stored, relative to the media directory.
func MIDIPath(hash string) string {
	return filepath.Join("midi", shard(hash), hash+".mid")
}

// LyricsPath is where a song's lyrics JSON is stored, relative to the media directory.
func LyricsPath(hash string) string {
	return filepath.Join("lyrics", shard(hash), hash+".json")
}

func shard(hash string) string {
	if len(hash) < 2 {
		return "00"
	}
	return hash[:2]
}
