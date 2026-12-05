package cache

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go_home/pkg/logger"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
)

type Config struct {
	Addr     string
	Password string
	DB       int
	Timeout  time.Duration
}

type Client struct {
	rdb     *redis.Client
	timeout time.Duration
	log     *logger.Logger
}

func New(ctx context.Context, cfg Config, log *logger.Logger) (*Client, error) {
	rdb := redis.NewClient(&redis.Options{
		Addr:                  cfg.Addr,
		Password:              cfg.Password,
		DB:                    cfg.DB,
		DialTimeout:           cfg.Timeout,
		ReadTimeout:           cfg.Timeout,
		WriteTimeout:          cfg.Timeout,
		ContextTimeoutEnabled: true,
	})

	pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	if err := rdb.Ping(pingCtx).Err(); err != nil {
		_ = rdb.Close()

		return nil, fmt.Errorf("ping redis at %s (is it running? check redis.addr and REDIS_PASSWORD): %w", cfg.Addr, err)
	}

	return &Client{rdb: rdb, timeout: cfg.Timeout, log: log}, nil
}

func (c *Client) Close() error { return c.rdb.Close() }

func (c *Client) logFor(ctx context.Context) *logger.Logger {
	if id := logger.RequestIDFromContext(ctx); id != "" {
		return c.log.With(zap.String("request_id", id))
	}

	return c.log
}

func (c *Client) Get(ctx context.Context, key string) ([]byte, bool, error) {
	log := c.logFor(ctx)

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	data, err := c.rdb.Get(ctx, key).Bytes()
	switch {
	case errors.Is(err, redis.Nil):
		log.Debug("cache miss", zap.String("key", key))

		return nil, false, nil
	case err != nil:
		log.Warn("cache read failed", zap.String("key", key), zap.Error(err))

		return nil, false, fmt.Errorf("redis get %q: %w", key, err)
	}

	log.Debug("cache hit", zap.String("key", key))

	return data, true, nil
}

func (c *Client) Set(ctx context.Context, key string, value []byte, ttl time.Duration) error {
	log := c.logFor(ctx)

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	if err := c.rdb.Set(ctx, key, value, ttl).Err(); err != nil {
		log.Warn("cache write failed", zap.String("key", key), zap.Error(err))

		return fmt.Errorf("redis set %q: %w", key, err)
	}

	log.Debug("cache set", zap.String("key", key), zap.Duration("ttl", ttl))

	return nil
}

func (c *Client) Delete(ctx context.Context, keys ...string) error {
	if len(keys) == 0 {
		return nil
	}

	log := c.logFor(ctx)

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	if err := c.rdb.Del(ctx, keys...).Err(); err != nil {
		log.Warn("cache invalidation failed, entries expire by TTL", zap.Strings("keys", keys), zap.Error(err))

		return fmt.Errorf("redis del: %w", err)
	}

	log.Debug("cache delete", zap.Strings("keys", keys))

	return nil
}

func (c *Client) Incr(ctx context.Context, key string) (int64, error) {
	log := c.logFor(ctx)

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	n, err := c.rdb.Incr(ctx, key).Result()
	if err != nil {
		log.Warn("cache counter update failed", zap.String("key", key), zap.Error(err))

		return 0, fmt.Errorf("redis incr %q: %w", key, err)
	}

	log.Debug("cache counter updated", zap.String("key", key), zap.Int64("value", n))

	return n, nil
}

func (c *Client) GetInt(ctx context.Context, key string) (int64, error) {
	log := c.logFor(ctx)

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	n, err := c.rdb.Get(ctx, key).Int64()
	if errors.Is(err, redis.Nil) {
		return 0, nil
	}
	if err != nil {
		log.Warn("cache read failed", zap.String("key", key), zap.Error(err))

		return 0, fmt.Errorf("redis get %q: %w", key, err)
	}

	return n, nil
}

func (c *Client) SetIfEquals(
	ctx context.Context,
	key string,
	value []byte,
	ttl time.Duration,
	guardKey string,
	guardValue int64,
) (bool, error) {
	log := c.logFor(ctx)

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	res, err := setIfEquals.Run(ctx, c.rdb, []string{key, guardKey}, value, guardValue, ttl.Milliseconds()).Int()
	if err != nil {
		log.Warn("cache write failed", zap.String("key", key), zap.Error(err))

		return false, fmt.Errorf("redis conditional set %q: %w", key, err)
	}

	if res == 0 {
		log.Info("cache fill rejected: the entry was invalidated while it was being loaded",
			zap.String("key", key), zap.String("guard", guardKey))

		return false, nil
	}

	log.Debug("cache set", zap.String("key", key), zap.Duration("ttl", ttl))

	return true, nil
}

func (c *Client) Bump(ctx context.Context, guardKey string, keys ...string) error {
	log := c.logFor(ctx)

	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()

	all := append([]string{guardKey}, keys...)

	if err := bump.Run(ctx, c.rdb, all, time.Hour.Milliseconds()).Err(); err != nil {
		log.Warn("cache invalidation failed, entries expire by TTL", zap.Strings("keys", keys), zap.Error(err))

		return fmt.Errorf("redis bump %q: %w", guardKey, err)
	}

	log.Debug("cache invalidated", zap.String("guard", guardKey), zap.Strings("keys", keys))

	return nil
}
