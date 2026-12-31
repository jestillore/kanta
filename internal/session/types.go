// Package session runs karaoke sessions: creating and joining them, the song
// queue, and pushing queue changes to the player and the joiners.
package session

import (
	"time"
)

// Entry statuses.
const (
	StatusQueued  = "queued"
	StatusPlaying = "playing"
	StatusDone    = "done"
	StatusSkipped = "skipped"
)

// Session is one karaoke night. Version goes up on every change, so clients
// can tell whether the state they hold is current.
type Session struct {
	ID              uint64 `gorm:"primaryKey"`
	Code            string `gorm:"size:8;not null;uniqueIndex"`
	PlayerTokenHash string `gorm:"size:64;not null"`
	Version         int64  `gorm:"not null"`
	// Paused is set by whoever pauses the song playing now; the next song starts unpaused.
	Paused    bool `gorm:"not null;default:false"`
	CreatedAt time.Time
	UpdatedAt time.Time `gorm:"index"`
}

// Entry is one song in a session's queue.
type Entry struct {
	ID        uint64 `gorm:"primaryKey"`
	SessionID uint64 `gorm:"not null;index:idx_entries_session_status,priority:1"`
	SongID    uint64 `gorm:"not null"`
	Singer    string `gorm:"size:60;not null"`
	// AddedBy is a hash of the joiner's client id; it lets them remove their own songs.
	AddedBy   string `gorm:"size:64;not null"`
	Status    string `gorm:"size:10;not null;index:idx_entries_session_status,priority:2"`
	Position  int64  `gorm:"not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName keeps the table name explicit.
func (Entry) TableName() string { return "queue_entries" }

// Data is a session with its active entries (playing and queued), loaded for
// a change. Entries are in play order: the playing one first.
type Data struct {
	Session Session
	Entries []Entry
	// removed holds ids of entries deleted during the change.
	removed []uint64
}

// SongInfo is the song part of a queue entry.
type SongInfo struct {
	ID         uint64 `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	DurationMs int64  `json:"durationMs"`
}

// EntryView is a queue entry as clients see it.
type EntryView struct {
	ID     uint64   `json:"id"`
	Song   SongInfo `json:"song"`
	Singer string   `json:"singer"`
}

// State is everything a client shows about a session.
type State struct {
	Code       string     `json:"code"`
	Version    int64      `json:"version"`
	NowPlaying *EntryView `json:"nowPlaying"`
	// Paused is true while the song playing now is paused.
	Paused bool        `json:"paused"`
	Queue  []EntryView `json:"queue"`
}

// Created is returned once, to the computer that starts a session.
type Created struct {
	Code        string `json:"code"`
	PlayerToken string `json:"playerToken"`
	JoinURL     string `json:"joinUrl"`
}

// Caller identifies who is making a change.
type Caller struct {
	// ClientID is a random id each browser keeps in local storage.
	ClientID string
	// PlayerToken is only known to the computer that created the session.
	PlayerToken string
}
