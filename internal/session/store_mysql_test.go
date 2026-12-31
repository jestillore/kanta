package session

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"kanta/internal/catalog"
	"kanta/internal/realtime"
	"kanta/internal/testdb"
)

func newMySQLService(t *testing.T) (*Service, *MySQLStore) {
	t.Helper()
	ctx := context.Background()
	db := testdb.Open(t)
	songs := catalog.NewMySQLStore(db)
	if err := songs.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := songs.Upsert(ctx, []catalog.Song{{Hash: "a", Title: "A"}, {Hash: "b", Title: "B"}, {Hash: "c", Title: "C"}}); err != nil {
		t.Fatal(err)
	}
	store := NewMySQLStore(db)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return NewService(store, songs, realtime.NewMemHub(), ""), store
}

func TestMySQLStoreQueueLifecycle(t *testing.T) {
	ctx := context.Background()
	svc, store := newMySQLService(t)
	created, err := svc.Create(ctx, "http://x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Create(ctx, Session{Code: created.Code, PlayerTokenHash: "x"}); !errors.Is(err, ErrCodeTaken) {
		t.Errorf("duplicate code: err = %v, want ErrCodeTaken", err)
	}

	player := Caller{PlayerToken: created.PlayerToken}
	add := func(song uint64) uint64 {
		_, id, err := svc.Add(ctx, created.Code, song, "Singer", Caller{ClientID: alice})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	a, b, c := add(1), add(2), add(3)

	st, err := svc.Move(ctx, created.Code, c, 0, player)
	if err != nil {
		t.Fatal(err)
	}
	if st.NowPlaying.ID != a || !equalIDs(queueIDs(st), []uint64{c, b}) {
		t.Fatalf("after move: now=%d queue=%v", st.NowPlaying.ID, queueIDs(st))
	}
	if _, err := svc.Finish(ctx, created.Code, a, false, player); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Remove(ctx, created.Code, b, Caller{ClientID: alice}); err != nil {
		t.Fatal(err)
	}

	st, err = svc.State(ctx, created.Code)
	if err != nil {
		t.Fatal(err)
	}
	if st.NowPlaying == nil || st.NowPlaying.ID != c || len(st.Queue) != 0 || st.Version != 6 {
		t.Errorf("final state = %+v", st)
	}

	// Idle cleanup removes the session and its entries.
	n, err := store.DeleteIdle(ctx, time.Now().Add(time.Hour))
	if err != nil || n != 1 {
		t.Fatalf("DeleteIdle = %d, %v", n, err)
	}
	if _, err := svc.State(ctx, created.Code); err == nil {
		t.Error("session still exists after cleanup")
	}
}

// Concurrent adds from many phones must all land, with distinct positions.
func TestMySQLStoreConcurrentAdds(t *testing.T) {
	ctx := context.Background()
	svc, _ := newMySQLService(t)
	created, err := svc.Create(ctx, "http://x")
	if err != nil {
		t.Fatal(err)
	}

	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, err := svc.Add(ctx, created.Code, uint64(i%3)+1, "S", Caller{ClientID: alice + string(rune('a'+i))})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	st, _ := svc.State(ctx, created.Code)
	if st.Version != n || len(st.Queue) != n-1 || st.NowPlaying == nil {
		t.Errorf("version=%d queue=%d playing=%v, want %d, %d, true", st.Version, len(st.Queue), st.NowPlaying != nil, n, n-1)
	}
}

func TestMySQLStoreKeepsPause(t *testing.T) {
	ctx := context.Background()
	svc, _ := newMySQLService(t)
	created, err := svc.Create(ctx, "http://x")
	if err != nil {
		t.Fatal(err)
	}
	_, first, err := svc.Add(ctx, created.Code, 1, "Singer", Caller{ClientID: alice})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.Add(ctx, created.Code, 2, "Singer", Caller{ClientID: alice}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetPaused(ctx, created.Code, first, true, Caller{ClientID: bob}); err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.State(ctx, created.Code); !st.Paused {
		t.Error("pause wasn't saved")
	}
	st, err := svc.Skip(ctx, created.Code, first, Caller{ClientID: bob})
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := svc.State(ctx, created.Code); st.Paused {
		t.Error("the next song starts paused")
	}
	if st.NowPlaying == nil || st.NowPlaying.Song.ID != 2 {
		t.Errorf("now playing = %+v", st.NowPlaying)
	}
}
