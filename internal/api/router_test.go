package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"kanta/internal/catalog"
	"kanta/internal/realtime"
	"kanta/internal/session"
)

const clientID = "test-client-id-123456"

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	songs := catalog.NewMemStore()
	if err := songs.Upsert(context.Background(), []catalog.Song{
		{Hash: "a", Title: "Bohemian Rhapsody", Artist: "Queen"},
		{Hash: "b", Title: "Dancing Queen", Artist: "ABBA"},
		{Hash: "c", Title: "Hey Jude", Artist: "The Beatles"},
	}); err != nil {
		t.Fatal(err)
	}
	cat := catalog.NewService(songs, t.TempDir(), "/nonexistent.sf2")
	svc := session.NewService(session.NewMemStore(), cat, realtime.NewMemHub(), "")
	engine, err := NewEngine(Deps{
		Catalog:  cat,
		Sessions: session.NewHandlers(svc, nil),
		Web: fstest.MapFS{
			"index.html":    {Data: []byte("<html>app</html>")},
			"assets/app.js": {Data: []byte("console.log(1)")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(engine)
	t.Cleanup(srv.Close)
	return srv
}

func do(t *testing.T, srv *httptest.Server, method, path string, body any, headers map[string]string, out any) int {
	t.Helper()
	var r *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	} else {
		r = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if out != nil {
		_ = json.NewDecoder(resp.Body).Decode(out)
	}
	return resp.StatusCode
}

func createSession(t *testing.T, srv *httptest.Server) session.Created {
	t.Helper()
	var created session.Created
	if code := do(t, srv, "POST", "/api/sessions", nil, nil, &created); code != http.StatusCreated {
		t.Fatalf("create session: status %d", code)
	}
	return created
}

func TestSearchSongs(t *testing.T) {
	srv := newServer(t)
	tests := []struct {
		q    string
		want []string
	}{
		{"queen", []string{"Bohemian Rhapsody", "Dancing Queen"}},
		{"QUEEN dancing", []string{"Dancing Queen"}},
		{"beatles", []string{"Hey Jude"}},
		{"+queen* (", []string{"Bohemian Rhapsody", "Dancing Queen"}},
		{"nothing matches", nil},
	}
	for _, tt := range tests {
		var res catalog.SearchResult
		if code := do(t, srv, "GET", "/api/songs?q="+strings.ReplaceAll(tt.q, " ", "+"), nil, nil, &res); code != 200 {
			t.Fatalf("search %q: status %d", tt.q, code)
		}
		var got []string
		for _, s := range res.Songs {
			got = append(got, s.Title)
		}
		if strings.Join(got, "|") != strings.Join(tt.want, "|") {
			t.Errorf("search %q = %v, want %v", tt.q, got, tt.want)
		}
	}
}

func TestQueueFlowOverHTTP(t *testing.T) {
	srv := newServer(t)
	created := createSession(t, srv)
	base := "/api/sessions/" + strings.ToLower(created.Code) // codes are case-insensitive

	var added struct {
		State   session.State `json:"state"`
		EntryID uint64        `json:"entryId"`
	}
	code := do(t, srv, "POST", base+"/queue", map[string]any{"songId": 1, "singer": "Ann"},
		map[string]string{"X-Client-Id": clientID}, &added)
	if code != http.StatusCreated || added.EntryID == 0 || added.State.NowPlaying == nil {
		t.Fatalf("add: status %d, %+v", code, added)
	}

	// A joiner can't end the song.
	if code := do(t, srv, "POST", base+"/queue/1/finish", nil, map[string]string{"X-Client-Id": clientID}, nil); code != http.StatusForbidden {
		t.Errorf("finish as joiner: status %d, want 403", code)
	}
	// The player can.
	var st session.State
	code = do(t, srv, "POST", base+"/queue/1/finish", nil, map[string]string{"X-Player-Token": created.PlayerToken}, &st)
	if code != http.StatusOK || st.NowPlaying != nil {
		t.Errorf("finish as player: status %d, now playing %+v", code, st.NowPlaying)
	}

	if code := do(t, srv, "GET", base+"/player", nil, map[string]string{"X-Player-Token": "nope"}, nil); code != http.StatusForbidden {
		t.Errorf("player check with wrong token: %d", code)
	}
	if code := do(t, srv, "GET", "/api/sessions/ZZZZZZ", nil, nil, nil); code != http.StatusNotFound {
		t.Errorf("unknown session: %d", code)
	}
}

func TestLongPollWakesOnChange(t *testing.T) {
	srv := newServer(t)
	created := createSession(t, srv)
	base := "/api/sessions/" + created.Code

	// Up to date: the poll waits until a song is added.
	done := make(chan session.State, 1)
	go func() {
		var st session.State
		do(t, srv, "GET", base+"/poll?since=0", nil, nil, &st)
		done <- st
	}()
	time.Sleep(100 * time.Millisecond)
	select {
	case <-done:
		t.Fatal("poll answered before any change")
	default:
	}
	do(t, srv, "POST", base+"/queue", map[string]any{"songId": 2, "singer": "Bo"}, map[string]string{"X-Client-Id": clientID}, nil)

	select {
	case st := <-done:
		if st.Version != 1 || st.NowPlaying == nil {
			t.Errorf("poll returned %+v", st)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("poll did not wake on change")
	}

	// Behind: the poll answers at once.
	start := time.Now()
	var st session.State
	do(t, srv, "GET", base+"/poll?since=0", nil, nil, &st)
	if time.Since(start) > time.Second || st.Version != 1 {
		t.Errorf("poll behind took %v, version %d", time.Since(start), st.Version)
	}
}

func TestWebSocketPushesState(t *testing.T) {
	srv := newServer(t)
	created := createSession(t, srv)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/sessions/" + created.Code + "/ws"
	conn, _, err := websocket.Dial(ctx, wsURL, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()

	var msg session.Message
	if err := wsjson.Read(ctx, conn, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Type != "state" || msg.State.Version != 0 {
		t.Fatalf("first message = %+v", msg)
	}

	do(t, srv, "POST", "/api/sessions/"+created.Code+"/queue", map[string]any{"songId": 3, "singer": "Cy"},
		map[string]string{"X-Client-Id": clientID}, nil)
	if err := wsjson.Read(ctx, conn, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.State.Version != 1 || msg.State.NowPlaying == nil || msg.State.NowPlaying.Song.Title != "Hey Jude" {
		t.Errorf("pushed state = %+v", msg.State)
	}
	_ = conn.Close(websocket.StatusNormalClosure, "")
}

func TestWebSocketRejectsUnknownSessionAndForeignOrigin(t *testing.T) {
	srv := newServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	wsBase := "ws" + strings.TrimPrefix(srv.URL, "http")

	if _, resp, err := websocket.Dial(ctx, wsBase+"/api/sessions/ZZZZZZ/ws", nil); err == nil || resp == nil || resp.StatusCode != http.StatusNotFound {
		t.Errorf("unknown session: err=%v", err)
	}

	created := createSession(t, srv)
	_, resp, err := websocket.Dial(ctx, wsBase+"/api/sessions/"+created.Code+"/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": []string{"https://evil.example"}},
	})
	if err == nil || resp == nil || resp.StatusCode != http.StatusForbidden {
		t.Errorf("foreign origin was accepted: err=%v", err)
	}
}

func TestSPAFallbackAndCaching(t *testing.T) {
	srv := newServer(t)
	tests := []struct {
		path      string
		status    int
		body      string
		cacheCtrl string
	}{
		{"/", 200, "<html>app</html>", "no-cache"},
		{"/join/ABC123", 200, "<html>app</html>", "no-cache"},
		{"/assets/app.js", 200, "console.log(1)", "public, max-age=31536000, immutable"},
		{"/assets/missing.js", 404, "", ""},
		{"/api/nope", 404, `{"error":"not found"}`, "no-store"},
	}
	for _, tt := range tests {
		resp, err := http.Get(srv.URL + tt.path)
		if err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		_, _ = buf.ReadFrom(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != tt.status {
			t.Errorf("%s: status %d, want %d", tt.path, resp.StatusCode, tt.status)
		}
		if tt.body != "" && buf.String() != tt.body {
			t.Errorf("%s: body %q", tt.path, buf.String())
		}
		if tt.cacheCtrl != "" && resp.Header.Get("Cache-Control") != tt.cacheCtrl {
			t.Errorf("%s: Cache-Control %q, want %q", tt.path, resp.Header.Get("Cache-Control"), tt.cacheCtrl)
		}
	}
}

// Unknown paths (every /join/<code> page, or junk) must not be remembered,
// or anyone could grow the cache until the server runs out of memory.
func TestSPACacheDoesNotGrowForMisses(t *testing.T) {
	h := newSPAHandler(fstest.MapFS{"index.html": {Data: []byte("<html>app</html>")}})
	for i := range 100 {
		h.file("join/CODE" + strings.Repeat("x", i))
	}
	if len(h.cache) != 0 {
		t.Errorf("cache holds %d entries for missing files, want 0", len(h.cache))
	}
}

// A huge JSON body must be refused without being read whole into memory.
func TestAPIRejectsOversizedBodies(t *testing.T) {
	srv := newServer(t)
	created := createSession(t, srv)
	body := `{"songId":1,"singer":"` + strings.Repeat("a", 2<<20) + `"}`
	req, _ := http.NewRequest("POST", srv.URL+"/api/sessions/"+created.Code+"/queue", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Client-Id", clientID)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("status %d, want 413", resp.StatusCode)
	}
}
