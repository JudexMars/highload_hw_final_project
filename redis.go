package main

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/redis/go-redis/v9"
)

type analyzer struct {
	redisClient *redis.Client
	jobs        chan analysisJob
}

const (
	eventsKey = "highload:events"
	cacheKey  = "highload:latest"
)

// One statement orders POSTs across replicas, invalidates the cached read,
// and returns this writer's own snapshot (current measurement + history).
var appendEvent = redis.NewScript(`
 redis.call("LPUSH", KEYS[1], ARGV[1])
 redis.call("LTRIM", KEYS[1], 0, ARGV[2])
 redis.call("DEL", KEYS[2])
 return redis.call("LRANGE", KEYS[1], 0, ARGV[2])
`)

func (s *analyzer) record(ctx context.Context, input measurement) (analysisResult, error) {
	payload, err := json.Marshal(input)
	if err != nil {
		return analysisResult{}, err
	}
	encodedEvents, err := appendEvent.Run(ctx, s.redisClient, []string{eventsKey, cacheKey}, payload, windowSize).StringSlice()
	if err != nil {
		return analysisResult{}, err
	}
	return s.compute(ctx, encodedEvents)
}

var errEmpty = errors.New("empty event stream")

func (s *analyzer) snapshot(ctx context.Context, redisClient redis.Cmdable) ([]byte, error) {
	encodedEvents, err := redisClient.LRange(ctx, eventsKey, 0, windowSize).Result()
	if err != nil {
		return nil, err
	}
	if len(encodedEvents) == 0 {
		return nil, errEmpty
	}
	result, err := s.compute(ctx, encodedEvents)
	if err != nil {
		return nil, err
	}
	return json.Marshal(result)
}

func (s *analyzer) latest(ctx context.Context, bypassCache bool) ([]byte, string, error) {
	if bypassCache {
		payload, err := s.snapshot(ctx, s.redisClient)
		return payload, "BYPASS", err
	}
	payload, err := s.redisClient.Get(ctx, cacheKey).Bytes()
	if !errors.Is(err, redis.Nil) {
		return payload, "HIT", err
	}

	// A concurrent POST after LRANGE makes our snapshot too old to cache.
	// The response still represents a valid instant during this GET.
	err = s.redisClient.Watch(ctx, func(tx *redis.Tx) error {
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
