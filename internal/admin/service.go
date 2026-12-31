// Package admin is the admin panel's API: signing in with the password from
// KANTA_ADMIN_PASSWORD, uploading MIDI files, and editing or deleting songs.
package admin

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/rs/zerolog/log"

	"kanta/internal/catalog"
	"kanta/internal/httpx"
	"kanta/internal/ingest"
)

const (
	// SessionTTL is how long a sign-in lasts.
	SessionTTL = 7 * 24 * time.Hour
	// failDelay slows password guessing to about one try per second.
	failDelay = time.Second
)

// Service checks the admin password and changes the song catalog.
type Service struct {
	store    catalog.Store
	mediaDir string
	password []byte
	key      []byte

	// failMu makes wrong passwords wait their turn, so parallel guesses don't help.
	failMu sync.Mutex
	sleep  func(time.Duration)
	now    func() time.Time
}

// NewService creates the admin service. password must not be empty.
func NewService(store catalog.Store, mediaDir, password string) *Service {
	// The cookie key comes from the password, so changing it signs everyone out.
	key := sha256.Sum256([]byte("kanta admin session\x00" + password))
	pw := sha256.Sum256([]byte(password))
	return &Service{
		store:    store,
		mediaDir: mediaDir,
		password: pw[:],
		key:      key[:],
		sleep:    time.Sleep,
		now:      time.Now,
	}
}

// Login checks a password and returns a session token.
func (s *Service) Login(password string) (string, bool) {
	given := sha256.Sum256([]byte(password))
	if subtle.ConstantTimeCompare(given[:], s.password) != 1 {
		s.failMu.Lock()
		s.sleep(failDelay)
		s.failMu.Unlock()
		return "", false
	}
	exp := strconv.FormatInt(s.now().Add(SessionTTL).Unix(), 10)
	return exp + "." + base64.RawURLEncoding.EncodeToString(s.sign(exp)), true
}

// Valid reports whether a session token was issued by Login and hasn't expired.
func (s *Service) Valid(token string) bool {
	exp, sig, ok := strings.Cut(token, ".")
	if !ok {
		return false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, s.sign(exp)) {
		return false
	}
	unix, err := strconv.ParseInt(exp, 10, 64)
	return err == nil && s.now().Unix() < unix
}

func (s *Service) sign(exp string) []byte {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(exp))
	return m.Sum(nil)
}

// Upload is the result of adding one MIDI file.
type Upload struct {
	Song catalog.Song `json:"song"`
	// Existed is true when the file was already in the catalog.
	Existed bool `json:"existed"`
}

// Add imports one uploaded MIDI file.
func (s *Service) Add(ctx context.Context, name string, data []byte) (Upload, error) {
	song, existed, err := ingest.NewImporter(s.store, s.mediaDir).Add(ctx, name, data)
	switch {
	case errors.Is(err, ingest.ErrNotMIDI):
		return Upload{}, httpx.BadRequestError{Reason: "This isn't a MIDI file."}
	case errors.Is(err, ingest.ErrNoLyrics):
		return Upload{}, httpx.BadRequestError{Reason: "This MIDI file has no timed lyrics, so it can't be sung."}
	case errors.Is(err, ingest.ErrTooBig):
		return Upload{}, httpx.BadRequestError{Reason: fmt.Sprintf("The file is bigger than %d MB.", ingest.MaxFileSize>>20)}
	case err != nil:
		return Upload{}, err
	}
	if !existed {
		log.Info().Uint64("song", song.ID).Msg("admin added a song")
	}
	return Upload{Song: song, Existed: existed}, nil
}

// Metadata is what the admin panel can change about a song.
type Metadata struct {
	Title  string `json:"title"`
	Artist string `json:"artist"`
	Genre  string `json:"genre"`
}

// Update sets a song's title, artist and genre.
func (s *Service) Update(ctx context.Context, id uint64, m Metadata) (catalog.Song, error) {
	m = Metadata{Title: clean(m.Title), Artist: clean(m.Artist), Genre: clean(m.Genre)}
	switch {
	case m.Title == "":
		return catalog.Song{}, httpx.BadRequestError{Reason: "A song needs a title."}
	case len([]rune(m.Title)) > 255 || len([]rune(m.Artist)) > 255:
		return catalog.Song{}, httpx.BadRequestError{Reason: "Titles and artists can be at most 255 characters."}
	case len([]rune(m.Genre)) > 64:
		return catalog.Song{}, httpx.BadRequestError{Reason: "A genre can be at most 64 characters."}
	}
	song, err := s.song(ctx, id)
	if err != nil {
		return catalog.Song{}, err
	}
	ok, err := s.store.SetMetadata(ctx, song.Hash, m.Title, m.Artist, m.Genre)
	if err != nil {
		return catalog.Song{}, err
	}
	if !ok {
		return catalog.Song{}, httpx.NotFoundError{What: "song"}
	}
	if err := ingest.RecordEdit(s.mediaDir, ingest.Edit{MD5: song.Hash, Title: m.Title, Artist: m.Artist, Genre: m.Genre}); err != nil {
		return catalog.Song{}, fmt.Errorf("recording edit: %w", err)
	}
	log.Info().Uint64("song", id).Msg("admin edited a song")
	song.Title, song.Artist, song.Genre = m.Title, m.Artist, m.Genre
	return song, nil
}

// Delete removes a song from the catalog, with its files.
func (s *Service) Delete(ctx context.Context, id uint64) error {
	song, err := s.song(ctx, id)
	if err != nil {
		return err
	}
	if _, err := s.store.Delete(ctx, song.Hash); err != nil {
		return err
	}
	// Recorded so a re-import doesn't bring it back from the dataset.
	if err := ingest.RecordEdit(s.mediaDir, ingest.Edit{MD5: song.Hash, Deleted: true}); err != nil {
		return fmt.Errorf("recording deletion: %w", err)
	}
	if err := ingest.RemoveFiles(s.mediaDir, song.Hash); err != nil {
		return fmt.Errorf("removing song files: %w", err)
	}
	log.Info().Uint64("song", id).Msg("admin deleted a song")
	return nil
}

func (s *Service) song(ctx context.Context, id uint64) (catalog.Song, error) {
	songs, err := s.store.ByIDs(ctx, []uint64{id})
	if err != nil {
		return catalog.Song{}, err
	}
	song, ok := songs[id]
	if !ok {
		return catalog.Song{}, httpx.NotFoundError{What: "song"}
	}
	return song, nil
}

// clean drops control characters and extra spaces.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}
