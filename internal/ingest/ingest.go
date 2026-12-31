// Package ingest imports karaoke songs from the Galaxy MIDI dataset. It reads
// the dataset archive as a stream, so the 150 GB archive never has to be on
// disk: only MIDIs that carry timed lyrics are kept.
package ingest

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/rs/zerolog/log"

	"kanta/internal/catalog"
	"kanta/internal/midi"
)

const (
	// maxMIDISize skips files too big to be a song (some are huge dumps).
	maxMIDISize = 4 << 20
	// minLyricLines drops files with only a few stray text events.
	minLyricLines = 4
	batchSize     = 500
)

// metadataFiles are the files worth keeping for song titles and artists: the
// dataset's, the ones `kanta freemidis` writes, then the admin panel's edits.
// They are applied in this order and later files win; the genre list only
// adds artists and genres.
var metadataFiles = []string{"genres_data", "karaoke_midis_data", "lyrics_midis", "kanta_songs", "kanta_admin"}

var hexName = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Stats counts what an import did.
type Stats struct {
	Files     int64 // MIDI files seen
	Imported  int64 // songs with lyrics stored
	NoLyrics  int64
	Broken    int64 // not parseable
	TooBig    int64
	Metadata  int64 // metadata files saved
	MetaRows  int64 // metadata rows applied to songs
	Started   time.Time
	lastPrint time.Time
}

// Importer writes songs to the media directory and the catalog.
type Importer struct {
	Store    catalog.Store
	MediaDir string
	Stats    Stats
	batch    []catalog.Song
}

// NewImporter creates an importer.
func NewImporter(store catalog.Store, mediaDir string) *Importer {
	return &Importer{Store: store, MediaDir: mediaDir, Stats: Stats{Started: time.Now()}}
}

// FromTarGz imports from a .tar.gz stream, such as the dataset archive piped from curl.
func (im *Importer) FromTarGz(ctx context.Context, r io.Reader) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("reading gzip: %w", err)
	}
	defer gz.Close()
	return im.FromTar(ctx, gz)
}

// FromTar imports from an uncompressed tar stream.
func (im *Importer) FromTar(ctx context.Context, r io.Reader) error {
	tr := tar.NewReader(r)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return fmt.Errorf("reading tar: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg {
			continue
		}
		if err := im.entry(ctx, hdr.Name, hdr.Size, tr); err != nil {
			return err
		}
	}
	return im.finish(ctx)
}

// FromDir imports from an extracted copy of the dataset, or any folder of MIDIs.
func (im *Importer) FromDir(ctx context.Context, dir string) error {
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		return im.entry(ctx, p, info.Size(), f)
	})
	if err != nil {
		return err
	}
	return im.finish(ctx)
}

func (im *Importer) entry(ctx context.Context, name string, size int64, r io.Reader) error {
	base := path.Base(filepath.ToSlash(name))
	ext := strings.ToLower(path.Ext(base))
	switch ext {
	case ".mid", ".midi", ".kar":
		im.Stats.Files++
		defer im.progress()
		if size > maxMIDISize {
			im.Stats.TooBig++
			return nil
		}
		data, err := io.ReadAll(io.LimitReader(r, maxMIDISize+1))
		if err != nil {
			return fmt.Errorf("reading %s: %w", name, err)
		}
		return im.midiFile(ctx, strings.TrimSuffix(base, path.Ext(base)), data)
	case ".jsonl", ".json":
		for _, m := range metadataFiles {
			if strings.Contains(base, m) {
				return im.saveMetadata(base, r)
			}
		}
	}
	return nil
}

// Errors of a MIDI file that can't become a song.
var (
	ErrTooBig   = errors.New("file too big to be a song")
	ErrNotMIDI  = errors.New("not a MIDI file")
	ErrNoLyrics = errors.New("no timed lyrics")
)

func (im *Importer) midiFile(ctx context.Context, stem string, data []byte) error {
	song, err := im.prepare(songHash(stem, data), data)
	switch {
	case errors.Is(err, ErrNotMIDI):
		im.Stats.Broken++
		return nil
	case errors.Is(err, ErrNoLyrics):
		im.Stats.NoLyrics++
		return nil
	case err != nil:
		return err
	}
	im.batch = append(im.batch, song)
	im.Stats.Imported++
	if len(im.batch) >= batchSize {
		return im.flush(ctx)
	}
	return nil
}

// songHash names a song. The dataset names files by their MD5; that name is
// kept so its metadata files can be matched. Other files get the MD5 of their
// content.
func songHash(stem string, data []byte) string {
	hash := strings.ToLower(stem)
	if !hexName.MatchString(hash) {
		sum := md5.Sum(data)
		hash = hex.EncodeToString(sum[:])
	}
	return hash
}

// prepare checks that a MIDI file has timed lyrics, writes its MIDI and
// lyrics files to the media directory and returns its song, not yet saved.
func (im *Importer) prepare(hash string, data []byte) (catalog.Song, error) {
	f, err := midi.Parse(data)
	if err != nil {
		return catalog.Song{}, ErrNotMIDI
	}
	lyrics, ok := midi.ExtractLyrics(f)
	if !ok || len(lyrics.Lines) < minLyricLines {
		return catalog.Song{}, ErrNoLyrics
	}

	lyricsJSON, err := json.Marshal(lyrics)
	if err != nil {
		return catalog.Song{}, err
	}
	if err := writeFile(filepath.Join(im.MediaDir, catalog.MIDIPath(hash)), data); err != nil {
		return catalog.Song{}, err
	}
	if err := writeFile(filepath.Join(im.MediaDir, catalog.LyricsPath(hash)), lyricsJSON); err != nil {
		return catalog.Song{}, err
	}

	title := cleanTitle(lyrics.Title)
	if title == "" {
		title = untitledTitle(hash)
	}
	return catalog.Song{
		Hash:         hash,
		Title:        truncate(title, 255),
		Artist:       truncate(cleanTitle(lyrics.Artist), 255),
		DurationMs:   lyrics.DurationMs,
		LyricsSource: lyrics.Source,
		LyricLines:   len(lyrics.Lines),
	}, nil
}

// Add imports one uploaded MIDI file and returns its song. A file already in
// the catalog is left as it is (its title may have been edited) and returned
// with existed set.
func (im *Importer) Add(ctx context.Context, name string, data []byte) (song catalog.Song, existed bool, err error) {
	if len(data) > maxMIDISize {
		return catalog.Song{}, false, ErrTooBig
	}
	base := path.Base(filepath.ToSlash(name))
	stem := strings.TrimSuffix(base, path.Ext(base))
	hash := songHash(stem, data)
	found, err := im.Store.ByHashes(ctx, []string{hash})
	if err != nil {
		return catalog.Song{}, false, err
	}
	if s, ok := found[hash]; ok {
		return s, true, nil
	}
	song, err = im.prepare(hash, data)
	if err != nil {
		return catalog.Song{}, false, err
	}
	if named := titleFromFileName(stem); named != "" && song.Title == untitledTitle(hash) {
		// The file has no title of its own; its name is the best there is.
		// It is recorded because a re-import only sees the file by its hash.
		song.Title = named
		if err := RecordEdit(im.MediaDir, Edit{MD5: hash, Title: named, Artist: song.Artist}); err != nil {
			return catalog.Song{}, false, fmt.Errorf("recording title: %w", err)
		}
	}
	if err := im.Store.Upsert(ctx, []catalog.Song{song}); err != nil {
		return catalog.Song{}, false, fmt.Errorf("saving song: %w", err)
	}
	// Read it back for its id.
	found, err = im.Store.ByHashes(ctx, []string{hash})
	if err != nil {
		return catalog.Song{}, false, err
	}
	return found[hash], false, nil
}

// titleFromFileName turns a file name like "2nd_Floor_-_Nina" into a title,
// or "" when the name is a hash or junk.
func titleFromFileName(stem string) string {
	if hexName.MatchString(strings.ToLower(stem)) {
		return ""
	}
	return truncate(cleanTitle(strings.ReplaceAll(stem, "_", " ")), 255)
}

// MaxFileSize is the largest MIDI file that can become a song.
const MaxFileSize = maxMIDISize

func (im *Importer) flush(ctx context.Context) error {
	if len(im.batch) == 0 {
		return nil
	}
	if err := im.Store.Upsert(ctx, im.batch); err != nil {
		return fmt.Errorf("saving songs: %w", err)
	}
	im.batch = im.batch[:0]
	return nil
}

func (im *Importer) progress() {
	if time.Since(im.Stats.lastPrint) < 10*time.Second {
		return
	}
	im.Stats.lastPrint = time.Now()
	log.Info().
		Int64("files", im.Stats.Files).
		Int64("imported", im.Stats.Imported).
		Dur("elapsed", time.Since(im.Stats.Started).Round(time.Second)).
		Msg("importing")
}

func (im *Importer) saveMetadata(base string, r io.Reader) error {
	p := filepath.Join(im.MediaDir, "meta", base)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, r); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	im.Stats.Metadata++
	log.Info().Str("file", base).Msg("saved dataset metadata")
	return os.Rename(tmp, p)
}

func (im *Importer) finish(ctx context.Context) error {
	if err := im.flush(ctx); err != nil {
		return err
	}
	// Metadata may come before or after the MIDIs in the archive, so it is
	// applied once everything is imported.
	return im.ApplyMetadata(ctx)
}

func writeFile(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// junkTitles are names that aren't a song's: track and placeholder names,
// credits, and file names of MIDIs and of keyboard accompaniment styles
// (Yamaha .STY, .S913, .prs).
var junkTitles = regexp.MustCompile(`(?i)^(track\s*\d*|words|lyrics?|untitled|melody|vocals?|voice|karaoke|sequence[d]?\s*by.*|copyright.*|\(c\).*|.*\.(mid|kar|sty|prs|s\d{3}))$`)

// cleanTitle returns a title fit to show, or "" when there's none: control
// characters are dropped, and text that couldn't be decoded (U+FFFD) or is a
// junk name doesn't count.
func cleanTitle(s string) string {
	if strings.ContainsRune(s, utf8.RuneError) {
		return ""
	}
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if junkTitles.MatchString(s) {
		return ""
	}
	return s
}

// untitledTitle names a song that has no title of its own.
func untitledTitle(hash string) string {
	return "Untitled " + hash[:8]
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
