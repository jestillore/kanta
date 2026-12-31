package session

import (
	"context"
	"errors"
	"testing"

	"kanta/internal/catalog"
	"kanta/internal/httpx"
	"kanta/internal/realtime"
)

const (
	alice = "alice-client-id-0001"
	bob   = "bob-client-id-000002"
)

type fixture struct {
	svc     *Service
	songs   *catalog.MemStore
	code    string
	token   string
	songIDs []uint64
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	songs := catalog.NewMemStore()
	if err := songs.Upsert(ctx, []catalog.Song{
		{Hash: "a", Title: "Song A", Artist: "X", DurationMs: 1000},
		{Hash: "b", Title: "Song B", Artist: "Y", DurationMs: 2000},
		{Hash: "c", Title: "Song C", Artist: "Z", DurationMs: 3000},
	}); err != nil {
		t.Fatal(err)
	}
	svc := NewService(NewMemStore(), songs, realtime.NewMemHub(), "")
	created, err := svc.Create(ctx, "http://example.test")
	if err != nil {
		t.Fatal(err)
	}
	return &fixture{svc: svc, songs: songs, code: created.Code, token: created.PlayerToken, songIDs: []uint64{1, 2, 3}}
}

func (f *fixture) add(t *testing.T, song uint64, singer, client string) uint64 {
	t.Helper()
	_, id, err := f.svc.Add(context.Background(), f.code, song, singer, Caller{ClientID: client})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func queueIDs(st State) []uint64 {
	var ids []uint64
	for _, e := range st.Queue {
		ids = append(ids, e.ID)
	}
	return ids
}

func equalIDs(a, b []uint64) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestCreateCodeAndJoinURL(t *testing.T) {
	f := newFixture(t)
	if len(f.code) != codeLength {
		t.Errorf("code %q has length %d", f.code, len(f.code))
	}
	for _, c := range f.code {
		if c == '0' || c == 'O' || c == '1' || c == 'I' || c == 'L' {
			t.Errorf("code %q contains look-alike %q", f.code, c)
		}
	}
	created, _ := f.svc.Create(context.Background(), "http://192.168.1.5:8080/")
	if created.JoinURL != "http://192.168.1.5:8080/join/"+created.Code {
		t.Errorf("join URL = %q", created.JoinURL)
	}
}

func TestFirstSongStartsPlayingAndRestQueue(t *testing.T) {
	f := newFixture(t)
	first := f.add(t, 1, "Alice", alice)
	second := f.add(t, 2, "Bob", bob)

	st, err := f.svc.State(context.Background(), f.code)
	if err != nil {
		t.Fatal(err)
	}
	if st.NowPlaying == nil || st.NowPlaying.ID != first || st.NowPlaying.Song.Title != "Song A" {
		t.Fatalf("now playing = %+v, want entry %d", st.NowPlaying, first)
	}
	if !equalIDs(queueIDs(st), []uint64{second}) {
		t.Errorf("queue = %v, want [%d]", queueIDs(st), second)
	}
	if st.Version != 2 {
		t.Errorf("version = %d, want 2", st.Version)
	}
}

func TestFinishIsIdempotent(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	first := f.add(t, 1, "Alice", alice)
	second := f.add(t, 2, "Bob", bob)
	third := f.add(t, 3, "Bob", bob)
	player := Caller{PlayerToken: f.token}

	st, err := f.svc.Finish(ctx, f.code, first, false, player)
	if err != nil {
		t.Fatal(err)
	}
	if st.NowPlaying == nil || st.NowPlaying.ID != second {
		t.Fatalf("after finish, now playing = %+v, want %d", st.NowPlaying, second)
	}
	// A retry of the same finish must not skip the next song.
	st, err = f.svc.Finish(ctx, f.code, first, false, player)
	if err != nil {
		t.Fatal(err)
	}
	if st.NowPlaying.ID != second || !equalIDs(queueIDs(st), []uint64{third}) {
		t.Errorf("retry changed the queue: now=%d queue=%v", st.NowPlaying.ID, queueIDs(st))
	}
}

func TestFinishNeedsPlayerToken(t *testing.T) {
	f := newFixture(t)
	first := f.add(t, 1, "Alice", alice)
	_, err := f.svc.Finish(context.Background(), f.code, first, false, Caller{ClientID: alice, PlayerToken: "wrong"})
	var fb httpx.ForbiddenError
	if !errors.As(err, &fb) {
		t.Errorf("err = %v, want forbidden", err)
	}
}

func TestRemovePermissions(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		caller  func(f *fixture) Caller
		target  string // "playing", "alice", "bob"
		wantErr bool
	}{
		{"owner removes own queued song", func(*fixture) Caller { return Caller{ClientID: alice} }, "alice", false},
		{"joiner can't remove another's song", func(*fixture) Caller { return Caller{ClientID: alice} }, "bob", true},
		{"joiner can't skip the playing song", func(*fixture) Caller { return Caller{ClientID: alice} }, "playing", true},
		{"player removes any song", func(f *fixture) Caller { return Caller{PlayerToken: f.token} }, "bob", false},
		{"player skips the playing song", func(f *fixture) Caller { return Caller{PlayerToken: f.token} }, "playing", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t)
			ids := map[string]uint64{
				"playing": f.add(t, 1, "Alice", alice),
				"alice":   f.add(t, 2, "Alice", alice),
				"bob":     f.add(t, 3, "Bob", bob),
			}
			st, err := f.svc.Remove(ctx, f.code, ids[tt.target], tt.caller(f))
			if tt.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if st.NowPlaying != nil && st.NowPlaying.ID == ids[tt.target] {
				t.Error("removed entry is still playing")
			}
			for _, id := range queueIDs(st) {
				if id == ids[tt.target] {
					t.Error("removed entry is still queued")
				}
			}
		})
	}
}

func TestMoveReordersQueue(t *testing.T) {
	f := newFixture(t)
	f.add(t, 1, "A", alice)
	b := f.add(t, 2, "B", alice)
	c := f.add(t, 3, "C", alice)

	st, err := f.svc.Move(context.Background(), f.code, c, 0, Caller{PlayerToken: f.token})
	if err != nil {
		t.Fatal(err)
	}
	if !equalIDs(queueIDs(st), []uint64{c, b}) {
		t.Errorf("queue = %v, want [%d %d]", queueIDs(st), c, b)
	}
	// The order survives a reload.
	st, _ = f.svc.State(context.Background(), f.code)
	if !equalIDs(queueIDs(st), []uint64{c, b}) {
		t.Errorf("reloaded queue = %v, want [%d %d]", queueIDs(st), c, b)
	}
}

func TestAddValidation(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	tests := []struct {
		name   string
		song   uint64
		singer string
		client string
	}{
		{"unknown song", 99, "A", alice},
		{"empty singer", 1, "  ", alice},
		{"long singer", 1, "this name is far too long for any karaoke screen", alice},
		{"missing client", 1, "A", ""},
	}
	for _, tt := range tests {
		if _, _, err := f.svc.Add(ctx, f.code, tt.song, tt.singer, Caller{ClientID: tt.client}); err == nil {
			t.Errorf("%s: expected an error", tt.name)
		}
	}
	if _, _, err := f.svc.Add(ctx, "NOPE22", 1, "A", Caller{ClientID: alice}); err == nil {
		t.Error("unknown session: expected an error")
	}
}

func TestNormalizeCode(t *testing.T) {
	tests := map[string]string{"abc-def": "ABCDEF", " k2m 9p4 ": "K2M9P4", "a0b1cd": "AOBICD"}
	for in, want := range tests {
		if got := NormalizeCode(in); got != want {
			t.Errorf("NormalizeCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestChangesArePublished(t *testing.T) {
	f := newFixture(t)
	ch, stop := f.svc.Subscribe(f.code)
	defer stop()
	f.add(t, 1, "A", alice)
	select {
	case v := <-ch:
		if v != 1 {
			t.Errorf("published version %d, want 1", v)
		}
	default:
		t.Error("no change published")
	}
}

// A song deleted in the admin panel while it's queued still shows in the
// queue with a title, so nobody sees a blank row; the player skips it.
func TestDeletedSongShowsAsRemoved(t *testing.T) {
	f := newFixture(t)
	f.add(t, f.songIDs[0], "Ann", alice)
	f.add(t, f.songIDs[1], "Bob", bob)
	if _, err := f.songs.Delete(context.Background(), "b"); err != nil {
		t.Fatal(err)
	}
	st, err := f.svc.State(context.Background(), f.code)
	if err != nil {
		t.Fatal(err)
	}
	if len(st.Queue) != 1 || st.Queue[0].Song.Title != "Removed song" || st.Queue[0].Song.ID != f.songIDs[1] {
		t.Errorf("queue = %+v", st.Queue)
	}
}

// Anyone in the session can skip the song playing now, not only the player.
func TestAnyoneCanSkipTheCurrentSong(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	first := f.add(t, f.songIDs[0], "Ann", alice)
	second := f.add(t, f.songIDs[1], "Ann", alice)

	st, err := f.svc.Skip(ctx, f.code, first, Caller{ClientID: bob})
	if err != nil {
		t.Fatal(err)
	}
	if st.NowPlaying == nil || st.NowPlaying.ID != second {
		t.Fatalf("now playing = %+v, want entry %d", st.NowPlaying, second)
	}
	// Two phones pressing skip at once skip one song, not two.
	st, err = f.svc.Skip(ctx, f.code, first, Caller{ClientID: alice})
	if err != nil || st.NowPlaying == nil || st.NowPlaying.ID != second {
		t.Errorf("second skip of the same song: %+v, %v", st.NowPlaying, err)
	}
	if _, err := f.svc.Skip(ctx, f.code, second, Caller{}); !errors.As(err, new(httpx.BadRequestError)) {
		t.Errorf("skip without a client id: err = %v", err)
	}
}

// Pausing is part of the session, so every phone shows it and the player
// follows it. The next song starts unpaused.
func TestPauseIsSharedAndEndsWithTheSong(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t)
	first := f.add(t, f.songIDs[0], "Ann", alice)
	second := f.add(t, f.songIDs[1], "Ann", alice)

	st, err := f.svc.SetPaused(ctx, f.code, first, true, Caller{ClientID: bob})
	if err != nil || !st.Paused {
		t.Fatalf("pause: paused = %v, %v", st.Paused, err)
	}
	if st, _ := f.svc.State(ctx, f.code); !st.Paused {
		t.Error("the session doesn't stay paused")
	}
	// A press meant for a song that's no longer playing does nothing.
	if st, _ := f.svc.SetPaused(ctx, f.code, second, false, Caller{ClientID: bob}); !st.Paused {
		t.Error("a stale resume changed the song playing now")
	}

	st, err = f.svc.Finish(ctx, f.code, first, false, Caller{PlayerToken: f.token})
	if err != nil {
		t.Fatal(err)
	}
	if st.NowPlaying == nil || st.NowPlaying.ID != second || st.Paused {
		t.Errorf("next song: now playing %+v, paused %v", st.NowPlaying, st.Paused)
	}
}
