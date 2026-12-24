package providers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	log "github.com/cloudposse/atmos/pkg/logger"
	"github.com/cloudposse/atmos/pkg/perf"
	"github.com/cloudposse/atmos/pkg/store"
	"github.com/redis/go-redis/v9"
)

type RedisStore struct {
	prefix         string
	redisClient    RedisClient
	stackDelimiter *string
}

type RedisStoreOptions struct {
	Prefix         *string `mapstructure:"prefix"`
	StackDelimiter *string `mapstructure:"stack_delimiter"`
	URL            *string `mapstructure:"url"`
}

// RedisClient interface allows us to mock the Redis Client in test with only the methods we are using in the RedisStore.
//
//go:generate go run go.uber.org/mock/mockgen@v0.6.0 -source=$GOFILE -destination=mock_redis_store.go -package=providers
type RedisClient interface {
	Get(ctx context.Context, key string) *redis.StringCmd
	Set(ctx context.Context, key string, value interface{}, expiration time.Duration) *redis.StatusCmd
	// Scan iterates the keyspace with a cursor, matching a MATCH glob pattern. Used by Keys
	// instead of the KEYS command, which blocks the server on a large keyspace.
	Scan(ctx context.Context, cursor uint64, match string, count int64) *redis.ScanCmd
}

// Ensure RedisStore implements the store.Store and store.ListableStore interfaces.
var (
	_ store.Store         = (*RedisStore)(nil)
	_ store.ListableStore = (*RedisStore)(nil)
)

func getRedisOptions(options *RedisStoreOptions) (*redis.Options, error) {
	if options.URL != nil {
		opts, err := redis.ParseURL(*options.URL)
		if err != nil {
			return &redis.Options{}, fmt.Errorf(errFormat, store.ErrParseRedisURL, err)
		}

		return opts, nil
	}

	//nolint:forbidigo // ATMOS_REDIS_URL is a pre-existing documented env var read at store-build time, not a new one.
	if envURL := os.Getenv("ATMOS_REDIS_URL"); envURL != "" {
		opts, err := redis.ParseURL(envURL)
		if err != nil {
			return &redis.Options{}, fmt.Errorf(errFormat, store.ErrParseRedisURL, err)
		}

		return opts, nil
	}

	return &redis.Options{}, store.ErrMissingRedisURL
}

func NewRedisStore(options RedisStoreOptions) (store.Store, error) {
	prefix := ""
	if options.Prefix != nil {
		prefix = *options.Prefix
	}

	stackDelimiter := "/"
	if options.StackDelimiter != nil {
		stackDelimiter = *options.StackDelimiter
	}

	opts, err := getRedisOptions(&options)
	if err != nil {
		return nil, fmt.Errorf(errFormat, store.ErrParseRedisURL, err)
	}

	redisClient := redis.NewClient(opts)

	return &RedisStore{
		prefix:         prefix,
		redisClient:    redisClient,
		stackDelimiter: &stackDelimiter,
	}, nil
}

func (s *RedisStore) getKey(stack string, component string, key string) (string, error) {
	if s.stackDelimiter == nil {
		return "", store.ErrStackDelimiterNotSet
	}

	prefixParts := []string{s.prefix}
	prefix := strings.Join(prefixParts, "/")

	return getKey(prefix, *s.stackDelimiter, stack, component, key, "/")
}

func (s *RedisStore) Get(stack string, component string, key string) (interface{}, error) {
	if stack == "" {
		return nil, store.ErrEmptyStack
	}

	if component == "" {
		return nil, store.ErrEmptyComponent
	}

	if key == "" {
		return nil, store.ErrEmptyKey
	}

	paramName, err := s.getKey(stack, component, key)
	if err != nil {
		return nil, fmt.Errorf(errFormat, store.ErrGetKey, err)
	}

	ctx := context.Background()
	jsonData, err := s.redisClient.Get(ctx, paramName).Result()
	if err != nil {
		return nil, fmt.Errorf(errFormat, store.ErrGetRedisKey, err)
	}

	// First try to unmarshal as JSON
	var result interface{}
	if err := json.Unmarshal([]byte(jsonData), &result); err == nil {
		return result, nil
	}

	// If JSON unmarshalling fails, return the raw string value
	return jsonData, nil
}

func (s *RedisStore) Set(stack string, component string, key string, value interface{}) error {
	if stack == "" {
		return store.ErrEmptyStack
	}

	if component == "" {
		return store.ErrEmptyComponent
	}

	if key == "" {
		return store.ErrEmptyKey
	}
	if value == nil {
		return fmt.Errorf("%w for key %s in stack %s component %s", store.ErrNilValue, key, stack, component)
	}

	// Construct the full parameter name using getKey
	paramName, err := s.getKey(stack, component, key)
	if err != nil {
		return fmt.Errorf(errFormat, store.ErrGetKey, err)
	}

	jsonData, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf(errFormat, store.ErrMarshalValue, err)
	}

	ctx := context.Background()
	err = s.redisClient.Set(ctx, paramName, jsonData, 0).Err()

	return err
}

func (s *RedisStore) GetKey(key string) (interface{}, error) {
	if key == "" {
		return nil, store.ErrEmptyKey
	}

	// Use the key directly as the Redis key without any prefix transformation.
	// This allows !store.get to access arbitrary keys as-is, per documentation.
	redisKey := key

	// Get the value from Redis
	resp := s.redisClient.Get(context.Background(), redisKey)
	if err := resp.Err(); err != nil {
		if errors.Is(err, redis.Nil) {
			return nil, fmt.Errorf(errWrapFormatWithID, store.ErrResourceNotFound, redisKey, err)
		}
		return nil, fmt.Errorf(errFormat, store.ErrGetParameter, err)
	}

	value := resp.Val()
	if value == "" {
		return "", nil
	}

	// Try to unmarshal as JSON first, fallback to string if it fails.
	var result interface{}
	if unmarshalErr := json.Unmarshal([]byte(value), &result); unmarshalErr != nil {
		// If JSON unmarshaling fails, return as string.
		// Intentionally ignoring JSON unmarshal error to fall back to string
		//nolint:nilerr
		return value, nil
	}
	return result, nil
}

// Keys lists the keys under a stack/component scope (or globally when both are empty), via
// Redis SCAN with a MATCH glob pattern. SCAN is used instead of KEYS, which blocks the server on
// a large keyspace; it gives no strong consistency guarantee (keys added/removed mid-scan may or
// may not appear), which is acceptable for a "list what's roughly there" result. The pattern is
// segment-bounded (prefix + "/*", not prefix + "*") and the prefix's glob metacharacters are
// escaped, so a scoped scan can't over-match a same-level sibling (e.g. "vpc2" when scoped to
// "vpc") or treat a literal "*"/"?"/"["/"]" in a stack or component name as a wildcard.
func (s *RedisStore) Keys(stack string, component string) ([]string, error) {
	defer perf.Track(nil, "providers.RedisStore.Keys")()

	if s.stackDelimiter == nil {
		return nil, store.ErrStackDelimiterNotSet
	}

	prefix := getKeyPrefix(s.prefix, *s.stackDelimiter, stack, component, "/")
	pattern := "*"
	trimPrefix := prefix
	if trimPrefix != "" {
		pattern = escapeRedisGlob(prefix) + "/*"
		trimPrefix += "/"
	}

	ctx := context.Background()
	var names []string
	var cursor uint64
	for {
		keys, nextCursor, err := s.redisClient.Scan(ctx, cursor, pattern, 0).Result()
		if err != nil {
			return nil, fmt.Errorf(errFormat, store.ErrScanRedisKeys, err)
		}
		for _, k := range keys {
			if name, ok := strings.CutPrefix(k, trimPrefix); ok && name != "" {
				names = append(names, name)
			}
		}
		if nextCursor == 0 {
			break
		}
		cursor = nextCursor
	}

	return names, nil
}

// escapeRedisGlob escapes Redis SCAN MATCH glob metacharacters so a composed prefix (store
// prefix, stack, or component name) matches literally instead of as a wildcard pattern.
func escapeRedisGlob(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`).Replace(s)
}

// RedisClient returns the underlying Redis client for testing purposes.
func (s *RedisStore) RedisClient() RedisClient {
	return s.redisClient
}

func init() {
	store.Register(store.KindRedis, buildRedisStore)
}

// buildRedisStore is the store.StoreFactory for Redis stores.
func buildRedisStore(name string, config store.StoreConfig) (store.Store, error) {
	var opts RedisStoreOptions
	if err := parseOptions(config.Options, &opts); err != nil {
		return nil, fmt.Errorf(errFormat, store.ErrParseRedisOptions, err)
	}

	if config.Identity != "" {
		log.Warn("Identity-based authentication is not supported for Redis stores, identity will be ignored",
			"store", name, "identity", config.Identity)
	}

	return NewRedisStore(opts)
}
