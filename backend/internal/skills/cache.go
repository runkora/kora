package skills

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/redis/go-redis/v9"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// Cache is the Redis skill cache. Every key holds one tenant's content:
//
//	skills:{tenant}:epoch                           set while Redis holds the tenant's keys
//	skills:{tenant}:blob:{blob sha}                 one zstd-compressed file
//	skills:{tenant}:agent:{agent}:blobs             set of the blob SHAs run resolutions gave the agent
//	skills:{tenant}:{slug}:head                     marketplaceHead, without TTL
//	skills:{tenant}:{slug}:summaries:{sha}          []SkillSummary in path order
//	skills:{tenant}:{slug}:bodies:{sha}             lowercased SKILL.md bodies in summaries order, NUL-separated
//	skills:{tenant}:{slug}:skill:{sha}:{path}       zstd-compressed skillManifest
//	skills:{tenant}:{slug}:lock:{sha}               the ingest of commit sha
//	skills:{tenant}:{slug}:failure                  crawlFailure (failure TTL)
//	skills:{tenant}:{slug}:dropped                  set while a refused credential or missing repository keeps the last commit unserved
//
// Content keys (blob, summaries, bodies, skill) expire contentTTL after a
// crawl or refresh last wrote them.
type Cache struct {
	redis      *storage.RedisClient
	failureTTL time.Duration
}

// NewCache returns a Cache whose failed crawls expire after failureTTL.
func NewCache(redis *storage.RedisClient, failureTTL time.Duration) *Cache {
	return &Cache{redis: redis, failureTTL: failureTTL}
}

// contentTTL is how long a tenant's content outlives its last crawl or refresh.
const contentTTL = 30 * 24 * time.Hour

func tenantKey(tenantID string, parts ...string) string {
	return "skills:" + tenantID + ":" + strings.Join(parts, ":")
}

func cacheKey(m *Marketplace, parts ...string) string {
	return tenantKey(m.TenantID, append([]string{m.Slug}, parts...)...)
}

// GetHead returns the served commit of m, if any.
func (c *Cache) GetHead(ctx context.Context, m *Marketplace) (marketplaceHead, bool, error) {
	var head marketplaceHead
	key := cacheKey(m, "head")
	data, err := c.redis.Client().Get(ctx, key).Bytes()
	ok, err := decode(key, data, err, &head)
	return head, ok, err
}

// SetHead stores the commit m serves.
func (c *Cache) SetHead(ctx context.Context, m *Marketplace, head marketplaceHead) error {
	key := cacheKey(m, "head")
	data, err := json.Marshal(head)
	if err != nil {
		return fmt.Errorf("cache encode %q: %w", key, err)
	}
	_, err = c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, key, data, 0)
		p.Del(ctx, cacheKey(m, "dropped"))
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache set %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// GetCatalog returns the summaries and SKILL.md bodies of m at sha prepared
// for listing and search, in one read, if the summaries are cached.
func (c *Cache) GetCatalog(ctx context.Context, m *Marketplace, sha string) (*catalog, bool, error) {
	keys := []string{cacheKey(m, "summaries", sha), cacheKey(m, "bodies", sha)}
	values, err := c.redis.Client().MGet(ctx, keys...).Result()
	if err != nil {
		return nil, false, fmt.Errorf("cache get %q: %w: %w", keys[0], storage.ErrRedisUnavailable, err)
	}
	list, _ := values[0].(string)
	var summaries []SkillSummary
	if list == "" || json.Unmarshal([]byte(list), &summaries) != nil {
		return nil, false, nil
	}
	// Without its bodies a catalog searches the title, name and description
	// only. A present key holds one body per skill, empty ones included.
	var bodies []string
	if joined, ok := values[1].(string); ok {
		bodies = strings.Split(joined, bodySeparator)
	}
	return newCatalog(summaries, bodies), true, nil
}

// bodySeparator joins the bodies in one key. A stored file never holds a NUL.
const bodySeparator = "\x00"

// SetCommit stores a crawl of m: its summaries, the lowercased SKILL.md
// bodies and the manifest of each skill, all in path order, gives the blobs
// the manifests list the content TTL, then stores its head. A reader that
// finds the head finds the rest.
func (c *Cache) SetCommit(ctx context.Context, m *Marketplace, head marketplaceHead, summaries []SkillSummary, bodies []string, manifests []skillManifest) error {
	list, err := json.Marshal(summaries)
	if err != nil {
		return fmt.Errorf("cache encode summaries: %w", err)
	}
	encoded := make([][]byte, len(manifests))
	for i, man := range manifests {
		if encoded[i], err = compressJSON(man); err != nil {
			return fmt.Errorf("cache encode manifest: %w", err)
		}
	}
	_, err = c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.Set(ctx, cacheKey(m, "summaries", head.SHA), list, contentTTL)
		p.Set(ctx, cacheKey(m, "bodies", head.SHA), strings.Join(bodies, bodySeparator), contentTTL)
		for i, data := range encoded {
			p.Set(ctx, cacheKey(m, "skill", head.SHA, summaries[i].Path), data, contentTTL)
			for _, f := range manifests[i].Files {
				p.PExpire(ctx, tenantKey(m.TenantID, "blob", f.SHA), contentTTL)
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache crawl %q: %w: %w", head.SHA, storage.ErrRedisUnavailable, err)
	}
	return c.SetHead(ctx, m, head)
}

// Refresh gives the summaries, bodies and manifests of m at sha, at paths,
// and the blobs those manifests list, a full content TTL.
func (c *Cache) Refresh(ctx context.Context, m *Marketplace, sha string, paths []string) error {
	manifests, err := c.GetManifests(ctx, m, sha, paths)
	if err != nil {
		return err
	}
	_, err = c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.PExpire(ctx, cacheKey(m, "summaries", sha), contentTTL)
		p.PExpire(ctx, cacheKey(m, "bodies", sha), contentTTL)
		for i, path := range paths {
			p.PExpire(ctx, cacheKey(m, "skill", sha, path), contentTTL)
			if manifests[i] != nil {
				for _, f := range manifests[i].Files {
					p.PExpire(ctx, tenantKey(m.TenantID, "blob", f.SHA), contentTTL)
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache refresh %q: %w: %w", sha, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// supersededTTL is how long the keys of a commit a newer one replaced are kept,
// for reads that resolved the old commit just before.
const supersededTTL = time.Hour

// Supersede shortens to supersededTTL the summaries, bodies and manifests of
// m at sha, at paths, and the blobs those manifests list that keep does not.
func (c *Cache) Supersede(ctx context.Context, m *Marketplace, sha string, paths []string, keep map[string]bool) error {
	manifests, err := c.GetManifests(ctx, m, sha, paths)
	if err != nil {
		return err
	}
	_, err = c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.PExpire(ctx, cacheKey(m, "summaries", sha), supersededTTL)
		p.PExpire(ctx, cacheKey(m, "bodies", sha), supersededTTL)
		for i, path := range paths {
			p.PExpire(ctx, cacheKey(m, "skill", sha, path), supersededTTL)
			if manifests[i] == nil {
				continue
			}
			for _, f := range manifests[i].Files {
				if !keep[f.SHA] {
					p.PExpire(ctx, tenantKey(m.TenantID, "blob", f.SHA), supersededTTL)
				}
			}
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache supersede %q: %w: %w", sha, storage.ErrRedisUnavailable, err)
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
		if raw, err := decompress(v, 0); err == nil && json.Unmarshal(raw, &man) == nil {
			out[i] = &man
		}
	}
	return out, nil
}

// existsBatch is the most EXISTS one pipeline sends, so a large commit does
// not hold every command in memory at once.
const existsBatch = 1000

// HasBlobs reports which of shas the tenant holds, in pipelines of existsBatch.
func (c *Cache) HasBlobs(ctx context.Context, tenantID string, shas []string) ([]bool, error) {
	out := make([]bool, len(shas))
	for start := 0; start < len(shas); start += existsBatch {
		batch := shas[start:min(start+existsBatch, len(shas))]
		cmds := make([]*redis.IntCmd, len(batch))
		_, err := c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
			for i, sha := range batch {
				cmds[i] = p.Exists(ctx, tenantKey(tenantID, "blob", sha))
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("cache check %d blobs: %w: %w", len(shas), storage.ErrRedisUnavailable, err)
		}
		for i, cmd := range cmds {
			out[start+i] = cmd.Val() > 0
		}
	}
	return out, nil
}

// GetBlobs returns the content of each file the tenant holds, in one read,
// and whether it was cached.
func (c *Cache) GetBlobs(ctx context.Context, tenantID string, files []manifestFile) ([]string, []bool, error) {
	keys := make([]string, len(files))
	for i, f := range files {
		keys[i] = tenantKey(tenantID, "blob", f.SHA)
	}
	values, err := c.mget(ctx, keys)
	if err != nil {
		return nil, nil, err
	}
	found := make([]bool, len(files))
	for i, v := range values {
		if v == "" {
			continue
		}
		raw, err := decompress(v, files[i].Size)
		values[i], found[i] = string(raw), err == nil
	}
	return values, found, nil
}

// pendingTTL is how long the blobs of a crawl that has not stored its head
// are kept: long enough for a retry to reuse them, short enough that a crawl
// that keeps failing cannot hold Redis past the tenant's budget.
const pendingTTL = time.Hour

// SetBlobs stores files of the tenant by Git blob SHA for ttl, in one round trip.
func (c *Cache) SetBlobs(ctx context.Context, tenantID string, blobs map[string][]byte, ttl time.Duration) error {
	if len(blobs) == 0 {
		return nil
	}
	_, err := c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		for sha, data := range blobs {
			p.Set(ctx, tenantKey(tenantID, "blob", sha), compress(data), ttl)
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache set %d blobs: %w: %w", len(blobs), storage.ErrRedisUnavailable, err)
	}
	return nil
}

// Lock takes the ingest of commit sha of m for ttl. It reports false when
// another replica holds it.
func (c *Cache) Lock(ctx context.Context, m *Marketplace, sha string, ttl time.Duration) (bool, error) {
	key := cacheKey(m, "lock", sha)
	ok, err := c.redis.Client().SetNX(ctx, key, "1", ttl).Result()
	if err != nil {
		return false, fmt.Errorf("cache lock %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return ok, nil
}

// Unlock releases the ingest of commit sha of m.
func (c *Cache) Unlock(ctx context.Context, m *Marketplace, sha string) error {
	if err := c.redis.Delete(ctx, cacheKey(m, "lock", sha)); err != nil {
		return fmt.Errorf("cache unlock: %w: %w", storage.ErrRedisUnavailable, err)
	}
	return nil
}

// RecordAgentBlobs adds shas to the blobs agent of the tenant may read, and
// gives the set the content TTL.
func (c *Cache) RecordAgentBlobs(ctx context.Context, tenantID, agent string, shas []string) error {
	if len(shas) == 0 {
		return nil
	}
	key := tenantKey(tenantID, "agent", agent, "blobs")
	members := make([]any, len(shas))
	for i, sha := range shas {
		members[i] = sha
	}
	_, err := c.redis.Client().Pipelined(ctx, func(p redis.Pipeliner) error {
		p.SAdd(ctx, key, members...)
		p.PExpire(ctx, key, contentTTL)
		return nil
	})
	if err != nil {
		return fmt.Errorf("cache record %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return nil
}

// AgentHasBlobs reports which of shas a run resolution gave agent of the tenant.
func (c *Cache) AgentHasBlobs(ctx context.Context, tenantID, agent string, shas []string) ([]bool, error) {
	if len(shas) == 0 {
		return nil, nil
	}
	key := tenantKey(tenantID, "agent", agent, "blobs")
	members := make([]any, len(shas))
	for i, sha := range shas {
		members[i] = sha
	}
	got, err := c.redis.Client().SMIsMember(ctx, key, members...).Result()
	if err != nil {
		return nil, fmt.Errorf("cache check %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return got, nil
}

// MarkEpoch sets the tenant's epoch and reports whether it was missing, which
// means Redis lost the tenant's keys since the last mark.
func (c *Cache) MarkEpoch(ctx context.Context, tenantID string) (bool, error) {
	key := tenantKey(tenantID, "epoch")
	set, err := c.redis.Client().SetNX(ctx, key, "1", 0).Result()
	if err != nil {
		return false, fmt.Errorf("cache epoch %q: %w: %w", key, storage.ErrRedisUnavailable, err)
	}
	return set, nil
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

func compressJSON(value any) ([]byte, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return compress(data), nil
}

// zstdEncoder and zstdDecoder are shared by every crawl and read; both are
// safe for concurrent use.
var (
	zstdEncoder, _ = zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	zstdDecoder, _ = zstd.NewReader(nil, zstd.WithDecoderConcurrency(0), zstd.WithDecoderMaxMemory(maxBlobBytes))
)

// maxBlobBytes bounds what one cached entry decompresses to.
const maxBlobBytes = 64 << 20

func compress(data []byte) []byte {
	return zstdEncoder.EncodeAll(data, nil)
}

// decompress decodes data into a buffer sized for size bytes, the file's size
// in the tree, so a read does not grow it.
func decompress(data string, size int64) ([]byte, error) {
	return zstdDecoder.DecodeAll([]byte(data), make([]byte, 0, size))
}
