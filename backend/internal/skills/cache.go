package skills

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Cache is the Redis skill cache. Every key carries the tenant ID:
//
//	skills:{tenant}:{slug}:head                 hash: state (marketplaceHead), skillBytes:{sha} and bundleBytes:{sha} (fill budgets)
//	skills:{tenant}:{slug}:index:{sha}          []indexedSkill
//	skills:{tenant}:{slug}:bodies:{sha}         lowercased SKILL.md bodies in index order, NUL-separated
//	skills:{tenant}:{slug}:skill:{sha}:{path}   gzip-compressed skillContent
//	skills:{tenant}:{slug}:failure              crawlFailure (failure TTL)
type Cache struct {
	redis      *storage.RedisClient
	ttl        time.Duration
	failureTTL time.Duration
	// fileBudget and bundleBudget cap the stored bytes of browsed and of
	// bundled skills cached per Marketplace and commit. Zero is no cap.
	fileBudget   int64
	bundleBudget int64
}

// NewCache returns a Cache whose commits are checked after ttl, whose failed
// crawls expire after failureTTL, and that caches at most fileBudget bytes of
// browsed skills and bundleBudget bytes of bundled skills per Marketplace and commit.
func NewCache(redis *storage.RedisClient, ttl, failureTTL time.Duration, fileBudget, bundleBudget int64) *Cache {
	return &Cache{redis: redis, ttl: ttl, failureTTL: failureTTL, fileBudget: fileBudget, bundleBudget: bundleBudget}
}

// commitRetention is how many cache TTLs a commit's entries are kept for, so
// an unchanged commit can be kept after its check.
const commitRetention = 2

// headState is the head hash field that holds the marketplaceHead.
const headState = "state"

// budgetField is the head hash field that counts the bytes of browsed skills cached at sha.
func budgetField(sha string) string { return "skillBytes:" + sha }

// bundleBudgetField is the head hash field that counts the bytes of bundled skills cached at sha.
func bundleBudgetField(sha string) string { return "bundleBytes:" + sha }

// budget is the counter field and cap of a browsed or a bundled fill at sha.
func (c *Cache) budget(sha string, bundled bool) (string, int64) {
	if bundled {
		return bundleBudgetField(sha), c.bundleBudget
	}
	return budgetField(sha), c.fileBudget
}

func cacheKey(m *Marketplace, parts ...string) string {
	var key strings.Builder
	key.WriteString("skills:" + m.TenantID + ":" + m.Slug)
	for _, p := range parts {
		key.WriteString(":" + p)
	}
	return key.String()
}

func (c *Cache) retention() time.Duration { return commitRetention * c.ttl }

// GetHead returns the served commit of m, if any.
func (c *Cache) GetHead(ctx context.Context, m *Marketplace) (marketplaceHead, bool, error) {
	var head marketplaceHead
	key := cacheKey(m, "head")
	data, err := c.redis.Client().HGet(ctx, key, headState).Bytes()
	ok, err := decode(key, data, err, &head)
	return head, ok, err
}

// GetCatalog returns the index of m at sha decoded for listing, if cached.
func (c *Cache) GetCatalog(ctx context.Context, m *Marketplace, sha string) (*catalog, bool, error) {
	var index []indexedSkill
	key := cacheKey(m, "index", sha)
	data, err := c.redis.Client().Get(ctx, key).Bytes()
	ok, err := decode(key, data, err, &index)
	if !ok || err != nil {
		return nil, ok, err
	}
	return newCatalog(index), true, nil
}

// GetBodies returns the lowercased SKILL.md body of each skill of m at sha,
// in index order, if cached.
func (c *Cache) GetBodies(ctx context.Context, m *Marketplace, sha string) ([]string, bool, error) {
	key := cacheKey(m, "bodies", sha)
	data, err := c.redis.Client().Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("cache get %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return strings.Split(data, bodySeparator), true, nil
}

// bodySeparator joins the bodies in one key. A fetched file never holds a NUL.
const bodySeparator = "\x00"

// SetCrawl caches a crawl of m: its index and the lowercased SKILL.md bodies
// in index order. The head is written last, so a reader that finds the head
// finds its index. A crawl of the same commit keeps its skill keys as long as
// the head that counts their bytes.
func (c *Cache) SetCrawl(ctx context.Context, m *Marketplace, head marketplaceHead, index []indexedSkill, bodies []string) error {
	if err := c.set(ctx, cacheKey(m, "index", head.SHA), index, c.retention()); err != nil {
		return err
	}
	key := cacheKey(m, "bodies", head.SHA)
	if err := c.redis.Set(ctx, key, strings.Join(bodies, bodySeparator), c.retention()); err != nil {
		return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return c.KeepCommit(ctx, m, head, index)
}

// KeepCommit stores a head whose commit is unchanged and resets the retention
// of the commit's index, bodies and skill keys, so content in use outlives
// each check.
func (c *Cache) KeepCommit(ctx context.Context, m *Marketplace, head marketplaceHead, index []indexedSkill) error {
	if err := c.setHead(ctx, m, head); err != nil {
		return err
	}
	_, err := c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.PExpire(ctx, cacheKey(m, "index", head.SHA), c.retention())
		p.PExpire(ctx, cacheKey(m, "bodies", head.SHA), c.retention())
		for _, skill := range index {
			p.PExpire(ctx, cacheKey(m, "skill", head.SHA, skill.Path), c.retention())
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache keep %q: %w: %w", head.SHA, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// setHead writes m's head and drops the budget counters of other commits.
func (c *Cache) setHead(ctx context.Context, m *Marketplace, head marketplaceHead) error {
	key := cacheKey(m, "head")
	data, err := json.Marshal(head)
	if err != nil {
		return fmt.Errorf("cache encode %q: %w", key, err)
	}
	rc := c.redis.Client()
	fields, err := rc.HKeys(ctx, key).Result()
	if err != nil {
		return fmt.Errorf("cache get %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	stale := slices.DeleteFunc(fields, func(f string) bool {
		return f == headState || f == budgetField(head.SHA) || f == bundleBudgetField(head.SHA)
	})
	_, err = rc.Pipelined(ctx, func(p redis.Pipeliner) error {
		if len(stale) > 0 {
			p.HDel(ctx, key, stale...)
		}
		p.HSet(ctx, key, headState, data)
		p.PExpire(ctx, key, c.retention())
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// GetSkill returns every file of the skill at path and sha, if cached.
func (c *Cache) GetSkill(ctx context.Context, m *Marketplace, sha, path string) (skillContent, bool, error) {
	var skill skillContent
	key := cacheKey(m, "skill", sha, path)
	data, err := c.redis.Client().Get(ctx, key).Bytes()
	if err == nil {
		// An entry that does not decompress is a miss, like one that does not decode.
		if data, err = gunzip(data); err != nil {
			return skill, false, nil
		}
	}
	ok, err := decode(key, data, err, &skill)
	return skill, ok, err
}

// SetSkill caches every file of a browsed skill at path and sha,
// gzip-compressed. A skill that would take the commit past fileBudget, counted
// in stored bytes, is not cached, so one Marketplace cannot fill the shared Redis.
func (c *Cache) SetSkill(ctx context.Context, m *Marketplace, sha, path string, skill skillContent) error {
	return c.setSkill(ctx, m, sha, path, skill, false)
}

// SetBundledSkill caches a skill a bundle references like SetSkill, against
// bundleBudget instead of fileBudget.
func (c *Cache) SetBundledSkill(ctx context.Context, m *Marketplace, sha, path string, skill skillContent) error {
	return c.setSkill(ctx, m, sha, path, skill, true)
}

func (c *Cache) setSkill(ctx context.Context, m *Marketplace, sha, path string, skill skillContent, bundled bool) error {
	key := cacheKey(m, "skill", sha, path)
	skill.Bundled = bundled
	data, err := gzipJSON(skill)
	if err != nil {
		return fmt.Errorf("cache encode %q: %w", key, err)
	}
	field, limit := c.budget(sha, bundled)
	if limit == 0 {
		if err = c.redis.Set(ctx, key, data, c.retention()); err != nil {
			return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
		}
		return nil
	}
	ttl, ok, err := c.chargeBudget(ctx, m, field, limit, int64(len(data)))
	if err != nil || !ok {
		return err
	}
	// A failed write refunds its charge, and a write that replaces an entry
	// refunds the entry's bytes to the counter that charged them, so a skill
	// filled twice is counted once.
	old, err := c.redis.Client().SetArgs(ctx, key, data, redis.SetArgs{TTL: ttl, Get: true}).Result()
	refundField, refund := field, int64(len(data))
	if err == nil || errors.Is(err, redis.Nil) {
		refundField, refund = c.replaced(sha, old, field, bundled)
	}
	if refund > 0 {
		if rerr := c.redis.Client().HIncrBy(ctx, cacheKey(m, "head"), refundField, -refund).Err(); rerr != nil {
			return fmt.Errorf("cache budget %q: %w: %w", key, storage.ErrRedisUnavailable, rerr)
		}
	}
	if err != nil && !errors.Is(err, redis.Nil) {
		return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// replaced returns the counter and bytes to refund for an entry a write
// replaced: the counter that charged it, or nothing when that budget is off.
func (c *Cache) replaced(sha, old, field string, bundled bool) (string, int64) {
	if old == "" {
		return field, 0
	}
	var prior skillContent
	raw, err := gunzip([]byte(old))
	if err != nil || json.Unmarshal(raw, &prior) != nil || prior.Bundled == bundled {
		return field, int64(len(old))
	}
	priorField, priorLimit := c.budget(sha, prior.Bundled)
	if priorLimit == 0 {
		return priorField, 0
	}
	return priorField, int64(len(old))
}

// Fits reports whether size more bytes fit the commit's browsed or bundled
// budget. It is checked before a fill so an uncacheable skill is not read
// whole; SetSkill and SetBundledSkill enforce the budget.
func (c *Cache) Fits(ctx context.Context, m *Marketplace, sha string, size int64, bundled bool) (bool, error) {
	field, limit := c.budget(sha, bundled)
	if limit == 0 {
		return true, nil
	}
	key := cacheKey(m, "head")
	used, err := c.redis.Client().HGet(ctx, key, field).Int64()
	if err != nil && !errors.Is(err, redis.Nil) {
		return false, fmt.Errorf("cache budget %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return used+size <= limit, nil
}

// ExpireSkills shortens the lifetime of the skill keys at sha and paths to
// ttl, for a commit a Marketplace no longer serves.
func (c *Cache) ExpireSkills(ctx context.Context, m *Marketplace, sha string, paths []string, ttl time.Duration) error {
	_, err := c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		for _, path := range paths {
			p.PExpire(ctx, cacheKey(m, "skill", sha, path), ttl)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache expire %q: %w: %w", sha, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// chargeBudget adds size to field in m's head and reports whether it stays
// within limit, with the head's remaining lifetime for the skill entry, so no
// skill outlives the counter that charged it.
func (c *Cache) chargeBudget(ctx context.Context, m *Marketplace, field string, limit, size int64) (time.Duration, bool, error) {
	key := cacheKey(m, "head")
	rc := c.redis.Client()
	used, err := rc.HIncrBy(ctx, key, field, size).Result()
	if err != nil {
		return 0, false, fmt.Errorf("cache budget %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	if used > limit {
		if err = rc.HIncrBy(ctx, key, field, -size).Err(); err != nil {
			return 0, false, fmt.Errorf("cache budget %q: %w: %w", key, storage.ErrRedisUnavailable, err)
		}
		return 0, false, nil
	}
	ttl, err := rc.PTTL(ctx, key).Result()
	if err != nil {
		return 0, false, fmt.Errorf("cache budget %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	// A head that expired before the charge is recreated holding only the counter.
	if ttl <= 0 {
		if err = rc.PExpire(ctx, key, c.retention()).Err(); err != nil {
			return 0, false, fmt.Errorf("cache budget %q: %w: %w", key, storage.ErrRedisUnavailable, err)
		}
		ttl = c.retention()
	}
	return ttl, true, nil
}

// GetFailure returns the cached failed crawl of m, if any.
func (c *Cache) GetFailure(ctx context.Context, m *Marketplace) (crawlFailure, bool, error) {
	var f crawlFailure
	ok, err := c.get(ctx, cacheKey(m, "failure"), &f)
	return f, ok, err
}

// SetFailure caches a failed crawl of m for the failure TTL.
func (c *Cache) SetFailure(ctx context.Context, m *Marketplace, f crawlFailure) error {
	return c.set(ctx, cacheKey(m, "failure"), f, c.failureTTL)
}

func (c *Cache) get(ctx context.Context, key string, dest any) (bool, error) {
	data, err := c.redis.Client().Get(ctx, key).Bytes()
	return decode(key, data, err, dest)
}

// decode reads the result of a Redis read into dest. A missing entry, or one
// that does not decode, is a miss; source() rejects an older head.
func decode(key string, data []byte, err error, dest any) (bool, error) {
	if errors.Is(err, redis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("cache get %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	if err := json.Unmarshal(data, dest); err != nil {
		return false, nil
	}
	return true, nil
}

func (c *Cache) set(ctx context.Context, key string, value any, ttl time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("cache encode %q: %w", key, err)
	}
	if err := c.redis.Set(ctx, key, data, ttl); err != nil {
		return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return nil
}

func gzipJSON(value any) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if err := json.NewEncoder(zw).Encode(value); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func gunzip(data []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}
