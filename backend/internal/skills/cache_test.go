package skills

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/marketplace"
	"github.com/runkora/kora/backend/internal/platform/storage"
)

// respServer answers the RESP commands the cache uses and records each key's
// TTL, like the fake in internal/platform/storage.
type respServer struct {
	mu     sync.Mutex
	vals   map[string]string
	hashes map[string]map[string]string
	ttls   map[string]time.Duration
}

func (f *respServer) serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go func() {
			defer func() { _ = conn.Close() }()
			rd := bufio.NewReader(conn)
			for {
				args, err := readRESP(rd)
				if err != nil {
					return
				}
				_, _ = conn.Write([]byte(f.reply(args)))
			}
		}()
	}
}

func bulk(v string) string { return fmt.Sprintf("$%d\r\n%s\r\n", len(v), v) }

func (f *respServer) reply(args []string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch strings.ToUpper(args[0]) {
	case "HELLO":
		return "-ERR unknown command 'HELLO'\r\n"
	case "PING":
		return "+PONG\r\n"
	case "GET":
		v, ok := f.vals[args[1]]
		if !ok {
			return "$-1\r\n"
		}
		return bulk(v)
	case "MGET":
		out := fmt.Sprintf("*%d\r\n", len(args)-1)
		for _, key := range args[1:] {
			if v, ok := f.vals[key]; ok {
				out += bulk(v)
			} else {
				out += "$-1\r\n"
			}
		}
		return out
	case "EXISTS":
		n := 0
		for _, key := range args[1:] {
			if _, ok := f.vals[key]; ok {
				n++
			}
		}
		return fmt.Sprintf(":%d\r\n", n)
	case "DEL":
		n := 0
		for _, key := range args[1:] {
			_, isVal := f.vals[key]
			_, isHash := f.hashes[key]
			if isVal || isHash {
				delete(f.vals, key)
				delete(f.hashes, key)
				delete(f.ttls, key)
				n++
			}
		}
		return fmt.Sprintf(":%d\r\n", n)
	case "SET":
		old, existed := f.vals[args[1]]
		if existed && slices.ContainsFunc(args[3:], func(a string) bool { return strings.EqualFold(a, "NX") }) {
			return "$-1\r\n"
		}
		f.vals[args[1]] = args[2]
		f.ttls[args[1]] = 0
		get := false
		for i := 3; i < len(args); i++ {
			switch strings.ToUpper(args[i]) {
			case "GET":
				get = true
			case "EX", "PX":
				n, _ := strconv.Atoi(args[i+1])
				unit := time.Second
				if strings.EqualFold(args[i], "PX") {
					unit = time.Millisecond
				}
				f.ttls[args[1]] = time.Duration(n) * unit
				i++
			}
		}
		switch {
		case !get:
			return "+OK\r\n"
		case existed:
			return bulk(old)
		default:
			return "$-1\r\n"
		}
	case "HGET":
		v, ok := f.hashes[args[1]][args[2]]
		if !ok {
			return "$-1\r\n"
		}
		return bulk(v)
	case "HSET":
		f.hash(args[1])[args[2]] = args[3]
		return ":1\r\n"
	case "HDEL":
		for _, field := range args[2:] {
			delete(f.hashes[args[1]], field)
		}
		return fmt.Sprintf(":%d\r\n", len(args)-2)
	case "HKEYS":
		keys := slices.Sorted(maps.Keys(f.hashes[args[1]]))
		out := fmt.Sprintf("*%d\r\n", len(keys))
		for _, k := range keys {
			out += bulk(k)
		}
		return out
	case "HINCRBY":
		n, _ := strconv.Atoi(args[3])
		v, _ := strconv.Atoi(f.hash(args[1])[args[2]])
		f.hashes[args[1]][args[2]] = strconv.Itoa(v + n)
		return fmt.Sprintf(":%d\r\n", v+n)
	case "PEXPIRE":
		_, isVal := f.vals[args[1]]
		_, isHash := f.hashes[args[1]]
		if !isVal && !isHash {
			return ":0\r\n"
		}
		n, _ := strconv.Atoi(args[2])
		f.ttls[args[1]] = time.Duration(n) * time.Millisecond
		return ":1\r\n"
	case "PTTL":
		ttl, ok := f.ttls[args[1]]
		if !ok || ttl == 0 {
			return ":-1\r\n"
		}
		return fmt.Sprintf(":%d\r\n", ttl.Milliseconds())
	default:
		return "+OK\r\n"
	}
}

func (f *respServer) hash(key string) map[string]string {
	if f.hashes[key] == nil {
		f.hashes[key] = map[string]string{}
	}
	return f.hashes[key]
}

func readRESP(rd *bufio.Reader) ([]string, error) {
	line, err := rd.ReadString('\n')
	if err != nil {
		return nil, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "*")))
	if err != nil || n < 1 {
		return nil, fmt.Errorf("bad command header %q", line)
	}
	args := make([]string, 0, n)
	for range n {
		head, err := rd.ReadString('\n')
		if err != nil {
			return nil, err
		}
		size, _ := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(head, "$")))
		buf := make([]byte, size+2)
		if _, err := io.ReadFull(rd, buf); err != nil {
			return nil, err
		}
		args = append(args, string(buf[:size]))
	}
	return args, nil
}

// newTestCache returns a Cache on a fake Redis, and the fake.
func newTestCache(t *testing.T, ttl, failureTTL time.Duration, fileBudget ...int64) (*Cache, *respServer) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	fake := &respServer{vals: map[string]string{}, hashes: map[string]map[string]string{}, ttls: map[string]time.Duration{}}
	go fake.serve(ln)
	c := newCacheAt(t, ln.Addr().(*net.TCPAddr).Port, ttl, failureTTL)
	if len(fileBudget) > 0 {
		c.fileBudget = fileBudget[0]
	}
	return c, fake
}

func newCacheAt(t *testing.T, port int, ttl, failureTTL time.Duration) *Cache {
	t.Helper()
	cfg := &storage.RedisConfig{Host: "127.0.0.1", Port: port, MaxRetries: -1, DialTimeoutSeconds: 1, ReadTimeoutSeconds: 1, WriteTimeoutSeconds: 1, PoolSize: 2}
	rc, err := storage.NewRedis(context.Background(), cfg, discard())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rc.Close() })
	return NewCache(rc, ttl, failureTTL, 0, 0)
}

var (
	testSummaries = []SkillSummary{{Path: "skills/pdf", Name: "pdf"}}
	testForms     = manifestFile{SkillFileInfo: SkillFileInfo{Path: "forms.md", Size: 5}, SHA: blobSHA("forms")}
	testManifests = []skillManifest{{Content: "body", Files: []manifestFile{testForms}}}
)

// Each entry has its own key under the tenant, the commit's entries keep the
// commit retention, and manifests and blobs are compressed.
func TestCache_KeysAndTTLs(t *testing.T) {
	ctx := context.Background()
	cache, fake := newTestCache(t, time.Hour, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")

	head := marketplaceHead{Source: m.source(), SHA: testSHA, SkillCount: 1, RefETag: `"r"`}
	if err := cache.SetCrawl(ctx, m, head, testSummaries, []string{"use pypdf"}, testManifests); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetFailure(ctx, m, crawlFailure{Source: m.source(), Transient: true}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetBlob(ctx, m, testSHA, testForms, "forms", false); err != nil {
		t.Fatal(err)
	}

	want := map[string]time.Duration{
		"skills:tenant-a:team-skills:head":                             commitRetention * time.Hour,
		"skills:tenant-a:team-skills:summaries:" + testSHA:             commitRetention * time.Hour,
		"skills:tenant-a:team-skills:bodies:" + testSHA:                commitRetention * time.Hour,
		"skills:tenant-a:team-skills:skill:" + testSHA + ":skills/pdf": commitRetention * time.Hour,
		"skills:tenant-a:team-skills:blob:" + testForms.SHA:            commitRetention * time.Hour,
		"skills:tenant-a:team-skills:failure":                          time.Minute,
	}
	fake.mu.Lock()
	for key, ttl := range want {
		if got, ok := fake.ttls[key]; !ok || got != ttl {
			t.Errorf("%s TTL = %v (set %v), want %v", key, got, ok, ttl)
		}
	}
	if len(fake.ttls) != len(want) {
		t.Errorf("keys = %v, want only the tenant-scoped keys", fake.ttls)
	}
	for _, key := range []string{"skill:" + testSHA + ":skills/pdf", "blob:" + testForms.SHA} {
		if v := fake.vals["skills:tenant-a:team-skills:"+key]; !strings.HasPrefix(v, "\x28\xb5\x2f\xfd") {
			t.Errorf("%s is not zstd-compressed", key)
		}
	}
	fake.mu.Unlock()

	if got, ok, err := cache.GetHead(ctx, m); err != nil || !ok || got != head {
		t.Errorf("GetHead = %+v, %v, %v", got, ok, err)
	}
	if got, ok, err := cache.GetCatalog(ctx, m, testSHA); err != nil || !ok || len(got.skills) != 1 || got.skills[0].Name != "pdf" || !slices.Equal(got.bodies, []string{"use pypdf"}) {
		t.Errorf("GetCatalog = %+v, %v, %v", got, ok, err)
	}
	got, err := cache.GetManifests(ctx, m, testSHA, []string{"skills/pdf", "skills/missing"})
	if err != nil || len(got) != 2 || got[0] == nil || got[0].Content != "body" || len(got[0].Files) != 1 || got[0].Files[0] != testForms || got[1] != nil {
		t.Errorf("GetManifests = %+v, %v", got, err)
	}
	missing := manifestFile{SHA: "missing"}
	contents, found, err := cache.GetBlobs(ctx, m, []manifestFile{testForms, missing})
	if err != nil || !slices.Equal(contents, []string{"forms", ""}) || !slices.Equal(found, []bool{true, false}) {
		t.Errorf("GetBlobs = %q, %v, %v", contents, found, err)
	}
	if f, ok, err := cache.GetFailure(ctx, m); err != nil || !ok || !f.Transient {
		t.Errorf("GetFailure = %+v, %v, %v", f, ok, err)
	}

	other := testMarketplace(t, "tenant-b", "team-skills")
	if _, ok, _ := cache.GetHead(ctx, other); ok {
		t.Error("another tenant read tenant-a's head")
	}
	if _, found, _ := cache.GetBlobs(ctx, other, []manifestFile{testForms}); found[0] {
		t.Error("another tenant read tenant-a's blob")
	}
}

func TestCache_CorruptEntryIsAMiss(t *testing.T) {
	cache, fake := newTestCache(t, time.Hour, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")
	fake.mu.Lock()
	fake.vals["skills:tenant-a:team-skills:summaries:sha"] = "{not json"
	fake.vals["skills:tenant-a:team-skills:skill:sha:p"] = "not gzip"
	fake.vals["skills:tenant-a:team-skills:blob:b"] = "not gzip"
	fake.mu.Unlock()
	ctx := context.Background()
	if _, ok, err := cache.GetCatalog(ctx, m, "sha"); ok || err != nil {
		t.Errorf("corrupt summaries = %v, %v, want a miss", ok, err)
	}
	if got, err := cache.GetManifests(ctx, m, "sha", []string{"p"}); err != nil || got[0] != nil {
		t.Errorf("corrupt manifest = %v, %v, want a miss", got, err)
	}
	if _, found, err := cache.GetBlobs(ctx, m, []manifestFile{{SHA: "b"}}); err != nil || found[0] {
		t.Errorf("corrupt blob = %v, %v, want a miss", found, err)
	}
}

func TestCache_RedisErrorIsWrapped(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	cache := newCacheAt(t, port, time.Hour, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")
	ctx := context.Background()

	if _, _, err := cache.GetHead(ctx, m); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("GetHead with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if _, err := cache.GetManifests(ctx, m, "sha", []string{"p"}); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("GetManifests with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if _, _, err := cache.GetBlobs(ctx, m, []manifestFile{testForms}); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("GetBlobs with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if err := cache.SetCrawl(ctx, m, marketplaceHead{}, nil, nil, nil); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("SetCrawl with Redis down = %v, want ErrRedisUnavailable", err)
	}
}

// Blobs count their stored bytes against the commit's budget in the head. A
// blob over it is not cached. A blob already stored, by this commit or
// another, is kept and counted once.
func TestCache_BlobBudget(t *testing.T) {
	ctx := context.Background()
	m := &Marketplace{TenantID: "example", Marketplace: marketplace.Marketplace{Slug: "team-skills"}}
	contents := map[string]string{"a": strings.Repeat("a", 10), "b": "b is longer than c", "c": "c"}
	files := map[string]manifestFile{}
	size := map[string]int64{}
	for name, content := range contents {
		files[name] = manifestFile{SkillFileInfo: SkillFileInfo{Path: name, Size: int64(len(content))}, SHA: blobSHA(content)}
		size[name] = int64(len(compress([]byte(content))))
	}
	c, fake := newTestCache(t, time.Hour, time.Minute, size["a"]+size["c"])

	for _, name := range []string{"a", "b", "c"} {
		if err := c.SetBlob(ctx, m, "sha", files[name], contents[name], false); err != nil {
			t.Fatal(err)
		}
	}
	_, found, err := c.GetBlobs(ctx, m, []manifestFile{files["a"], files["b"], files["c"]})
	if err != nil || !slices.Equal(found, []bool{true, false, true}) {
		t.Errorf("cached = %v, %v, want a and c, b over the budget", found, err)
	}
	head := cacheKey(m, "head")
	fake.mu.Lock()
	if got := fake.hashes[head][budgetField("sha")]; got != strconv.FormatInt(size["a"]+size["c"], 10) {
		t.Errorf("budget used = %s, want the stored bytes of a and c", got)
	}
	if _, ok := fake.vals[cacheKey(m, "blob", files["b"].SHA)]; ok {
		t.Error("the blob over the budget was left in Redis")
	}
	fake.ttls[cacheKey(m, "blob", files["a"].SHA)] = time.Minute
	fake.mu.Unlock()

	// The same file at a new commit, or filled again, is not charged again and
	// lives as long as the commit that reuses it.
	for _, sha := range []string{"sha", "next"} {
		if err := c.SetBlob(ctx, m, sha, files["a"], contents["a"], true); err != nil {
			t.Fatal(err)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if got := fake.hashes[head][budgetField("sha")]; got != strconv.FormatInt(size["a"]+size["c"], 10) {
		t.Errorf("budget used = %s, want a refilled blob counted once", got)
	}
	for _, field := range []string{bundleBudgetField("sha"), bundleBudgetField("next"), budgetField("next")} {
		if got := fake.hashes[head][field]; got != "" {
			t.Errorf("%s = %q, want a shared blob charged to no other counter", field, got)
		}
	}
	if got := fake.ttls[cacheKey(m, "blob", files["a"].SHA)]; got != commitRetention*time.Hour {
		t.Errorf("reused blob TTL = %v, want the commit retention", got)
	}
}

// No blob outlives the head that holds its counter: a charge gives a head
// without a lifetime one, and a blob gets at most the head's remaining lifetime.
func TestCache_BlobNeverOutlivesItsCounter(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	c, fake := newTestCache(t, time.Hour, time.Minute, 1<<20)
	head := cacheKey(m, "head")
	file := func(name string) manifestFile {
		return manifestFile{SkillFileInfo: SkillFileInfo{Path: name, Size: int64(len(name))}, SHA: blobSHA(name)}
	}

	if err := c.SetBlob(ctx, m, "sha", file("a"), "a", false); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	if got := fake.ttls[head]; got != commitRetention*time.Hour {
		t.Errorf("head created by a charge has TTL %v, want the commit retention", got)
	}
	if got := fake.ttls[cacheKey(m, "blob", file("a").SHA)]; got != commitRetention*time.Hour {
		t.Errorf("blob TTL = %v, want the head's", got)
	}
	fake.ttls[head] = 10 * time.Minute
	fake.mu.Unlock()

	if err := c.SetBlob(ctx, m, "sha", file("b"), "b", false); err != nil {
		t.Fatal(err)
	}
	// A blob already stored is kept no longer than the head either.
	if err := c.SetBlob(ctx, m, "sha", file("a"), "a", true); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	for _, name := range []string{"a", "b"} {
		if got := fake.ttls[cacheKey(m, "blob", file(name).SHA)]; got > 10*time.Minute {
			t.Errorf("blob %s TTL = %v, want at most the head's remaining 10m", name, got)
		}
	}
	// A head that lost its lifetime gets one back with the next charge.
	fake.ttls[head] = 0
	fake.mu.Unlock()
	if err := c.SetBlob(ctx, m, "sha", file("c"), "c", false); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if got := fake.ttls[head]; got <= 0 || got > commitRetention*time.Hour {
		t.Errorf("head TTL after a charge = %v, want a lifetime no longer than the retention", got)
	}
}

// A one-skill commit with an empty body reads back with its bodies, and one
// whose bodies key is gone reads back without.
func TestCache_CatalogBodies(t *testing.T) {
	ctx := context.Background()
	c, fake := newTestCache(t, time.Hour, time.Minute)
	m := testMarketplace(t, "example", "team-skills")
	head := marketplaceHead{Source: m.source(), SHA: testSHA}
	if err := c.SetCrawl(ctx, m, head, testSummaries, []string{""}, testManifests); err != nil {
		t.Fatal(err)
	}
	if got, ok, err := c.GetCatalog(ctx, m, testSHA); err != nil || !ok || got.bodies == nil {
		t.Errorf("GetCatalog with an empty body = %+v, %v, %v, want its bodies", got, ok, err)
	}
	fake.mu.Lock()
	delete(fake.vals, cacheKey(m, "bodies", testSHA))
	fake.mu.Unlock()
	if got, ok, err := c.GetCatalog(ctx, m, testSHA); err != nil || !ok || got.bodies != nil {
		t.Errorf("GetCatalog without bodies = %+v, %v, %v, want none", got, ok, err)
	}
}

// An empty blob, the mark of a file that is gone, reads back as cached.
func TestCache_EmptyBlobIsCached(t *testing.T) {
	ctx := context.Background()
	c, _ := newTestCache(t, time.Hour, time.Minute)
	m := testMarketplace(t, "example", "team-skills")
	gone := manifestFile{SkillFileInfo: SkillFileInfo{Path: "bin.json", Size: 2}, SHA: "gone"}
	if err := c.SetBlob(ctx, m, "sha", gone, "", false); err != nil {
		t.Fatal(err)
	}
	contents, found, err := c.GetBlobs(ctx, m, []manifestFile{gone})
	if err != nil || !found[0] || contents[0] != "" {
		t.Errorf("GetBlobs = %q, %v, %v, want an empty cached blob", contents, found, err)
	}
}

// A dropped head stays marked for its TTL until a crawl stores a head again.
func TestCache_DropHead(t *testing.T) {
	ctx := context.Background()
	c, fake := newTestCache(t, time.Hour, time.Minute)
	m := testMarketplace(t, "example", "team-skills")
	head := marketplaceHead{Source: m.source(), SHA: testSHA}
	if err := c.SetCrawl(ctx, m, head, testSummaries, []string{""}, testManifests); err != nil {
		t.Fatal(err)
	}
	if err := c.DropHead(ctx, m, 13*time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := c.GetHead(ctx, m); ok {
		t.Error("the dropped head is still cached")
	}
	fake.mu.Lock()
	if got := fake.ttls[cacheKey(m, "dropped")]; got != 13*time.Hour {
		t.Errorf("dropped TTL = %v, want 13h", got)
	}
	fake.mu.Unlock()
	if dropped, err := c.Dropped(ctx, m); err != nil || !dropped {
		t.Errorf("Dropped = %v, %v, want true", dropped, err)
	}
	if err := c.SetCrawl(ctx, m, head, testSummaries, []string{""}, testManifests); err != nil {
		t.Fatal(err)
	}
	if dropped, err := c.Dropped(ctx, m); err != nil || dropped {
		t.Errorf("Dropped after a crawl = %v, %v, want false", dropped, err)
	}
}

// Bundled files count against their own budget, apart from browsed files.
func TestCache_BundleBudget(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	content := strings.Repeat("a", 10)
	data := compress([]byte(content))
	c, fake := newTestCache(t, time.Hour, time.Minute, 1)
	c.bundleBudget = int64(len(data))
	a := manifestFile{SkillFileInfo: SkillFileInfo{Path: "a", Size: 10}, SHA: "a"}
	b := manifestFile{SkillFileInfo: SkillFileInfo{Path: "b", Size: 10}, SHA: "b"}
	for _, f := range []manifestFile{a, b} {
		if err := c.SetBlob(ctx, m, "sha", f, content, true); err != nil {
			t.Fatal(err)
		}
	}
	if _, found, _ := c.GetBlobs(ctx, m, []manifestFile{a, b}); !slices.Equal(found, []bool{true, false}) {
		t.Errorf("cached = %v, want a within the bundle budget and b past it", found)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if got := fake.hashes[cacheKey(m, "head")][budgetField("sha")]; got != "" {
		t.Errorf("browse budget = %q, want bundled files kept off it", got)
	}
}

// An unchanged commit resets the retention of its summaries, bodies, manifests
// and their blobs. A head for a new commit drops the old commit's budget.
func TestCache_KeepCommitResetsRetention(t *testing.T) {
	ctx := context.Background()
	c, fake := newTestCache(t, time.Hour, time.Minute, 1<<20)
	m := testMarketplace(t, "example", "team-skills")
	head := marketplaceHead{Source: m.source(), SHA: testSHA}
	if err := c.SetCrawl(ctx, m, head, testSummaries, []string{""}, testManifests); err != nil {
		t.Fatal(err)
	}
	if err := c.SetBlob(ctx, m, testSHA, testForms, "forms", false); err != nil {
		t.Fatal(err)
	}
	keys := []string{
		cacheKey(m, "head"), cacheKey(m, "summaries", testSHA), cacheKey(m, "bodies", testSHA),
		cacheKey(m, "skill", testSHA, "skills/pdf"), cacheKey(m, "blob", testForms.SHA),
	}
	fake.mu.Lock()
	for _, key := range keys {
		fake.ttls[key] = time.Minute
	}
	fake.mu.Unlock()

	if err := c.KeepCommit(ctx, m, head, []string{"skills/pdf", "skills/uncached"}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	for _, key := range keys {
		if got := fake.ttls[key]; got != commitRetention*time.Hour {
			t.Errorf("%s TTL = %v, want the commit retention", key, got)
		}
	}
	if _, ok := fake.ttls[cacheKey(m, "skill", testSHA, "skills/uncached")]; ok {
		t.Error("an uncached manifest key was created")
	}
	if fake.hashes[cacheKey(m, "head")][budgetField(testSHA)] == "" {
		t.Error("an unchanged commit lost its budget")
	}
	fake.mu.Unlock()

	if err := c.SetCrawl(ctx, m, marketplaceHead{Source: m.source(), SHA: "new"}, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.ExpireBlobs(ctx, m, []string{testForms.SHA}, staleCommitTTL); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fields := slices.Sorted(maps.Keys(fake.hashes[cacheKey(m, "head")])); !slices.Equal(fields, []string{headState}) {
		t.Errorf("head fields = %v, want the old commit's budget dropped", fields)
	}
	if got := fake.ttls[cacheKey(m, "blob", testForms.SHA)]; got != staleCommitTTL {
		t.Errorf("expired blob TTL = %v, want %v", got, staleCommitTTL)
	}
}
