package ingest

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"strings"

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

// ApplyMetadata reads the saved dataset metadata files and sets the title,
// artist and genre of the songs they describe. Lyrics files come last so
// their titles win over the karaoke file's own headers.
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

	var rows, matched, unknown int64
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
	if rows > 0 && matched == 0 {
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
