package ingest

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"github.com/rs/zerolog/log"
)

// The dataset README doesn't document the fields of its JSONL files, so rows
// are read loosely: the song is found by any field holding an MD5 or a file
// path, and title, artist and genre by common field names. The import logs
// how many rows matched, which shows whether these guesses fit the real data.
var (
	idKeys     = []string{"md5", "md5_hash", "hash", "midi_md5", "file_md5", "midi_hash", "file", "file_name", "filename", "path", "midi_path", "midi_file"}
	titleKeys  = []string{"title", "song", "song_title", "song_name", "name", "track_title"}
	artistKeys = []string{"artist", "artist_name", "artists", "band", "performer", "singer"}
	genreKeys  = []string{"genre", "genres", "top_genre", "main_genre"}
)

// ApplyMetadata reads the saved metadata files and sets the title, artist
// and genre of the songs they describe, in the order of metadataFiles. Any of
// them wins over the karaoke file's own headers.
func (im *Importer) ApplyMetadata(ctx context.Context) error {
	for _, name := range metadataFiles {
		matches, err := filepath.Glob(filepath.Join(im.MediaDir, "meta", "*"+name+"*"))
		if err != nil {
			return err
		}
		for _, p := range matches {
			if strings.HasSuffix(p, ".tmp") {
				continue
			}
			if name == "kanta_admin" {
				if err := im.applyEdits(ctx, p); err != nil {
					return err
				}
				continue
			}
			if name == "genres_data" {
				done, err := im.applyGenres(ctx, p)
				if err != nil {
					return err
				}
				if done {
					continue
				}
			}
			if err := im.applyFile(ctx, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func (im *Importer) applyFile(ctx context.Context, p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()

	var rows, useful, matched, unknown int64
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		rows++
		var row map[string]any
		if err := json.Unmarshal(line, &row); err != nil {
			unknown++
			continue
		}
		hash := findHash(row)
		if hash == "" {
			unknown++
			continue
		}
		title := truncate(cleanTitle(firstString(row, titleKeys)), 255)
		artist := truncate(cleanTitle(firstString(row, artistKeys)), 255)
		genre := truncate(firstString(row, genreKeys), 64)
		if title == "" && artist == "" && genre == "" {
			continue
		}
		useful++
		ok, err := im.Store.UpdateMetadata(ctx, hash, title, artist, genre)
		if err != nil {
			return err
		}
		if ok {
			matched++
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	im.Stats.MetaRows += matched
	log.Info().
		Str("file", filepath.Base(p)).
		Int64("rows", rows).
		Int64("matched_songs", matched).
		Int64("rows_without_id", unknown).
		Msg("applied dataset metadata")
	if useful > 0 && matched == 0 {
		log.Warn().Str("file", filepath.Base(p)).Msg("no metadata rows matched a song: check the file's field names against internal/ingest/metadata.go")
	}
	return nil
}

func findHash(row map[string]any) string {
	for _, k := range idKeys {
		if s, ok := row[k].(string); ok {
			if h := hashFrom(s); h != "" {
				return h
			}
		}
	}
	// Fall back to any string value that looks like an MD5 or a MIDI path.
	for _, v := range row {
		if s, ok := v.(string); ok {
			if h := hashFrom(s); h != "" {
				return h
			}
		}
	}
	return ""
}

func hashFrom(s string) string {
	base := strings.ToLower(path.Base(filepath.ToSlash(strings.TrimSpace(s))))
	base = strings.TrimSuffix(base, path.Ext(base))
	if hexName.MatchString(base) {
		return base
	}
	return ""
}

func firstString(row map[string]any, keys []string) string {
	for _, k := range keys {
		switch v := row[k].(type) {
		case string:
			if s := strings.TrimSpace(v); s != "" {
				return s
			}
		case []any:
			var parts []string
			for _, item := range v {
				if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
					parts = append(parts, strings.TrimSpace(s))
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, ", ")
			}
		}
	}
	return ""
}

// genreEntry is one place an MD5 is listed in genres_data.
type genreEntry struct{ genre, artist, title string }

// genresBatch is how many songs are looked up at once.
const genresBatch = 1000

// applyGenres reads genres_data, which is one JSON document mapping genre to
// artist to title to the MD5s of that song's files. It returns false when the
// file has another layout, to be read as rows instead.
//
// The list links many files to the wrong song: checked against the songs'
// own titles, most of its entries name a different song. So it only adds an
// artist and a genre, and only to a song whose own title agrees with the
// listed one (see titlesAgree). The song keeps its own title, which is
// usually the better one ("That's All" over "_-_Thats_all_1"). Untitled
// songs can't be checked, so they get nothing, and an MD5 listed under
// different artists is skipped.
func (im *Importer) applyGenres(ctx context.Context, p string) (bool, error) {
	data, err := os.ReadFile(p)
	if err != nil {
		return false, err
	}
	var doc map[string]map[string]map[string][]string
	if err := json.Unmarshal(data, &doc); err != nil {
		return false, nil
	}
	byHash := map[string][]genreEntry{}
	for genre, artists := range doc {
		for artist, titles := range artists {
			for title, hashes := range titles {
				for _, h := range hashes {
					if h = hashFrom(h); h != "" {
						byHash[h] = append(byHash[h], genreEntry{genre, artist, title})
					}
				}
			}
		}
	}

	picked := map[string]genreEntry{}
	var conflicting, otherSong, untitled, matched int64
	for h, entries := range byHash {
		if e, ok := pickGenre(entries); ok {
			picked[h] = e
		} else {
			conflicting++
		}
	}
	hashes := make([]string, 0, len(picked))
	for h := range picked {
		hashes = append(hashes, h)
	}
	sort.Strings(hashes)
	for start := 0; start < len(hashes); start += genresBatch {
		if err := ctx.Err(); err != nil {
			return true, err
		}
		batch := hashes[start:min(start+genresBatch, len(hashes))]
		songs, err := im.Store.ByHashes(ctx, batch)
		if err != nil {
			return true, err
		}
		for _, h := range batch {
			song, ok := songs[h]
			if !ok {
				continue
			}
			e := picked[h]
			switch {
			case song.Title == "" || song.Title == untitledTitle(h):
				untitled++
				continue
			case !titlesAgree(song.Title, cleanTitle(e.title)):
				otherSong++
				continue
			}
			ok, err := im.Store.UpdateMetadata(ctx, h, "", truncate(cleanTitle(e.artist), 255), truncate(strings.TrimSpace(e.genre), 64))
			if err != nil {
				return true, err
			}
			if ok {
				matched++
			}
		}
	}
	im.Stats.MetaRows += matched
	log.Info().
		Str("file", filepath.Base(p)).
		Int("md5s", len(byHash)).
		Int64("matched_songs", matched).
		Int64("skipped_conflicting", conflicting).
		Int64("skipped_other_song", otherSong).
		Int64("skipped_untitled", untitled).
		Msg("applied dataset metadata")
	return true, nil
}

// pickGenre returns the entry to use for an MD5, or false when its entries
// name different artists. Of several titles the shortest is checked ("Nelson
// Mandela" over "Nelson Mandela (2002 Digital Remaster)"); ties go
// alphabetically, so the choice doesn't depend on map order.
func pickGenre(entries []genreEntry) (genreEntry, bool) {
	best := entries[0]
	for _, e := range entries[1:] {
		if !strings.EqualFold(strings.TrimSpace(e.artist), strings.TrimSpace(best.artist)) {
			return genreEntry{}, false
		}
		if len(e.title) < len(best.title) ||
			(len(e.title) == len(best.title) && (e.title < best.title || (e.title == best.title && e.genre < best.genre))) {
			best = e
		}
	}
	return best, true
}

// titlesAgree reports whether a song's own title and a listed one name the
// same song: one holds the other once case, spaces and punctuation are
// ignored, as with "SHIPWREC" and "Shipwrecked (2007 Digital Remaster)".
// Titles under four letters are too short to tell.
func titlesAgree(own, listed string) bool {
	a, b := titleKey(own), titleKey(listed)
	if len([]rune(a)) < 4 || len([]rune(b)) < 4 {
		return false
	}
	return strings.Contains(a, b) || strings.Contains(b, a)
}

func titleKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}
