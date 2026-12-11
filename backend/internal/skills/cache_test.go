package skills

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/runkora/kora/backend/internal/platform/storage"
)

// respServer answers the RESP commands the cache uses and records each key's
// TTL, like the fake in internal/platform/storage. A TTL of 0 is no expiry.
type respServer struct {
	mu   sync.Mutex
	vals map[string]string
	sets map[string]map[string]bool
	ttls map[string]time.Duration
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
			if _, ok := f.vals[key]; ok {
				delete(f.vals, key)
				delete(f.ttls, key)
				n++
			}
		}
		return fmt.Sprintf(":%d\r\n", n)
	case "SETNX":
		if _, ok := f.vals[args[1]]; ok {
			return ":0\r\n"
		}
		f.vals[args[1]], f.ttls[args[1]] = args[2], 0
		return ":1\r\n"
	case "SET":
		if _, ok := f.vals[args[1]]; ok && slices.ContainsFunc(args[3:], func(a string) bool { return strings.EqualFold(a, "NX") }) {
			return "$-1\r\n"
		}
		f.vals[args[1]], f.ttls[args[1]] = args[2], 0
		for i := 3; i < len(args)-1; i++ {
			if unit, ok := map[string]time.Duration{"EX": time.Second, "PX": time.Millisecond}[strings.ToUpper(args[i])]; ok {
				n, _ := strconv.Atoi(args[i+1])
				f.ttls[args[1]] = time.Duration(n) * unit
			}
		}
		return "+OK\r\n"
	case "PEXPIRE":
		_, isVal := f.vals[args[1]]
		_, isSet := f.sets[args[1]]
		if !isVal && !isSet {
			return ":0\r\n"
		}
		n, _ := strconv.Atoi(args[2])
		f.ttls[args[1]] = time.Duration(n) * time.Millisecond
		return ":1\r\n"
	case "SADD":
		if f.sets[args[1]] == nil {
			f.sets[args[1]] = map[string]bool{}
		}
		for _, m := range args[2:] {
			f.sets[args[1]][m] = true
		}
		return fmt.Sprintf(":%d\r\n", len(args)-2)
	case "SMISMEMBER":
		out := fmt.Sprintf("*%d\r\n", len(args)-2)
		for _, m := range args[2:] {
			if f.sets[args[1]][m] {
				out += ":1\r\n"
			} else {
				out += ":0\r\n"
			}
		}
		return out
	default:
		return "+OK\r\n"
	}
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
func newTestCache(t *testing.T, failureTTL time.Duration) (*Cache, *respServer) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	fake := &respServer{vals: map[string]string{}, sets: map[string]map[string]bool{}, ttls: map[string]time.Duration{}}
	go fake.serve(ln)
	return newCacheAt(t, ln.Addr().(*net.TCPAddr).Port, failureTTL), fake
}

func newCacheAt(t *testing.T, port int, failureTTL time.Duration) *Cache {
	t.Helper()
	cfg := &storage.RedisConfig{Host: "127.0.0.1", Port: port, MaxRetries: -1, DialTimeoutSeconds: 1, ReadTimeoutSeconds: 1, WriteTimeoutSeconds: 1, PoolSize: 2}
	rc, err := storage.NewRedis(context.Background(), cfg, discard())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = rc.Close() })
	return NewCache(rc, failureTTL)
}

var (
	testSummaries = []SkillSummary{{Path: "skills/pdf", Name: "pdf"}}
	testSkillMD   = manifestFile{SkillFileInfo: SkillFileInfo{Path: skillFileName, Size: 4}, SHA: blobSHA("body")}
	testForms     = manifestFile{SkillFileInfo: SkillFileInfo{Path: "forms.md", Size: 5}, SHA: blobSHA("forms")}
	testManifests = []skillManifest{{Files: []manifestFile{testSkillMD, testForms}}}
)

// Each entry has its own key under the tenant. The head has no TTL, content
// keys have the content TTL, and manifests and blobs are compressed.
func TestCache_KeysAndTTLs(t *testing.T) {
	ctx := context.Background()
	cache, fake := newTestCache(t, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")

	// A crawl stores its blobs for pendingTTL; storing the commit gives the
	// blobs its manifests list the content TTL, and leaves any other pending.
	stray := blobSHA("stray")
	if err := cache.SetBlobs(ctx, m.TenantID, map[string][]byte{testForms.SHA: []byte("forms"), stray: []byte("stray")}, pendingTTL); err != nil {
		t.Fatal(err)
	}
	head := marketplaceHead{Source: m.source(), SHA: testSHA, SkillCount: 1, RefETag: `"r"`}
	if err := cache.SetCommit(ctx, m, head, testSummaries, []string{"use pypdf"}, testManifests); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetFailure(ctx, m, crawlFailure{Source: m.source(), Transient: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.MarkEpoch(ctx, m.TenantID); err != nil {
		t.Fatal(err)
	}

	want := map[string]time.Duration{
		"skills:tenant-a:epoch":                                        0,
		"skills:tenant-a:blob:" + testForms.SHA:                        contentTTL,
		"skills:tenant-a:blob:" + stray:                                pendingTTL,
		"skills:tenant-a:team-skills:head":                             0,
		"skills:tenant-a:team-skills:summaries:" + testSHA:             contentTTL,
		"skills:tenant-a:team-skills:bodies:" + testSHA:                contentTTL,
		"skills:tenant-a:team-skills:skill:" + testSHA + ":skills/pdf": contentTTL,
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
	for _, key := range []string{"team-skills:skill:" + testSHA + ":skills/pdf", "blob:" + testForms.SHA} {
		if v := fake.vals["skills:tenant-a:"+key]; !strings.HasPrefix(v, "\x28\xb5\x2f\xfd") {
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
	if err != nil || len(got) != 2 || got[0] == nil || !slices.Equal(got[0].Files, testManifests[0].Files) || got[1] != nil {
		t.Errorf("GetManifests = %+v, %v", got, err)
	}
	missing := manifestFile{SHA: "missing"}
	contents, found, err := cache.GetBlobs(ctx, m.TenantID, []manifestFile{testForms, missing})
	if err != nil || !slices.Equal(contents, []string{"forms", ""}) || !slices.Equal(found, []bool{true, false}) {
		t.Errorf("GetBlobs = %q, %v, %v", contents, found, err)
	}
	if held, err := cache.HasBlobs(ctx, m.TenantID, []string{testForms.SHA, "missing"}); err != nil || !slices.Equal(held, []bool{true, false}) {
		t.Errorf("HasBlobs = %v, %v", held, err)
	}
	if f, ok, err := cache.GetFailure(ctx, m); err != nil || !ok || !f.Transient {
		t.Errorf("GetFailure = %+v, %v, %v", f, ok, err)
	}
}

// A tenant reads none of another tenant's keys, the same blob SHA included.
func TestCache_TenantIsolation(t *testing.T) {
	ctx := context.Background()
	cache, _ := newTestCache(t, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")
	if err := cache.SetCommit(ctx, m, marketplaceHead{Source: m.source(), SHA: testSHA}, testSummaries, []string{""}, testManifests); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetBlobs(ctx, m.TenantID, map[string][]byte{testForms.SHA: []byte("forms")}, contentTTL); err != nil {
		t.Fatal(err)
	}
	other := testMarketplace(t, "tenant-b", "team-skills")
	if _, ok, _ := cache.GetHead(ctx, other); ok {
		t.Error("another tenant read tenant-a's head")
	}
	if _, found, _ := cache.GetBlobs(ctx, other.TenantID, []manifestFile{testForms}); found[0] {
		t.Error("another tenant read tenant-a's blob")
	}
	if held, _ := cache.HasBlobs(ctx, other.TenantID, []string{testForms.SHA}); held[0] {
		t.Error("another tenant holds tenant-a's blob")
	}
	if set, _ := cache.MarkEpoch(ctx, m.TenantID); !set {
		t.Error("tenant-a's first epoch mark was not new")
	}
	if set, _ := cache.MarkEpoch(ctx, other.TenantID); !set {
		t.Error("tenant-b's epoch shares tenant-a's")
	}
}

// The blobs given to an agent are kept per tenant and agent, for the content TTL.
func TestCache_AgentBlobs(t *testing.T) {
	ctx := context.Background()
	cache, fake := newTestCache(t, time.Minute)
	if err := cache.RecordAgentBlobs(ctx, "tenant-a", "bot", []string{testForms.SHA}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		tenant, agent string
		want          bool
	}{{"tenant-a", "bot", true}, {"tenant-a", "other-bot", false}, {"tenant-b", "bot", false}} {
		got, err := cache.AgentHasBlobs(ctx, tc.tenant, tc.agent, []string{testForms.SHA, "missing"})
		if err != nil || !slices.Equal(got, []bool{tc.want, false}) {
			t.Errorf("%s/%s = %v, %v, want [%v false]", tc.tenant, tc.agent, got, err, tc.want)
		}
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	if got := fake.ttls["skills:tenant-a:agent:bot:blobs"]; got != contentTTL {
		t.Errorf("agent blobs TTL = %v, want %v", got, contentTTL)
	}
}

// One replica takes an ingest lock at a time, until it releases it.
func TestCache_Lock(t *testing.T) {
	ctx := context.Background()
	cache, fake := newTestCache(t, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")
	if ok, err := cache.Lock(ctx, m, testSHA, time.Minute); err != nil || !ok {
		t.Fatalf("first Lock = %v, %v", ok, err)
	}
	if ok, _ := cache.Lock(ctx, m, testSHA, time.Minute); ok {
		t.Error("a second Lock took a held lock")
	}
	fake.mu.Lock()
	if got := fake.ttls[cacheKey(m, "lock", testSHA)]; got != time.Minute {
		t.Errorf("lock TTL = %v, want 1m", got)
	}
	fake.mu.Unlock()
	if err := cache.Unlock(ctx, m, testSHA); err != nil {
		t.Fatal(err)
	}
	if ok, _ := cache.Lock(ctx, m, testSHA, time.Minute); !ok {
		t.Error("Lock after Unlock failed")
	}
}

// Refresh gives a commit's content keys and the blobs its manifests list a
// full content TTL.
func TestCache_Refresh(t *testing.T) {
	ctx := context.Background()
	c, fake := newTestCache(t, time.Minute)
	m := testMarketplace(t, "example", "team-skills")
	if err := c.SetCommit(ctx, m, marketplaceHead{Source: m.source(), SHA: testSHA}, testSummaries, []string{""}, testManifests); err != nil {
		t.Fatal(err)
	}
	if err := c.SetBlobs(ctx, m.TenantID, map[string][]byte{testForms.SHA: []byte("forms"), testSkillMD.SHA: []byte("body")}, contentTTL); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	for key := range fake.ttls {
		if fake.ttls[key] > 0 {
			fake.ttls[key] = time.Minute
		}
	}
	fake.mu.Unlock()
	if err := c.Refresh(ctx, m, testSHA, []string{"skills/pdf"}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, key := range []string{
		cacheKey(m, "summaries", testSHA), cacheKey(m, "bodies", testSHA), cacheKey(m, "skill", testSHA, "skills/pdf"),
		tenantKey(m.TenantID, "blob", testForms.SHA), tenantKey(m.TenantID, "blob", testSkillMD.SHA),
	} {
		if got := fake.ttls[key]; got != contentTTL {
			t.Errorf("%s TTL = %v, want %v", key, got, contentTTL)
		}
	}
}

// Supersede shortens a replaced commit's keys and the blobs the new commit
// does not hold to supersededTTL.
func TestCache_Supersede(t *testing.T) {
	ctx := context.Background()
	c, fake := newTestCache(t, time.Minute)
	m := testMarketplace(t, "example", "team-skills")
	if err := c.SetCommit(ctx, m, marketplaceHead{Source: m.source(), SHA: testSHA}, testSummaries, []string{""}, testManifests); err != nil {
		t.Fatal(err)
	}
	if err := c.SetBlobs(ctx, m.TenantID, map[string][]byte{testForms.SHA: []byte("forms"), testSkillMD.SHA: []byte("body")}, contentTTL); err != nil {
		t.Fatal(err)
	}
	if err := c.Supersede(ctx, m, testSHA, []string{"skills/pdf"}, map[string]bool{testForms.SHA: true}); err != nil {
		t.Fatal(err)
	}
	fake.mu.Lock()
	defer fake.mu.Unlock()
	for key, want := range map[string]time.Duration{
		cacheKey(m, "summaries", testSHA):              supersededTTL,
		cacheKey(m, "skill", testSHA, "skills/pdf"):    supersededTTL,
		tenantKey(m.TenantID, "blob", testSkillMD.SHA): supersededTTL,
		tenantKey(m.TenantID, "blob", testForms.SHA):   contentTTL,
	} {
		if got := fake.ttls[key]; got != want {
			t.Errorf("%s TTL = %v, want %v", key, got, want)
		}
	}
}

func TestCache_CorruptEntryIsAMiss(t *testing.T) {
	cache, fake := newTestCache(t, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")
	fake.mu.Lock()
	fake.vals["skills:tenant-a:team-skills:summaries:sha"] = "{not json"
	fake.vals["skills:tenant-a:team-skills:skill:sha:p"] = "not zstd"
	fake.vals["skills:tenant-a:blob:b"] = "not zstd"
	fake.mu.Unlock()
	ctx := context.Background()
	if _, ok, err := cache.GetCatalog(ctx, m, "sha"); ok || err != nil {
		t.Errorf("corrupt summaries = %v, %v, want a miss", ok, err)
	}
	if got, err := cache.GetManifests(ctx, m, "sha", []string{"p"}); err != nil || got[0] != nil {
		t.Errorf("corrupt manifest = %v, %v, want a miss", got, err)
	}
	if _, found, err := cache.GetBlobs(ctx, m.TenantID, []manifestFile{{SHA: "b"}}); err != nil || found[0] {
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
	cache := newCacheAt(t, port, time.Minute)
	m := testMarketplace(t, "tenant-a", "team-skills")
	ctx := context.Background()

	if _, _, err := cache.GetHead(ctx, m); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("GetHead with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if _, err := cache.GetManifests(ctx, m, "sha", []string{"p"}); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("GetManifests with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if _, _, err := cache.GetBlobs(ctx, m.TenantID, []manifestFile{testForms}); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("GetBlobs with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if err := cache.SetCommit(ctx, m, marketplaceHead{}, nil, nil, nil); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("SetCommit with Redis down = %v, want ErrRedisUnavailable", err)
	}
	if _, err := cache.Lock(ctx, m, "sha", time.Minute); !errors.Is(err, storage.ErrRedisUnavailable) {
		t.Errorf("Lock with Redis down = %v, want ErrRedisUnavailable", err)
	}
}

func TestCache_CatalogBodies(t *testing.T) {
	ctx := context.Background()
	c, fake := newTestCache(t, time.Minute)
	m := testMarketplace(t, "example", "team-skills")
	head := marketplaceHead{Source: m.source(), SHA: testSHA}
	if err := c.SetCommit(ctx, m, head, testSummaries, []string{""}, testManifests); err != nil {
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

// A dropped head stays marked for its TTL until a crawl stores a head again.
func TestCache_DropHead(t *testing.T) {
	ctx := context.Background()
	c, fake := newTestCache(t, time.Minute)
	m := testMarketplace(t, "example", "team-skills")
	head := marketplaceHead{Source: m.source(), SHA: testSHA}
	if err := c.SetCommit(ctx, m, head, testSummaries, []string{""}, testManifests); err != nil {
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
	if err := c.SetCommit(ctx, m, head, testSummaries, []string{""}, testManifests); err != nil {
		t.Fatal(err)
	}
	if dropped, err := c.Dropped(ctx, m); err != nil || dropped {
		t.Errorf("Dropped after a crawl = %v, %v, want false", dropped, err)
	}
}
