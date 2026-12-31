package realtime

import (
	"context"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
	"github.com/rs/zerolog/log"
)

const channelPrefix = "kanta:session:"

// RedisHub shares changes between replicas through Redis pub/sub. Each
// replica has one pattern subscription and fans messages out to its own
// connections through a MemHub.
type RedisHub struct {
	rdb   *redis.Client
	local *MemHub
}

// NewRedisHub subscribes to session changes until ctx ends. The subscription
// is confirmed before it returns, so no publish after this call is missed.
func NewRedisHub(ctx context.Context, rdb *redis.Client) (*RedisHub, error) {
	h := &RedisHub{rdb: rdb, local: NewMemHub()}
	sub := rdb.PSubscribe(ctx, channelPrefix+"*")
	if _, err := sub.Receive(ctx); err != nil {
		_ = sub.Close()
		return nil, err
	}
	go func() {
		defer sub.Close()
		ch := sub.Channel()
		for {
			select {
			case <-ctx.Done():
				return
			case msg, ok := <-ch:
				if !ok {
					return
				}
				code := strings.TrimPrefix(msg.Channel, channelPrefix)
				version, err := strconv.ParseInt(msg.Payload, 10, 64)
				if err != nil {
					log.Warn().Str("channel", msg.Channel).Msg("ignoring malformed session change")
					continue
				}
				h.local.deliver(code, version)
			}
		}
	}()
	return h, nil
}

// Publish implements Hub.
func (h *RedisHub) Publish(ctx context.Context, code string, version int64) error {
	return h.rdb.Publish(ctx, channelPrefix+code, strconv.FormatInt(version, 10)).Err()
}

// Subscribe implements Hub.
func (h *RedisHub) Subscribe(code string) (<-chan int64, func()) {
	return h.local.Subscribe(code)
}
