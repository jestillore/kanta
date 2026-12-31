package freemidis

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func zipOf(t *testing.T, name string, data []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	f, err := w.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeSite serves a page the way freemidis.net does: a song list, a page per
// song, and downloads that need the song page as referer.
type fakeSite struct {
	mu       sync.Mutex
	files    map[string][]byte // slug -> download body; missing = 404
	busy     int               // answer this many 429s first
	requests int
}

func (s *fakeSite) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.requests++
		if s.busy > 0 {
			s.busy--
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		switch {
		case r.URL.Path == "/Pilipino_Music/":
			fmt.Fprint(w, `<ul id='categorylist'><li><a href="/Abba/">Abba</a></li></ul><ul id='midilist'>`)
			for _, slug := range []string{"2nd_Floor_-_Nina", "All_I_Need_-_Jay_-_R", "Gone_-_Nobody", "Odd_-_Rar"} {
				fmt.Fprintf(w, `<li><a href='/Pilipino_Music/%s/'>%s</a></li>`, slug, strings.ToUpper(strings.ReplaceAll(slug, "_", " ")))
			}
			fmt.Fprint(w, `</ul>`)
		case strings.HasPrefix(r.URL.Path, "/Pilipino_Music/"):
			slug := strings.Trim(strings.TrimPrefix(r.URL.Path, "/Pilipino_Music/"), "/")
			fmt.Fprintf(w, `<span class='midi-dl'><a href='/midi/Pilipino_Music/%s.rar'>Download</a></span>`, slug)
		case strings.HasPrefix(r.URL.Path, "/midi/Pilipino_Music/"):
			slug := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/midi/Pilipino_Music/"), ".rar")
			if r.Referer() != "http://"+r.Host+"/Pilipino_Music/"+slug+"/" {
				http.Redirect(w, r, "/", http.StatusFound)
				return
			}
			body, ok := s.files[slug]
			if !ok {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write(body)
		default:
			http.NotFound(w, r)
		}
	})
}

func newDownloader(url string) *Downloader {
	d := New()
	d.BaseURL = url
	d.Sleep = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	return d
}

func readRows(t *testing.T, p string) []Row {
	t.Helper()
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var rows []Row
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var r Row
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, r)
	}
	return rows
}

func TestRunDownloadsAPageAndResumes(t *testing.T) {
	kar := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60 a karaoke song")
	site := &fakeSite{
		files: map[string][]byte{
			"2nd_Floor_-_Nina":     zipOf(t, "2nd Floor - Nina.mid", kar),
			"All_I_Need_-_Jay_-_R": zipOf(t, "All I Need - Jay - R.kar", kar[:len(kar)-1]),
			"Odd_-_Rar":            []byte("Rar!\x1a\x07\x00"),
		},
		busy: 2,
	}
	srv := httptest.NewServer(site.handler(t))
	defer srv.Close()
	dir := t.TempDir()

	st, err := newDownloader(srv.URL).Run(context.Background(), "Pilipino_Music", dir)
	if err != nil {
		t.Fatal(err)
	}
	if st != (Stats{Listed: 4, Downloaded: 2, Failed: 2}) {
		t.Fatalf("stats = %+v", st)
	}
	out := filepath.Join(dir, "Pilipino_Music")
	got, err := os.ReadFile(filepath.Join(out, "2nd_Floor_-_Nina.mid"))
	if err != nil || !bytes.Equal(got, kar) {
		t.Fatalf("MIDI not saved as is: %v", err)
	}
	if _, err := os.Stat(filepath.Join(out, "All_I_Need_-_Jay_-_R.kar")); err != nil {
		t.Fatal(err)
	}

	rows := readRows(t, filepath.Join(out, "kanta_songs_freemidis_Pilipino_Music.jsonl"))
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	r := rows[1]
	if r.Title != "All I Need" || r.Artist != "Jay-R" || r.Genre != "Pilipino Music" ||
		r.File != "All_I_Need_-_Jay_-_R.kar" || r.Source != srv.URL+"/Pilipino_Music/All_I_Need_-_Jay_-_R/" || len(r.MD5) != 32 {
		t.Fatalf("row = %+v", r)
	}

	// A rerun downloads only what's missing: the deleted file, not the rest.
	if err := os.Remove(filepath.Join(out, "2nd_Floor_-_Nina.mid")); err != nil {
		t.Fatal(err)
	}
	site.requests = 0
	st, err = newDownloader(srv.URL).Run(context.Background(), "Pilipino_Music", dir)
	if err != nil {
		t.Fatal(err)
	}
	if st != (Stats{Listed: 4, Downloaded: 1, Skipped: 1, Failed: 2}) {
		t.Fatalf("rerun stats = %+v", st)
	}
	// List, then two requests for each of the 3 songs not yet there.
	if site.requests != 7 {
		t.Fatalf("rerun made %d requests", site.requests)
	}
}

func TestRunStopsWhenTheSiteStaysBusy(t *testing.T) {
	site := &fakeSite{busy: 1000}
	srv := httptest.NewServer(site.handler(t))
	defer srv.Close()
	d := newDownloader(srv.URL)
	d.Retries = 3
	var waits []time.Duration
	d.Sleep = func(_ context.Context, w time.Duration) error { waits = append(waits, w); return nil }
	d.Backoff, d.MaxBackoff, d.Delay = time.Minute, 3*time.Minute, time.Second

	_, err := d.Run(context.Background(), "Pilipino_Music", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "giving up after 4 tries") {
		t.Fatalf("err = %v", err)
	}
	want := []time.Duration{time.Second, time.Minute, time.Second, 2 * time.Minute, time.Second, 3 * time.Minute, time.Second}
	if fmt.Sprint(waits) != fmt.Sprint(want) {
		t.Fatalf("waits = %v, want %v", waits, want)
	}
}

func TestRunRejectsBadPages(t *testing.T) {
	d := newDownloader("http://127.0.0.1:1")
	for _, page := range []string{"", "../etc", "a/b", "x y"} {
		if _, err := d.Run(context.Background(), page, t.TempDir()); err == nil {
			t.Errorf("page %q accepted", page)
		}
	}
}

func TestRunFailsOnAnEmptyPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, "<html>home page</html>")
	}))
	defer srv.Close()
	_, err := newDownloader(srv.URL).Run(context.Background(), "No_Such_Page", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "no songs found") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunStopsOnAHotlinkRedirect(t *testing.T) {
	site := &fakeSite{files: map[string][]byte{}}
	srv := httptest.NewServer(site.handler(t))
	defer srv.Close()
	d := newDownloader(srv.URL)
	_, err := d.get(context.Background(), srv.URL+"/midi/Pilipino_Music/2nd_Floor_-_Nina.rar", "")
	if err == nil || !strings.Contains(err.Error(), "302") || errors.Is(err, ErrPermanent) {
		t.Fatalf("err = %v", err)
	}
}

func TestUnpack(t *testing.T) {
	mid := []byte("MThd\x00\x00\x00\x06\x00\x00\x00\x01\x00\x60")
	cases := []struct {
		name     string
		data     []byte
		wantName string
		wantErr  bool
	}{
		{"zip", zipOf(t, "Song - Artist.mid", mid), "Song - Artist.mid", false},
		{"zip with kar", zipOf(t, "dir/Song.KAR", mid), "dir/Song.KAR", false},
		{"bare midi", mid, "song.mid", false},
		{"rar", []byte("Rar!\x1a\x07\x01\x00"), "", true},
		{"html", []byte("<html>"), "", true},
		{"zip without midi", zipOf(t, "readme.txt", []byte("hi")), "", true},
		{"broken zip", []byte("PK\x03\x04broken"), "", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name, data, err := Unpack(c.data)
			if c.wantErr {
				if !errors.Is(err, ErrPermanent) {
					t.Fatalf("err = %v, want ErrPermanent", err)
				}
				return
			}
			if err != nil || name != c.wantName || !bytes.Equal(data, mid) {
				t.Fatalf("got %q %v", name, err)
			}
		})
	}
}

func TestSplitName(t *testing.T) {
	cases := []struct{ in, title, artist string }{
		{"2nd Floor - Nina", "2nd Floor", "Nina"},
		{"Ako Ay Masaya", "Ako Ay Masaya", ""},
		{"All I Need - Jay - R", "All I Need", "Jay-R"},
		{"Ang Iyong Pag - Ibig - Jj Ramos And Aileen Elarco", "Ang Iyong Pag-Ibig", "Jj Ramos And Aileen Elarco"},
		{"Ang Pag - I - Big Mo - Malayang Pilipino Music", "Ang Pag-I-Big Mo", "Malayang Pilipino Music"},
		{"Bagong Pag - Asa - Gene Lumba", "Bagong Pag-Asa", "Gene Lumba"},
		{"  Spaced   Out  -  Band ", "Spaced Out", "Band"},
		{"X - Y", "X", "Y"},
	}
	for _, c := range cases {
		title, artist := SplitName(c.in)
		if title != c.title || artist != c.artist {
			t.Errorf("SplitName(%q) = %q, %q; want %q, %q", c.in, title, artist, c.title, c.artist)
		}
	}
}
