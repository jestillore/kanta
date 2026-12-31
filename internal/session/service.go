package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rs/zerolog/log"

	"kanta/internal/catalog"
	"kanta/internal/httpx"
	"kanta/internal/realtime"
)

const (
	// codeAlphabet leaves out characters that are easy to confuse: 0/O, 1/I/L.
	codeAlphabet  = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
	codeLength    = 6
	maxQueue      = 200
	maxPerClient  = 30
	maxSingerName = 40
)

// Songs looks up song metadata for queue entries.
type Songs interface {
	ByIDs(ctx context.Context, ids []uint64) (map[uint64]catalog.Song, error)
}

// Service runs sessions and their queues.
type Service struct {
	store Store
	songs Songs
	hub   realtime.Hub
	// publicURL is the base of join links; empty means guess per request.
	publicURL string
}

// NewService creates the session service.
func NewService(store Store, songs Songs, hub realtime.Hub, publicURL string) *Service {
	return &Service{store: store, songs: songs, hub: hub, publicURL: strings.TrimRight(publicURL, "/")}
}

func randomCode() (string, error) {
	b := make([]byte, codeLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = codeAlphabet[int(b[i])%len(codeAlphabet)]
	}
	return string(b), nil
}

func hashSecret(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// NormalizeCode upper-cases a typed code and maps look-alike characters.
func NormalizeCode(code string) string {
	code = strings.ToUpper(strings.TrimSpace(code))
	return strings.NewReplacer("0", "O", "1", "I", "-", "", " ", "").Replace(code)
}

// Create starts a new session. baseURL is used for the join link when no
// public URL is configured.
func (s *Service) Create(ctx context.Context, baseURL string) (Created, error) {
	tokenBytes := make([]byte, 32)
	if _, err := rand.Read(tokenBytes); err != nil {
		return Created{}, err
	}
	token := base64.RawURLEncoding.EncodeToString(tokenBytes)

	for range 10 {
		code, err := randomCode()
		if err != nil {
			return Created{}, err
		}
		_, err = s.store.Create(ctx, Session{Code: code, PlayerTokenHash: hashSecret(token)})
		if errors.Is(err, ErrCodeTaken) {
			continue
		}
		if err != nil {
			return Created{}, err
		}
		return Created{Code: code, PlayerToken: token, JoinURL: s.JoinURL(baseURL, code)}, nil
	}
	return Created{}, errors.New("could not find a free session code")
}

// JoinURL is the link phones open to join; the QR code on the player holds it.
func (s *Service) JoinURL(baseURL, code string) string {
	base := s.publicURL
	if base == "" {
		base = strings.TrimRight(baseURL, "/")
	}
	return base + "/join/" + code
}

// State returns the current state of a session.
func (s *Service) State(ctx context.Context, code string) (State, error) {
	d, err := s.store.Load(ctx, code)
	if err != nil {
		return State{}, mapErr(err)
	}
	return s.view(ctx, d)
}

// Version returns the current version of a session.
func (s *Service) Version(ctx context.Context, code string) (int64, error) {
	d, err := s.store.Load(ctx, code)
	if err != nil {
		return 0, mapErr(err)
	}
	return d.Session.Version, nil
}

func mapErr(err error) error {
	if errors.Is(err, ErrNotFound) {
		return httpx.NotFoundError{What: "session"}
	}
	return err
}

func (s *Service) view(ctx context.Context, d *Data) (State, error) {
	ids := make([]uint64, 0, len(d.Entries))
	for _, e := range d.Entries {
		ids = append(ids, e.SongID)
	}
	songs, err := s.songs.ByIDs(ctx, ids)
	if err != nil {
		return State{}, err
	}

	st := State{Code: d.Session.Code, Version: d.Session.Version, Paused: d.Session.Paused, Queue: []EntryView{}}
	for _, e := range d.Entries {
		song, ok := songs[e.SongID]
		if !ok {
			// Deleted in the admin panel while queued; the player skips it.
			song = catalog.Song{ID: e.SongID, Title: "Removed song"}
		}
		v := EntryView{
			ID:     e.ID,
			Singer: e.Singer,
			Song:   SongInfo{ID: song.ID, Title: song.Title, Artist: song.Artist, DurationMs: song.DurationMs},
		}
		switch e.Status {
		case StatusPlaying:
			st.NowPlaying = &v
		case StatusQueued:
			st.Queue = append(st.Queue, v)
		}
	}
	return st, nil
}

// update runs a change, starts the next song when nothing is playing,
// publishes the new version and returns the new state.
func (s *Service) update(ctx context.Context, code string, fn func(*Data) error) (State, error) {
	st, _, err := s.change(ctx, code, fn)
	return st, err
}

func (s *Service) change(ctx context.Context, code string, fn func(*Data) error) (State, *Data, error) {
	d, err := s.store.Update(ctx, code, func(d *Data) error {
		before := playingID(d)
		if err := fn(d); err != nil {
			return err
		}
		promote(d)
		if playingID(d) != before {
			// A new song starts unpaused.
			d.Session.Paused = false
		}
		return nil
	})
	if err != nil {
		return State{}, nil, mapErr(err)
	}
	if err := s.hub.Publish(ctx, code, d.Session.Version); err != nil {
		// Clients still catch up on their next resync, so don't fail the change.
		log.Warn().Err(err).Msg("publishing session change failed")
	}
	st, err := s.view(ctx, d)
	return st, d, err
}

// playingID is the id of the entry playing now, or 0.
func playingID(d *Data) uint64 {
	for _, e := range d.Entries {
		if e.Status == StatusPlaying {
			return e.ID
		}
	}
	return 0
}

// promote marks the first queued entry as playing when nothing plays, and
// keeps the playing entry first.
func promote(d *Data) {
	active := d.Entries[:0:0]
	var finished []Entry
	for _, e := range d.Entries {
		if e.Status == StatusQueued || e.Status == StatusPlaying {
			active = append(active, e)
		} else {
			finished = append(finished, e)
		}
	}
	playing := false
	for _, e := range active {
		if e.Status == StatusPlaying {
			playing = true
		}
	}
	if !playing && len(active) > 0 {
		active[0].Status = StatusPlaying
	}
	// The list order is the queue order; stored positions are stale for new
	// entries, so don't sort by them. Only move the playing entry to the front.
	ordered := make([]Entry, 0, len(d.Entries))
	for _, e := range active {
		if e.Status == StatusPlaying {
			ordered = append(ordered, e)
		}
	}
	for _, e := range active {
		if e.Status != StatusPlaying {
			ordered = append(ordered, e)
		}
	}
	d.Entries = append(ordered, finished...)
}

func (s *Service) isPlayer(d *Data, token string) bool {
	if token == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(hashSecret(token)), []byte(d.Session.PlayerTokenHash)) == 1
}

// Add puts a song at the end of the queue.
func (s *Service) Add(ctx context.Context, code string, songID uint64, singer string, caller Caller) (State, uint64, error) {
	singer = strings.TrimSpace(singer)
	if singer == "" {
		return State{}, 0, httpx.BadRequestError{Reason: "singer name is required"}
	}
	if utf8.RuneCountInString(singer) > maxSingerName {
		return State{}, 0, httpx.BadRequestError{Reason: "singer name is too long"}
	}
	if len(caller.ClientID) < 16 || len(caller.ClientID) > 128 {
		return State{}, 0, httpx.BadRequestError{Reason: "missing client id"}
	}
	songs, err := s.songs.ByIDs(ctx, []uint64{songID})
	if err != nil {
		return State{}, 0, err
	}
	if _, ok := songs[songID]; !ok {
		return State{}, 0, httpx.NotFoundError{What: "song"}
	}

	addedBy := hashSecret(caller.ClientID)
	st, d, err := s.change(ctx, code, func(d *Data) error {
		if len(d.Entries) >= maxQueue {
			return httpx.BadRequestError{Reason: "the queue is full"}
		}
		mine := 0
		for _, e := range d.Entries {
			if e.AddedBy == addedBy {
				mine++
			}
		}
		if mine >= maxPerClient {
			return httpx.BadRequestError{Reason: "you have too many songs in the queue"}
		}
		d.Entries = append(d.Entries, Entry{SongID: songID, Singer: singer, AddedBy: addedBy, Status: StatusQueued})
		return nil
	})
	if err != nil {
		return State{}, 0, err
	}
	// Ids only grow, so the newest entry of this client for this song is the new one.
	var id uint64
	for _, e := range d.Entries {
		if e.AddedBy == addedBy && e.SongID == songID && e.ID > id {
			id = e.ID
		}
	}
	return st, id, nil
}

// Remove takes an entry off the queue. Joiners may remove their own songs;
// the player may remove any, which skips the song if it is playing.
func (s *Service) Remove(ctx context.Context, code string, entryID uint64, caller Caller) (State, error) {
	return s.update(ctx, code, func(d *Data) error {
		player := s.isPlayer(d, caller.PlayerToken)
		for i, e := range d.Entries {
			if e.ID != entryID {
				continue
			}
			if !player && (caller.ClientID == "" || e.AddedBy != hashSecret(caller.ClientID)) {
				return httpx.ForbiddenError{Reason: "you can only remove your own songs"}
			}
			if e.Status == StatusPlaying {
				if !player {
					return httpx.ForbiddenError{Reason: "only the player can skip the current song"}
				}
				d.Entries[i].Status = StatusSkipped
				return nil
			}
			d.Remove(entryID)
			return nil
		}
		return httpx.NotFoundError{What: "queue entry"}
	})
}

// Finish ends the playing entry and starts the next one. It only acts when
// entryID is still the playing entry, so a player that retries or two
// player tabs can't skip two songs.
func (s *Service) Finish(ctx context.Context, code string, entryID uint64, skipped bool, caller Caller) (State, error) {
	return s.update(ctx, code, func(d *Data) error {
		if !s.isPlayer(d, caller.PlayerToken) {
			return httpx.ForbiddenError{Reason: "only the player can end a song"}
		}
		for i, e := range d.Entries {
			if e.ID == entryID && e.Status == StatusPlaying {
				d.Entries[i].Status = StatusDone
				if skipped {
					d.Entries[i].Status = StatusSkipped
				}
				return nil
			}
		}
		return nil
	})
}

// Skip ends the playing entry and starts the next one. Anyone in the session
// may skip. Like Finish, it only acts when entryID is still playing, so two
// phones pressing skip at once skip one song.
func (s *Service) Skip(ctx context.Context, code string, entryID uint64, caller Caller) (State, error) {
	if !validClient(caller) {
		return State{}, httpx.BadRequestError{Reason: "missing client id"}
	}
	return s.update(ctx, code, func(d *Data) error {
		for i, e := range d.Entries {
			if e.ID == entryID && e.Status == StatusPlaying {
				d.Entries[i].Status = StatusSkipped
				return nil
			}
		}
		return nil
	})
}

// SetPaused pauses or resumes the playing entry, for everyone: the player
// follows it and every phone shows it. Anyone in the session may do it. A
// press for an entry that is no longer playing does nothing.
func (s *Service) SetPaused(ctx context.Context, code string, entryID uint64, paused bool, caller Caller) (State, error) {
	if !validClient(caller) {
		return State{}, httpx.BadRequestError{Reason: "missing client id"}
	}
	return s.update(ctx, code, func(d *Data) error {
		if playingID(d) == entryID {
			d.Session.Paused = paused
		}
		return nil
	})
}

// validClient reports whether the caller is a joiner with a client id, or the player.
func validClient(c Caller) bool {
	return c.PlayerToken != "" || (len(c.ClientID) >= 16 && len(c.ClientID) <= 128)
}

// Move puts a queued entry at a new index in the queue (0 = next up). Only
// the player may reorder.
func (s *Service) Move(ctx context.Context, code string, entryID uint64, index int, caller Caller) (State, error) {
	return s.update(ctx, code, func(d *Data) error {
		if !s.isPlayer(d, caller.PlayerToken) {
			return httpx.ForbiddenError{Reason: "only the player can reorder the queue"}
		}
		var playing []Entry
		var queued []Entry
		var moved *Entry
		for _, e := range d.Entries {
			switch {
			case e.ID == entryID && e.Status == StatusQueued:
				m := e
				moved = &m
			case e.Status == StatusPlaying:
				playing = append(playing, e)
			default:
				queued = append(queued, e)
			}
		}
		if moved == nil {
			return httpx.NotFoundError{What: "queued entry"}
		}
		index = max(0, min(index, len(queued)))
		queued = append(queued[:index], append([]Entry{*moved}, queued[index:]...)...)
		d.Entries = append(playing, queued...)
		return nil
	})
}

// CheckPlayer reports whether token is the player token of the session.
func (s *Service) CheckPlayer(ctx context.Context, code, token string) (bool, error) {
	d, err := s.store.Load(ctx, code)
	if err != nil {
		return false, mapErr(err)
	}
	return s.isPlayer(d, token), nil
}

// Subscribe listens for changes to a session; see realtime.Hub.
func (s *Service) Subscribe(code string) (<-chan int64, func()) {
	return s.hub.Subscribe(code)
}

// RunCleanup deletes idle sessions every interval until ctx ends. Running it
// on every replica is safe: deleting twice does nothing.
func (s *Service) RunCleanup(ctx context.Context, ttl, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		n, err := s.store.DeleteIdle(ctx, time.Now().Add(-ttl))
		if err != nil && ctx.Err() == nil {
			log.Warn().Err(err).Msg("deleting idle sessions failed")
		} else if n > 0 {
			log.Info().Int64("sessions", n).Msg("deleted idle sessions")
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
