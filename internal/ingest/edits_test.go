package ingest

import (
	"context"
	"crypto/md5"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"kanta/internal/catalog"
)

func TestAddImportsOneUploadedFile(t *testing.T) {
	ctx := context.Background()
	store := catalog.NewMemStore()
	media := t.TempDir()
	im := NewImporter(store, media)
	kar := SampleKAR(samples[0])

	song, existed, err := im.Add(ctx, "My Song.kar", kar)
	if err != nil || existed {
		t.Fatalf("Add = %+v, %v, %v", song, existed, err)
	}
	sum := md5.Sum(kar)
	if song.ID == 0 || song.Hash != hex.EncodeToString(sum[:]) || song.Title != samples[0].title {
		t.Errorf("song = %+v", song)
	}
	for _, rel := range []string{catalog.MIDIPath(song.Hash), catalog.LyricsPath(song.Hash)} {
		if _, err := os.Stat(filepath.Join(media, rel)); err != nil {
			t.Errorf("%s: %v", rel, err)
		}
	}

	// Uploading it again keeps the song as it is, edited title included.
	if _, err := store.SetMetadata(ctx, song.Hash, "Edited", "", ""); err != nil {
		t.Fatal(err)
	}
	again, existed, err := im.Add(ctx, "copy.mid", kar)
	if err != nil || !existed || again.ID != song.ID || again.Title != "Edited" {
		t.Errorf("second Add = %+v, %v, %v", again, existed, err)
	}
}

func TestAddRejectsFilesThatArentSongs(t *testing.T) {
	im := NewImporter(catalog.NewMemStore(), t.TempDir())
	tests := []struct {
		name string
		data []byte
		want error
	}{
		{"not midi", []byte("hello"), ErrNotMIDI},
		{"no lyrics", plainMIDI(), ErrNoLyrics},
		{"too big", make([]byte, MaxFileSize+1), ErrTooBig},
	}
	for _, tt := range tests {
		if _, _, err := im.Add(context.Background(), "x.mid", tt.data); !errors.Is(err, tt.want) {
			t.Errorf("%s: err = %v, want %v", tt.name, err, tt.want)
		}
	}
	if n, _ := im.Store.Count(context.Background()); n != 0 {
		t.Errorf("%d songs stored", n)
	}
}

// Edits made in the admin panel are replayed by an import, so a re-import
// on another machine keeps edited titles and doesn't bring deleted songs back.
func TestImportReplaysAdminEdits(t *testing.T) {
	ctx := context.Background()
	keep, gone := SampleKAR(samples[0]), SampleKAR(samples[1])
	sum := func(b []byte) string { s := md5.Sum(b); return hex.EncodeToString(s[:]) }
	dir := t.TempDir()
	for name, data := range map[string][]byte{"keep.kar": keep, "gone.kar": gone} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	media := t.TempDir()
	for _, e := range []Edit{
		{MD5: sum(keep), Title: "First try", Artist: "Someone"},
		{MD5: sum(keep), Title: "Fixed title"}, // the later edit wins, artist cleared
		{MD5: sum(gone), Deleted: true},
	} {
		if err := RecordEdit(media, e); err != nil {
			t.Fatal(err)
		}
	}

	store := catalog.NewMemStore()
	if err := NewImporter(store, media).FromDir(ctx, dir); err != nil {
		t.Fatal(err)
	}
	songs, _ := store.Search(ctx, "", 10, 0)
	if len(songs) != 1 || songs[0].Title != "Fixed title" || songs[0].Artist != "" {
		t.Fatalf("songs = %+v", songs)
	}
	if _, err := os.Stat(filepath.Join(media, catalog.MIDIPath(sum(gone)))); !os.IsNotExist(err) {
		t.Errorf("deleted song's MIDI is still there: %v", err)
	}
}

// Files from sites like freemidis.net carry no title of their own; their
// name is the only one they have, so an upload uses it, and records it so a
// re-import (which only sees files named by hash) keeps it.
func TestAddNamesUntitledSongsAfterTheirFile(t *testing.T) {
	ctx := context.Background()
	untitled := sample{title: "", bpm: samples[0].bpm, lines: samples[0].lines}
	media := t.TempDir()
	store := catalog.NewMemStore()
	im := NewImporter(store, media)

	song, _, err := im.Add(ctx, "2nd_Floor_-_Nina.mid", SampleKAR(untitled))
	if err != nil {
		t.Fatal(err)
	}
	if song.Title != "2nd Floor - Nina" {
		t.Errorf("title = %q, want the file name", song.Title)
	}

	// The re-import sees media/midi/<hash>.mid and must still find the name.
	reimported := catalog.NewMemStore()
	if err := NewImporter(reimported, media).FromDir(ctx, filepath.Join(media, "midi")); err != nil {
		t.Fatal(err)
	}
	songs, _ := reimported.Search(ctx, "", 10, 0)
	if len(songs) != 1 || songs[0].Title != "2nd Floor - Nina" {
		t.Errorf("after re-import: %+v", songs)
	}

	// A file named by its hash has no name worth showing.
	other := sample{title: "", bpm: 120, lines: samples[1].lines}
	song, _, err = im.Add(ctx, "0123456789abcdef0123456789abcdef.mid", SampleKAR(other))
	if err != nil {
		t.Fatal(err)
	}
	if song.Title != "Untitled 01234567" {
		t.Errorf("hash-named file got title %q", song.Title)
	}
}
