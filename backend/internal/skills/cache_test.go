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
	case "SET":
		old, existed := f.vals[args[1]]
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

var testIndex = []indexedSkill{{SkillSummary: SkillSummary{Path: "skills/pdf", Name: "pdf"}, Size: 4, Files: []SkillFileInfo{{Path: "forms.md", Size: 5}}}}

// Each entry has its own key under the tenant, the commit's entries keep the
// commit retention, and the skill key holds every file compressed.
func TestCache_KeysAndTTLs(t *testing.T) {
	ctx := context.Background()
	cache, fake := newTestCache(t, time.Hour, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")

	head := marketplaceHead{Source: m.source(), SHA: testSHA, SkillCount: 1, RefETag: `"r"`}
	search := map[string][]string{"skills/pdf": {"pdf", "pdf", "", "use pypdf"}}
	if err := cache.SetCrawl(ctx, m, head, testIndex, search); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetFailure(ctx, m, crawlFailure{Source: m.source(), Transient: true}); err != nil {
		t.Fatal(err)
	}
	skill := skillContent{Skill: testIndex[0], Content: "body", Files: map[string]string{"forms.md": "forms"}}
	if err := cache.SetSkill(ctx, m, testSHA, "skills/pdf", skill); err != nil {
		t.Fatal(err)
	}

	want := map[string]time.Duration{
		"skills:tenant-a:team-skills:head":                             commitRetention * time.Hour,
		"skills:tenant-a:team-skills:index:" + testSHA:                 commitRetention * time.Hour,
		"skills:tenant-a:team-skills:search:" + testSHA:                commitRetention * time.Hour,
		"skills:tenant-a:team-skills:skill:" + testSHA + ":skills/pdf": commitRetention * time.Hour,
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
	if v := fake.vals["skills:tenant-a:team-skills:skill:"+testSHA+":skills/pdf"]; strings.Contains(v, "forms") {
		t.Error("the skill key is not compressed")
	}
	fake.mu.Unlock()

	if got, ok, err := cache.GetHead(ctx, m); err != nil || !ok || got != head {
		t.Errorf("GetHead = %+v, %v, %v", got, ok, err)
	}
	if got, ok, err := cache.GetIndex(ctx, m, testSHA); err != nil || !ok || len(got) != 1 || got[0].Size != 4 || len(got[0].Files) != 1 {
		t.Errorf("GetIndex = %+v, %v, %v", got, ok, err)
	}
	if got, ok, err := cache.GetSearch(ctx, m, testSHA); err != nil || !ok || got["skills/pdf"][3] != "use pypdf" {
		t.Errorf("GetSearch = %+v, %v, %v", got, ok, err)
	}
	if got, ok, err := cache.GetSkill(ctx, m, testSHA, "skills/pdf"); err != nil || !ok || got.Content != "body" || got.Files["forms.md"] != "forms" {
		t.Errorf("GetSkill = %+v, %v, %v", got, ok, err)
	}
	if f, ok, err := cache.GetFailure(ctx, m); err != nil || !ok || !f.Transient {
		t.Errorf("GetFailure = %+v, %v, %v", f, ok, err)
	}

	other := testMarketplace(t, "tenant-b", "team-skills")
	if _, ok, _ := cache.GetHead(ctx, other); ok {
		t.Error("another tenant read tenant-a's head")
	}
}

func TestCache_CorruptEntryIsAMiss(t *testing.T) {
	cache, fake := newTestCache(t, time.Hour, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")
	fake.mu.Lock()
	fake.vals["skills:tenant-a:team-skills:index:sha"] = "{not json"
	fake.vals["skills:tenant-a:team-skills:skill:sha:p"] = "not gzip"
	fake.mu.Unlock()
	if _, ok, err := cache.GetIndex(context.Background(), m, "sha"); ok || err != nil {
		t.Errorf("corrupt index = %v, %v, want a miss", ok, err)
	}
	if _, ok, err := cache.GetSkill(context.Background(), m, "sha", "p"); ok || err != nil {
		t.Errorf("corrupt skill = %v, %v, want a miss", ok, err)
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

	if _, _, err := cache.GetHead(context.Background(), m); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("GetHead with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if _, _, err := cache.GetSkill(context.Background(), m, "sha", "p"); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("GetSkill with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if err := cache.SetCrawl(context.Background(), m, marketplaceHead{}, nil, nil); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("SetCrawl with Redis down = %v, want ErrRedisUnavailable", err)
	}
}

// Skills count their stored bytes against the commit's budget in the head. A
// skill over it is not cached, and a cached skill expires with the head.
func TestCache_SkillBudget(t *testing.T) {
	ctx := context.Background()
	m := &Marketplace{TenantID: "example", Marketplace: marketplace.Marketplace{Slug: "team-skills"}}
	skills := map[string]skillContent{
		"a": {Content: strings.Repeat("a", 10)},
		"b": {Content: "b", Files: map[string]string{"x.md": "x"}},
		"c": {Content: "c"},
	}
	size := func(path string) int64 {
		data, err := gzipJSON(skills[path])
		if err != nil {
			t.Fatal(err)
		}
		return int64(len(data))
	}
	c, fake := newTestCache(t, time.Hour, time.Minute, size("a")+size("c"))

	for _, path := range []string{"a", "b", "c"} {
		if err := c.SetSkill(ctx, m, "sha", path, skills[path]); err != nil {
			t.Fatal(err)
		}
	}
	for path, want := range map[string]bool{"a": true, "b": false, "c": true} {
		if _, ok, _ := c.GetSkill(ctx, m, "sha", path); ok != want {
			t.Errorf("%s cached = %v, want %v", path, ok, want)
		}
	}
	head := cacheKey(m, "head")
	fake.mu.Lock()
	if got := fake.hashes[head][budgetField("sha")]; got != strconv.FormatInt(size("a")+size("c"), 10) {
		t.Errorf("budget used = %s, want the stored bytes of a and c", got)
	}
	fake.ttls[head] = 10 * time.Minute
	fake.mu.Unlock()

	if fits, err := c.Fits(ctx, m, "sha", 1, false); err != nil || fits {
		t.Errorf("Fits on a spent budget = %v, %v, want false", fits, err)
	}
	if fits, err := c.Fits(ctx, m, "other", 1, false); err != nil || !fits {
		t.Errorf("Fits on another commit = %v, %v, want true", fits, err)
	}

	// A skill filled twice, as by two replicas, is counted once.
	c.fileBudget = 1 << 20
	for range 2 {
		if err := c.SetSkill(ctx, m, "sha", "late", skills["c"]); err != nil {
			t.Fatal(err)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if got := fake.ttls[cacheKey(m, "skill", "sha", "late")]; got != 10*time.Minute {
		t.Errorf("skill TTL = %v, want the head's remaining 10m", got)
	}
	if got := fake.hashes[head][budgetField("sha")]; got != strconv.FormatInt(size("a")+2*size("c"), 10) {
		t.Errorf("budget used = %s, want the refilled skill counted once", got)
	}
}

// An unchanged commit resets the retention of its index, search and skill
// keys. A head for a new commit drops the old commit's budget.
func TestCache_KeepCommitResetsRetention(t *testing.T) {
	ctx := context.Background()
	c, fake := newTestCache(t, time.Hour, time.Minute, 1<<20)
	m := testMarketplace(t, "example", "team-skills")
	head := marketplaceHead{Source: m.source(), SHA: testSHA}
	if err := c.SetCrawl(ctx, m, head, testIndex, map[string][]string{}); err != nil {
		t.Fatal(err)
	}
	if err := c.SetSkill(ctx, m, testSHA, "skills/pdf", skillContent{Content: "body"}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	keys := []string{cacheKey(m, "head"), cacheKey(m, "index", testSHA), cacheKey(m, "search", testSHA), cacheKey(m, "skill", testSHA, "skills/pdf")}
	for _, key := range keys {
		fake.ttls[key] = time.Minute
	}
	fake.mu.Unlock()

	if err := c.KeepCommit(ctx, m, head, []indexedSkill{testIndex[0], {SkillSummary: SkillSummary{Path: "skills/uncached"}}}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	for _, key := range keys {
		if got := fake.ttls[key]; got != commitRetention*time.Hour {
			t.Errorf("%s TTL = %v, want the commit retention", key, got)
		}
	}
	if _, ok := fake.ttls[cacheKey(m, "skill", testSHA, "skills/uncached")]; ok {
		t.Error("an uncached skill key was created")
	}
	if fake.hashes[cacheKey(m, "head")][budgetField(testSHA)] == "" {
		t.Error("an unchanged commit lost its budget")
	}
	fake.ttls[cacheKey(m, "skill", testSHA, "skills/pdf")] = time.Minute
	fake.mu.Unlock()

	// A crawl of the same commit keeps its skills as long as their counter.
	if err := c.SetCrawl(ctx, m, head, testIndex, map[string][]string{}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	if got := fake.ttls[cacheKey(m, "skill", testSHA, "skills/pdf")]; got != commitRetention*time.Hour {
		t.Errorf("skill TTL after a crawl of the same commit = %v, want the commit retention", got)
	}
	fake.mu.Unlock()

	if err := c.SetCrawl(ctx, m, marketplaceHead{Source: m.source(), SHA: "new"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if fields := slices.Sorted(maps.Keys(fake.hashes[cacheKey(m, "head")])); !slices.Equal(fields, []string{headState}) {
		t.Errorf("head fields = %v, want the old commit's budget dropped", fields)
	}
}

// Bundled skills count against their own budget, apart from browsed skills,
// and a commit no longer served has its bundled keys shortened.
func TestCache_BundleBudget(t *testing.T) {
	ctx := context.Background()
	m := testMarketplace(t, "example", "team-skills")
	skill := skillContent{Content: strings.Repeat("a", 10)}
	data, err := gzipJSON(skillContent{Content: skill.Content, Bundled: true})
	if err != nil {
		t.Fatal(err)
	}
	c, fake := newTestCache(t, time.Hour, time.Minute, 1)
	c.bundleBudget = int64(len(data))

	if fits, err := c.Fits(ctx, m, "sha", int64(len(data)), true); err != nil || !fits {
		t.Errorf("bundled Fits with a spent browse budget = %v, %v, want true", fits, err)
	}
	for _, path := range []string{"a", "b"} {
		if err := c.SetBundledSkill(ctx, m, "sha", path, skill); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, _ := c.GetSkill(ctx, m, "sha", "a"); !ok {
		t.Error("a bundled skill within the bundle budget was not cached")
	}
	if _, ok, _ := c.GetSkill(ctx, m, "sha", "b"); ok {
		t.Error("a bundled skill past the bundle budget was cached")
	}
	if fits, err := c.Fits(ctx, m, "sha", 1, true); err != nil || fits {
		t.Errorf("bundled Fits on a spent bundle budget = %v, %v, want false", fits, err)
	}
	fake.mu.Lock()
	if got := fake.hashes[cacheKey(m, "head")][budgetField("sha")]; got != "" {
		t.Errorf("browse budget = %q, want bundled skills kept off it", got)
	}
	fake.mu.Unlock()

	// A browsed fill that replaces a bundled entry refunds the bundle counter.
	c.fileBudget = 1 << 20
	if err := c.SetSkill(ctx, m, "sha", "a", skill); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	browse, bundle := fake.hashes[cacheKey(m, "head")][budgetField("sha")], fake.hashes[cacheKey(m, "head")][bundleBudgetField("sha")]
	fake.mu.Unlock()
	if browse == "" || bundle != "0" {
		t.Errorf("after a browsed refill: browse %q, bundle %q, want the bytes moved to the browse counter", browse, bundle)
	}

	if err := c.ExpireSkills(ctx, m, "sha", []string{"a"}, staleCommitTTL); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if got := fake.ttls[cacheKey(m, "skill", "sha", "a")]; got != staleCommitTTL {
		t.Errorf("expired skill TTL = %v, want %v", got, staleCommitTTL)
	}
}
