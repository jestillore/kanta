package api

import (
	"bytes"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"kanta/internal/admin"
	"kanta/internal/catalog"
	"kanta/internal/ingest"
	"kanta/internal/realtime"
	"kanta/internal/session"
)

const adminPassword = "correct horse battery staple"

type adminServer struct {
	*httptest.Server
	client *http.Client
	media  string
}

func newAdminServer(t *testing.T, enabled bool) *adminServer {
	t.Helper()
	media := t.TempDir()
	songs := catalog.NewMemStore()
	cat := catalog.NewService(songs, media, "/nonexistent.sf2")
	svc := session.NewService(session.NewMemStore(), cat, realtime.NewMemHub(), "")
	deps := Deps{Catalog: cat, Sessions: session.NewHandlers(svc, nil), Web: fstest.MapFS{"index.html": {Data: []byte("app")}}}
	if enabled {
		deps.Admin = admin.NewHandlers(admin.NewService(songs, media, adminPassword), false)
	}
	engine, err := NewEngine(deps)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &adminServer{Server: srv, client: &http.Client{Jar: jar}, media: media}
}

// call sends a request the way the admin page does, and decodes JSON answers into out.
func (s *adminServer) call(t *testing.T, method, path string, body io.Reader, contentType string, out any) int {
	t.Helper()
	req, _ := http.NewRequest(method, s.URL+path, body)
	req.Header.Set("X-Kanta-Admin", "1")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func (s *adminServer) json(t *testing.T, method, path string, body, out any) int {
	b, _ := json.Marshal(body)
	return s.call(t, method, path, bytes.NewReader(b), "application/json", out)
}

func (s *adminServer) upload(t *testing.T, name string, data []byte, out any) int {
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", name)
	_, _ = fw.Write(data)
	_ = mw.Close()
	return s.call(t, http.MethodPost, "/api/admin/songs", &buf, mw.FormDataContentType(), out)
}

func TestAdminIsOffWithoutPassword(t *testing.T) {
	s := newAdminServer(t, false)
	if code := s.call(t, http.MethodGet, "/api/admin/me", nil, "", nil); code != http.StatusNotFound {
		t.Errorf("GET /api/admin/me = %d, want 404", code)
	}
}

func TestAdminNeedsSignIn(t *testing.T) {
	s := newAdminServer(t, true)
	if code := s.call(t, http.MethodGet, "/api/admin/me", nil, "", nil); code != http.StatusUnauthorized {
		t.Errorf("me before sign-in = %d, want 401", code)
	}
	if code := s.upload(t, "a.kar", ingest.SampleFile(0), nil); code != http.StatusUnauthorized {
		t.Errorf("upload before sign-in = %d, want 401", code)
	}
	if code := s.json(t, http.MethodPost, "/api/admin/login", map[string]string{"password": "guess"}, nil); code != http.StatusUnauthorized {
		t.Errorf("wrong password = %d, want 401", code)
	}
	if code := s.json(t, http.MethodPost, "/api/admin/login", map[string]string{"password": adminPassword}, nil); code != http.StatusNoContent {
		t.Fatalf("sign-in = %d, want 204", code)
	}
	if code := s.call(t, http.MethodGet, "/api/admin/me", nil, "", nil); code != http.StatusNoContent {
		t.Errorf("me after sign-in = %d, want 204", code)
	}
	if code := s.call(t, http.MethodPost, "/api/admin/logout", nil, "", nil); code != http.StatusNoContent {
		t.Errorf("sign-out = %d", code)
	}
	if code := s.call(t, http.MethodGet, "/api/admin/me", nil, "", nil); code != http.StatusUnauthorized {
		t.Errorf("me after sign-out = %d, want 401", code)
	}
}

// A page on another site can post a form to the admin API with the admin's
// cookie, but it can't add a custom header, so changes without it are refused.
func TestAdminRefusesChangesWithoutItsHeader(t *testing.T) {
	s := newAdminServer(t, true)
	s.json(t, http.MethodPost, "/api/admin/login", map[string]string{"password": adminPassword}, nil)
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	fw, _ := mw.CreateFormFile("file", "a.kar")
	_, _ = fw.Write(ingest.SampleFile(0))
	_ = mw.Close()
	req, _ := http.NewRequest(http.MethodPost, s.URL+"/api/admin/songs", &buf)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	res, err := s.client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("upload without header = %d, want 403", res.StatusCode)
	}
}

func TestAdminUploadsEditsAndDeletesSongs(t *testing.T) {
	s := newAdminServer(t, true)
	s.json(t, http.MethodPost, "/api/admin/login", map[string]string{"password": adminPassword}, nil)
	kar := ingest.SampleFile(0)

	var up admin.Upload
	if code := s.upload(t, "song.kar", kar, &up); code != http.StatusCreated || up.Existed || up.Song.ID == 0 {
		t.Fatalf("upload = %d, %+v", code, up)
	}
	if code := s.upload(t, "again.kar", kar, &up); code != http.StatusOK || !up.Existed {
		t.Errorf("second upload = %d, %+v", code, up)
	}
	var fail struct{ Error string }
	if code := s.upload(t, "notes.txt", []byte("not a midi"), &fail); code != http.StatusBadRequest || !strings.Contains(fail.Error, "MIDI") {
		t.Errorf("text upload = %d, %q", code, fail.Error)
	}
	if code := s.upload(t, "big.mid", make([]byte, ingest.MaxFileSize+128<<10), nil); code != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized upload = %d, want 413", code)
	}

	id := up.Song.ID
	path := "/api/admin/songs/" + strconv.FormatUint(id, 10)
	var song catalog.Song
	if code := s.json(t, http.MethodPatch, path, admin.Metadata{Title: "  New\ttitle ", Artist: "", Genre: "OPM"}, &song); code != http.StatusOK {
		t.Fatalf("edit = %d", code)
	}
	if song.Title != "New title" || song.Artist != "" || song.Genre != "OPM" {
		t.Errorf("edited song = %+v", song)
	}
	if code := s.json(t, http.MethodPatch, path, admin.Metadata{Title: " "}, nil); code != http.StatusBadRequest {
		t.Errorf("edit without title = %d, want 400", code)
	}
	var found catalog.SearchResult
	s.call(t, http.MethodGet, "/api/songs?q=new+title", nil, "", &found)
	if len(found.Songs) != 1 || found.Songs[0].ID != id {
		t.Errorf("search after edit = %+v", found)
	}

	if code := s.call(t, http.MethodDelete, path, nil, "", nil); code != http.StatusNoContent {
		t.Fatalf("delete = %d", code)
	}
	if code := s.call(t, http.MethodGet, "/api/songs/"+strconv.FormatUint(id, 10), nil, "", nil); code != http.StatusNotFound {
		t.Errorf("song after delete = %d, want 404", code)
	}
	if code := s.call(t, http.MethodDelete, path, nil, "", nil); code != http.StatusNotFound {
		t.Errorf("second delete = %d, want 404", code)
	}
	if _, err := os.Stat(filepath.Join(s.media, catalog.MIDIPath(up.Song.Hash))); !os.IsNotExist(err) {
		t.Errorf("MIDI file still there: %v", err)
	}
	edits, _ := os.ReadFile(filepath.Join(s.media, "meta", ingest.EditsFile))
	if lines := strings.Count(string(edits), "\n"); lines != 2 {
		t.Errorf("edits file has %d lines, want 2 (edit, delete):\n%s", lines, edits)
	}
}
