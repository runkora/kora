package skills

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Cache is the Redis skill cache. Every key carries the tenant ID:
//
//	skills:{tenant}:{slug}:head                     hash: state (marketplaceHead), skillBytes:{sha} and bundleBytes:{sha} (fill budgets)
//	skills:{tenant}:{slug}:summaries:{sha}          []SkillSummary in path order
//	skills:{tenant}:{slug}:bodies:{sha}             lowercased SKILL.md bodies in summaries order, NUL-separated
//	skills:{tenant}:{slug}:skill:{sha}:{path}       gzip-compressed skillManifest
//	skills:{tenant}:{slug}:blob:{blob sha}          one gzip-compressed file, shared by every commit that holds it
//	skills:{tenant}:{slug}:failure                  crawlFailure (failure TTL)
//	skills:{tenant}:{slug}:dropped                  set while a refused credential or missing repository keeps the last commit unserved
type Cache struct {
	redis      *storage.RedisClient
	ttl        time.Duration
	failureTTL time.Duration
	// fileBudget and bundleBudget cap the stored bytes of the blobs browsing
	// and bundles add per Marketplace and commit. Zero is no cap.
	fileBudget   int64
	bundleBudget int64
}

// NewCache returns a Cache whose commits are checked after ttl, whose failed
// crawls expire after failureTTL, and that adds at most fileBudget bytes of
// browsed and bundleBudget bytes of bundled files per Marketplace and commit.
func NewCache(redis *storage.RedisClient, ttl, failureTTL time.Duration, fileBudget, bundleBudget int64) *Cache {
	return &Cache{redis: redis, ttl: ttl, failureTTL: failureTTL, fileBudget: fileBudget, bundleBudget: bundleBudget}
}

// commitRetention is how many cache TTLs a commit's entries are kept for, so
// an unchanged commit can be kept after its check.
const commitRetention = 2

// headState is the head hash field that holds the marketplaceHead.
const headState = "state"

// budgetField is the head hash field that counts the bytes of browsed files cached at sha.
func budgetField(sha string) string { return "skillBytes:" + sha }

// bundleBudgetField is the head hash field that counts the bytes of bundled files cached at sha.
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

// GetCatalog returns the summaries and SKILL.md bodies of m at sha prepared
// for listing and search, in one read, if the summaries are cached.
func (c *Cache) GetCatalog(ctx context.Context, m *Marketplace, sha string) (*catalog, bool, error) {
	values, err := c.mget(ctx, []string{cacheKey(m, "summaries", sha), cacheKey(m, "bodies", sha)})
	if err != nil {
		return nil, false, err
	}
	var summaries []SkillSummary
	if values[0] == "" || json.Unmarshal([]byte(values[0]), &summaries) != nil {
		return nil, false, nil
	}
	// Without its bodies a catalog searches the title, name and description only.
	var bodies []string
	if values[1] != "" {
		bodies = strings.Split(values[1], bodySeparator)
	}
	return newCatalog(summaries, bodies), true, nil
}

// bodySeparator joins the bodies in one key. A fetched file never holds a NUL.
const bodySeparator = "\x00"

// SetCrawl caches a crawl of m: its summaries, the lowercased SKILL.md bodies
// and the manifest of each skill, all in path order. The head is written last,
// so a reader that finds the head finds the rest.
func (c *Cache) SetCrawl(ctx context.Context, m *Marketplace, head marketplaceHead, summaries []SkillSummary, bodies []string, manifests []skillManifest) error {
	list, err := json.Marshal(summaries)
	if err != nil {
		return fmt.Errorf("cache encode summaries: %w", err)
	}
	encoded := make([][]byte, len(manifests))
	for i, man := range manifests {
		if encoded[i], err = gzipJSON(man); err != nil {
			return fmt.Errorf("cache encode manifest: %w", err)
		}
	}
	_, err = c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, cacheKey(m, "summaries", head.SHA), list, c.retention())
		p.Set(ctx, cacheKey(m, "bodies", head.SHA), strings.Join(bodies, bodySeparator), c.retention())
		for i, data := range encoded {
			p.Set(ctx, cacheKey(m, "skill", head.SHA, summaries[i].Path), data, c.retention())
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache crawl %q: %w: %w", head.SHA, storage.ErrRedisUnavailable, err)
	}
	return c.setHead(ctx, m, head)
}

// KeepCommit stores a head whose commit is unchanged and resets the retention
// of the commit's summaries, bodies, manifests and the blobs they name, so
// content in use outlives each check.
func (c *Cache) KeepCommit(ctx context.Context, m *Marketplace, head marketplaceHead, paths []string) error {
	if err := c.setHead(ctx, m, head); err != nil {
		return err
	}
	manifests, err := c.GetManifests(ctx, m, head.SHA, paths)
	if err != nil {
		return err
	}
	_, err = c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.PExpire(ctx, cacheKey(m, "summaries", head.SHA), c.retention())
		p.PExpire(ctx, cacheKey(m, "bodies", head.SHA), c.retention())
		for i, path := range paths {
			p.PExpire(ctx, cacheKey(m, "skill", head.SHA, path), c.retention())
			if manifests[i] != nil {
				for _, f := range manifests[i].Files {
					p.PExpire(ctx, cacheKey(m, "blob", f.SHA), c.retention())
				}
			}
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
		p.Del(ctx, cacheKey(m, "dropped"))
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// GetManifests returns the manifest of each skill of m at sha and paths, in one
// read. A manifest that is not cached, or does not decode, is nil.
func (c *Cache) GetManifests(ctx context.Context, m *Marketplace, sha string, paths []string) ([]*skillManifest, error) {
	keys := make([]string, len(paths))
	for i, p := range paths {
		keys[i] = cacheKey(m, "skill", sha, p)
	}
	values, err := c.mget(ctx, keys)
	if err != nil {
		return nil, err
	}
	out := make([]*skillManifest, len(paths))
	for i, v := range values {
		if v == "" {
			continue
		}
		var man skillManifest
		if raw, err := gunzip(v, 0); err == nil && json.Unmarshal(raw, &man) == nil {
			out[i] = &man
		}
	}
	return out, nil
}

// GetBlobs returns the content of each file of m, in one read, and whether it
// was cached.
func (c *Cache) GetBlobs(ctx context.Context, m *Marketplace, files []manifestFile) ([]string, []bool, error) {
	keys := make([]string, len(files))
	for i, f := range files {
		keys[i] = cacheKey(m, "blob", f.SHA)
	}
	values, err := c.mget(ctx, keys)
	if err != nil {
		return nil, nil, err
	}
	found := make([]bool, len(files))
	for i, v := range values {
		raw, err := gunzip(v, files[i].Size)
		values[i], found[i] = string(raw), v != "" && err == nil
	}
	return values, found, nil
}

// SetBlob caches one file of m read at commit sha. A blob already stored, by
// this or another commit, is kept and counted once. A blob that would take the
// commit past its browsed or bundled budget, counted in stored bytes, is not
// cached, so one Marketplace cannot fill the shared Redis.
func (c *Cache) SetBlob(ctx context.Context, m *Marketplace, sha string, f manifestFile, content string, bundled bool) error {
	key := cacheKey(m, "blob", f.SHA)
	data, err := gzipBytes([]byte(content))
	if err != nil {
		return fmt.Errorf("cache encode %q: %w", key, err)
	}
	rc := c.redis.Client()
	head := cacheKey(m, "head")
	// No blob outlives the head that holds its counter.
	ttl, err := c.headTTL(ctx, head)
	if err != nil {
		return err
	}
	stored, err := rc.SetNX(ctx, key, data, ttl).Result()
	if err != nil {
		return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	if !stored {
		if err := rc.PExpire(ctx, key, ttl).Err(); err != nil {
			return fmt.Errorf("cache keep %q: %w: %w", key, storage.ErrRedisUnavailable, err)
		}
		return nil
	}
	field, limit := c.budget(sha, bundled)
	if limit == 0 {
		return nil
	}
	// The counter keeps the lifetime the blob was given, so a head recreated
	// by the charge expires with the blob.
	var incr *redis.IntCmd
	_, err = rc.Pipelined(ctx, func(p redis.Pipeliner) error {
		incr = p.HIncrBy(ctx, head, field, int64(len(data)))
		p.PExpire(ctx, head, ttl)
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache budget %q: %w: %w", head, storage.ErrRedisUnavailable, err)
	}
	if used := incr.Val(); used <= limit {
		return nil
	}
	_, err = rc.Pipelined(ctx, func(p redis.Pipeliner) error {
		p.HIncrBy(ctx, head, field, -int64(len(data)))
		p.Del(ctx, key)
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache budget %q: %w: %w", head, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// headTTL returns the remaining lifetime of the head key, or the commit
// retention for a head that has none, which the charge then gives it.
func (c *Cache) headTTL(ctx context.Context, head string) (time.Duration, error) {
	ttl, err := c.redis.Client().PTTL(ctx, head).Result()
	if err != nil {
		return 0, fmt.Errorf("cache ttl %q: %w: %w", head, storage.ErrRedisUnavailable, err)
	}
	if ttl > 0 {
		return ttl, nil
	}
	return c.retention(), nil
}

// ExpireBlobs shortens the lifetime of the blobs of m with shas to ttl, for
// files that only a commit the Marketplace no longer serves holds.
func (c *Cache) ExpireBlobs(ctx context.Context, m *Marketplace, shas []string, ttl time.Duration) error {
	_, err := c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		for _, sha := range shas {
			p.PExpire(ctx, cacheKey(m, "blob", sha), ttl)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache expire blobs: %w: %w", storage.ErrRedisUnavailable, err)
	}
	return nil
}

// DropHead deletes the commit m serves and marks it dropped for ttl, so no
// replica serves the commit it last knew until a crawl stores one again.
func (c *Cache) DropHead(ctx context.Context, m *Marketplace, ttl time.Duration) error {
	_, err := c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.Del(ctx, cacheKey(m, "head"))
		p.Set(ctx, cacheKey(m, "dropped"), "1", ttl)
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache drop head: %w: %w", storage.ErrRedisUnavailable, err)
	}
	return nil
}

// Dropped reports whether the commit m served was dropped and no crawl has
// stored one since.
func (c *Cache) Dropped(ctx context.Context, m *Marketplace) (bool, error) {
	n, err := c.redis.Client().Exists(ctx, cacheKey(m, "dropped")).Result()
	if err != nil {
		return false, fmt.Errorf("cache get dropped: %w: %w", storage.ErrRedisUnavailable, err)
	}
	return n > 0, nil
}

// GetFailure returns the cached failed crawl of m, if any.
func (c *Cache) GetFailure(ctx context.Context, m *Marketplace) (crawlFailure, bool, error) {
	var f crawlFailure
	key := cacheKey(m, "failure")
	data, err := c.redis.Client().Get(ctx, key).Bytes()
	ok, err := decode(key, data, err, &f)
	return f, ok, err
}

// SetFailure caches a failed crawl of m for the failure TTL.
func (c *Cache) SetFailure(ctx context.Context, m *Marketplace, f crawlFailure) error {
	key := cacheKey(m, "failure")
	data, err := json.Marshal(f)
	if err != nil {
		return fmt.Errorf("cache encode %q: %w", key, err)
	}
	if err := c.redis.Set(ctx, key, data, c.failureTTL); err != nil {
		return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// mget reads keys in one round trip. A missing key reads as "".
func (c *Cache) mget(ctx context.Context, keys []string) ([]string, error) {
	if len(keys) == 0 {
		return nil, nil
	}
	values, err := c.redis.Client().MGet(ctx, keys...).Result()
	if err != nil {
		return nil, fmt.Errorf("cache get %d keys: %w: %w", len(keys), storage.ErrRedisUnavailable, err)
	}
	out := make([]string, len(values))
	for i, v := range values {
		out[i], _ = v.(string)
	}
	return out, nil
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

func gzipJSON(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return gzipBytes(data)
}

// gzipWriters and gzipReaders reuse compressor and decompressor state, about
// 800 KiB and 40 KiB each, across fills and reads.
var (
	gzipWriters = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}
	gzipReaders sync.Pool
)

func gzipBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzipWriters.Get().(*gzip.Writer)
	defer gzipWriters.Put(zw)
	zw.Reset(&buf)
	if _, err := zw.Write(data); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// gunzip decompresses data into a buffer sized for size bytes, the file's
// size in the tree, so a read does not grow it.
func gunzip(data string, size int64) ([]byte, error) {
	zr, ok := gzipReaders.Get().(*gzip.Reader)
	var err error
	if ok {
		err = zr.Reset(strings.NewReader(data))
	} else {
		zr, err = gzip.NewReader(strings.NewReader(data))
	}
	if err != nil {
		return nil, err
	}
	defer gzipReaders.Put(zr)
	buf := bytes.NewBuffer(make([]byte, 0, size+bytes.MinRead))
	if _, err := buf.ReadFrom(zr); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
