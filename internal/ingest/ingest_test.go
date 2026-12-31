package ingest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"kanta/internal/catalog"
	"kanta/internal/midi"
)

func buildTarGz(t *testing.T, files map[string][]byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, data := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func plainMIDI() []byte {
	w := midi.NewWriter(480)
	tr := w.Track()
	tr.Note(0, 480, 0, 60, 100)
	w.Add(tr)
	return w.Bytes()
}

func TestImportFromTarGzKeepsOnlyKaraokeFiles(t *testing.T) {
	const karHash = "0123456789abcdef0123456789abcdef"
	const otherHash = "fedcba9876543210fedcba9876543210"
	meta := `{"md5": "` + karHash + `", "title": "Twinkle Star", "artist": "Mozart"}
{"md5": "ffffffffffffffffffffffffffffffff", "title": "Not imported"}
not json
`
	archive := buildTarGz(t, map[string][]byte{
		"Galaxy/MIDIs/0/" + karHash + ".mid":      SampleKAR(samples[0]),
		"Galaxy/MIDIs/f/" + otherHash + ".mid":    plainMIDI(),
		"Galaxy/MIDIs/f/broken.mid":               []byte("not a midi"),
		"Galaxy/Karaoke/karaoke_midis_data.jsonl": []byte(meta),
		"Galaxy/README.md":                        []byte("ignored"),
	})

	store := catalog.NewMemStore()
	media := t.TempDir()
	im := NewImporter(store, media)
	if err := im.FromTarGz(context.Background(), bytes.NewReader(archive)); err != nil {
		t.Fatal(err)
	}

	if im.Stats.Files != 3 || im.Stats.Imported != 1 || im.Stats.NoLyrics != 1 || im.Stats.Broken != 1 {
		t.Errorf("stats = %+v", im.Stats)
	}
	if im.Stats.MetaRows != 1 {
		t.Errorf("metadata rows applied = %d, want 1", im.Stats.MetaRows)
	}

	songs, _ := store.Search(context.Background(), "", 10, 0)
	if len(songs) != 1 {
		t.Fatalf("songs = %+v", songs)
	}
	song := songs[0]
	if song.Hash != karHash || song.Title != "Twinkle Star" || song.Artist != "Mozart" || song.LyricsSource != "kar" {
		t.Errorf("song = %+v", song)
	}

	if _, err := os.Stat(filepath.Join(media, catalog.MIDIPath(karHash))); err != nil {
		t.Errorf("MIDI file not stored: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(media, catalog.LyricsPath(karHash)))
	if err != nil {
		t.Fatal(err)
	}
	var lyrics midi.Lyrics
	if err := json.Unmarshal(raw, &lyrics); err != nil {
		t.Fatal(err)
	}
	if len(lyrics.Lines) != 6 {
		t.Errorf("lyric lines = %d, want 6", len(lyrics.Lines))
	}
}

// A folder from `kanta freemidis`: MIDIs named after the song, whose titles
// come from the kanta_songs file, matched by content MD5.
func TestImportFromDirAppliesKantaSongsMetadata(t *testing.T) {
	kar := SampleKAR(samples[0])
	sum := md5.Sum(kar)
	dir := filepath.Join(t.TempDir(), "Pilipino_Music")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"2nd_Floor_-_Nina.mid": string(kar),
		"kanta_songs_freemidis_Pilipino_Music.jsonl": `{"md5":"` + hex.EncodeToString(sum[:]) +
			`","title":"2nd Floor","artist":"Nina","genre":"Pilipino Music","slug":"2nd_Floor_-_Nina","file":"2nd_Floor_-_Nina.mid"}` + "\n",
		"download.done": "",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	store := catalog.NewMemStore()
	im := NewImporter(store, t.TempDir())
	if err := im.FromDir(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	songs, _ := store.Search(context.Background(), "", 10, 0)
	if len(songs) != 1 || im.Stats.MetaRows != 1 {
		t.Fatalf("songs = %+v, stats = %+v", songs, im.Stats)
	}
	if s := songs[0]; s.Title != "2nd Floor" || s.Artist != "Nina" || s.Genre != "Pilipino Music" {
		t.Errorf("song = %+v", s)
	}
}

func TestSamplesImport(t *testing.T) {
	store := catalog.NewMemStore()
	im := NewImporter(store, t.TempDir())
	if err := im.Samples(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n, _ := store.Count(context.Background()); n != int64(len(samples)) {
		t.Errorf("imported %d songs, want %d (stats %+v)", n, len(samples), im.Stats)
	}
	songs, _ := store.Search(context.Background(), "row boat", 10, 0)
	if len(songs) != 1 || songs[0].Artist != "Traditional" {
		t.Errorf("search for row boat = %+v", songs)
	}
}

func TestCleanTitle(t *testing.T) {
	tests := map[string]string{
		"  My   Song ":      "My Song",
		"Track 1":           "",
		"Words":             "",
		"song.kar":          "",
		"Copyright 1999":    "",
		"Bohemian Rhapsody": "Bohemian Rhapsody",
	}
	for in, want := range tests {
		if got := cleanTitle(in); got != want {
			t.Errorf("cleanTitle(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestFindHash(t *testing.T) {
	tests := []struct {
		row  map[string]any
		want string
	}{
		{map[string]any{"md5": "0123456789ABCDEF0123456789ABCDEF"}, "0123456789abcdef0123456789abcdef"},
		{map[string]any{"path": "MIDIs/0/0123456789abcdef0123456789abcdef.mid"}, "0123456789abcdef0123456789abcdef"},
		{map[string]any{"whatever": "0123456789abcdef0123456789abcdef.kar"}, "0123456789abcdef0123456789abcdef"},
		{map[string]any{"title": "no id"}, ""},
	}
	for _, tt := range tests {
		if got := findHash(tt.row); got != tt.want {
			t.Errorf("findHash(%v) = %q, want %q", tt.row, got, tt.want)
		}
	}
}
