package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

type service struct {
	db   *redis.Client
	jobs chan job
}

const (
	eventsKey = "highload:events"
	cacheKey  = "highload:latest"
)

// One statement orders POSTs across replicas, invalidates the cached read,
// and returns this writer's own snapshot (current event + window).
var appendEvent = redis.NewScript(`
 redis.call("LPUSH", KEYS[1], ARGV[1])
 redis.call("LTRIM", KEYS[1], 0, ARGV[2])
 redis.call("DEL", KEYS[2])
 return redis.call("LRANGE", KEYS[1], 0, ARGV[2])
`)

func (s *service) record(ctx context.Context, e event) (analysis, error) {
	payload, err := json.Marshal(e)
	if err != nil {
		return analysis{}, err
	}
	rows, err := appendEvent.Run(ctx, s.db, []string{eventsKey, cacheKey}, payload, window).StringSlice()
	if err != nil {
		return analysis{}, err
	}
	return s.compute(ctx, rows)
}

var errEmpty = errors.New("empty event stream")

func (s *service) snapshot(ctx context.Context, db redis.Cmdable) ([]byte, error) {
	rows, err := db.LRange(ctx, eventsKey, 0, window).Result()
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, errEmpty
	}
	result, err := s.compute(ctx, rows)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

func (s *service) latest(ctx context.Context, bypass bool) ([]byte, string, error) {
	if bypass {
		payload, err := s.snapshot(ctx, s.db)
		return payload, "BYPASS", err
	}
	payload, err := s.db.Get(ctx, cacheKey).Bytes()
	if !errors.Is(err, redis.Nil) {
		return payload, "HIT", err
	}

	// A concurrent POST after LRANGE makes our snapshot too old to cache.
	// The response still represents a valid instant during this GET.
	err = s.db.Watch(ctx, func(tx *redis.Tx) error {
		var readErr error
		payload, readErr = s.snapshot(ctx, tx)
		if readErr != nil {
			return readErr
		}
		_, writeErr := tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, cacheKey, payload, time.Minute)
			return nil
		})
		if errors.Is(writeErr, redis.TxFailedErr) {
			return nil
		}
		return writeErr
	}, eventsKey)
	return payload, "MISS", err
}
