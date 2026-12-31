package ingest

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/rs/zerolog/log"

	"kanta/internal/catalog"
)

// EditsFile is where the admin panel records its edits, in the media
// directory's meta folder. Imports replay it after everything else, so
// edited titles and deleted songs stay that way after a re-import.
const EditsFile = "kanta_admin_edits.jsonl"

// Edit is one change made in the admin panel: new metadata for a song, or
// its removal.
type Edit struct {
	MD5     string `json:"md5"`
	Title   string `json:"title,omitempty"`
	Artist  string `json:"artist,omitempty"`
	Genre   string `json:"genre,omitempty"`
	Deleted bool   `json:"deleted,omitempty"`
}

var editsMu sync.Mutex

// RecordEdit appends an edit to the media directory's edits file.
func RecordEdit(mediaDir string, e Edit) error {
	line, err := json.Marshal(e)
	if err != nil {
		return err
	}
	p := filepath.Join(mediaDir, "meta", EditsFile)
	editsMu.Lock()
	defer editsMu.Unlock()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(line, '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// RemoveFiles deletes a song's MIDI and lyrics files. Files already gone are fine.
func RemoveFiles(mediaDir, hash string) error {
	var errs []error
	for _, rel := range []string{catalog.MIDIPath(hash), catalog.LyricsPath(hash)} {
		if err := os.Remove(filepath.Join(mediaDir, rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// applyEdits replays the admin panel's edits, in the order they were made.
// Each one sets the song's metadata exactly, so a cleared artist stays clear.
func (im *Importer) applyEdits(ctx context.Context, p string) error {
	f, err := os.Open(p)
	if err != nil {
		return err
	}
	defer f.Close()

	var edited, deleted int64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		var e Edit
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil || !hexName.MatchString(e.MD5) {
			continue
		}
		if e.Deleted {
			if _, err := im.Store.Delete(ctx, e.MD5); err != nil {
				return err
			}
			if err := RemoveFiles(im.MediaDir, e.MD5); err != nil {
				return err
			}
			deleted++
			continue
		}
		if e.Title == "" {
			continue
		}
		ok, err := im.Store.SetMetadata(ctx, e.MD5, e.Title, e.Artist, e.Genre)
		if err != nil {
			return err
		}
		if ok {
			edited++
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	log.Info().Int64("edited", edited).Int64("deleted", deleted).Msg("applied admin edits")
	return nil
}
