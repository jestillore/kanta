package realtime

import (
	"context"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
)

func receive(t *testing.T, ch <-chan int64) int64 {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(2 * time.Second):
		t.Fatal("no version received")
		return 0
	}
}

func TestMemHubKeepsOnlyLatestVersion(t *testing.T) {
	h := NewMemHub()
	ch, stop := h.Subscribe("ABC")
	defer stop()

	ctx := context.Background()
	for v := int64(1); v <= 5; v++ {
		if err := h.Publish(ctx, "ABC", v); err != nil {
			t.Fatal(err)
		}
	}
	if got := receive(t, ch); got != 5 {
		t.Errorf("got version %d, want 5", got)
	}
}

func TestMemHubOnlyDeliversToSameSession(t *testing.T) {
	h := NewMemHub()
	ch, stop := h.Subscribe("ABC")
	defer stop()
	_ = h.Publish(context.Background(), "XYZ", 1)
	select {
	case v := <-ch:
		t.Fatalf("got version %d for another session", v)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestMemHubUnsubscribe(t *testing.T) {
	h := NewMemHub()
	_, stop := h.Subscribe("ABC")
	stop()
	stop() // second call is harmless
	if len(h.subs) != 0 {
		t.Errorf("subscriptions left: %v", h.subs)
	}
}

func TestRedisHubDeliversAcrossReplicas(t *testing.T) {
	mr := miniredis.RunT(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	newHub := func() *RedisHub {
		rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = rdb.Close() })
		h, err := NewRedisHub(ctx, rdb)
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	replicaA, replicaB := newHub(), newHub()

	ch, stop := replicaB.Subscribe("ABC")
	defer stop()
	if err := replicaA.Publish(ctx, "ABC", 7); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, ch); got != 7 {
		t.Errorf("got version %d, want 7", got)
	}
}
