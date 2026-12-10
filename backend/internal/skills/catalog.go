package skills

import (
	"strings"
	"sync"
)

// catalog is one crawl of a Marketplace decoded for listing: its skills in
// path order and the lowercased fields a search matches.
type catalog struct {
	index  []indexedSkill
	byPath map[string]int
	// titles and fields hold each skill's lowercased title, and its title,
	// name and description, the sort key and the search fields.
	titles []string
	fields []string
	size   int64
}

// newCatalog prepares index once for every request that lists it.
func newCatalog(index []indexedSkill) *catalog {
	c := &catalog{index: index, byPath: make(map[string]int, len(index)), titles: make([]string, len(index)), fields: make([]string, len(index))}
	for i, s := range index {
		c.byPath[s.Path] = i
		c.titles[i] = strings.ToLower(s.Title)
		c.fields[i] = c.titles[i] + bodySeparator + strings.ToLower(s.Name+bodySeparator+s.Description)
		// Every string is held twice, as read and lowercased, beside the slice and map entries.
		c.size += int64(2*(len(s.Path)+len(s.Name)+len(s.Title)+len(s.Description)) + 64*len(s.Files) + 256)
	}
	return c
}

// matches reports whether skill i holds query, lowercased, in its title, name,
// description or body. bodies is nil when they could not be read.
func (c *catalog) matches(i int, bodies []string, query string) bool {
	return strings.Contains(c.fields[i], query) || (i < len(bodies) && strings.Contains(bodies[i], query))
}

// find returns the skill at path.
func (c *catalog) find(path string) (indexedSkill, bool) {
	i, ok := c.byPath[path]
	if !ok {
		return indexedSkill{}, false
	}
	return c.index[i], true
}

// catalogCache holds the catalogs of recent crawls in memory. A crawl never
// changes once stored, so an entry is never stale; the oldest are dropped past
// maxBytes.
type catalogCache struct {
	mu       sync.Mutex
	maxBytes int64
	bytes    int64
	entries  map[string]*catalog
	order    []string
}

func newCatalogCache(maxBytes int64) *catalogCache {
	return &catalogCache{maxBytes: maxBytes, entries: map[string]*catalog{}}
}

func (c *catalogCache) get(key string) (*catalog, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	cat, ok := c.entries[key]
	return cat, ok
}

func (c *catalogCache) put(key string, cat *catalog) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; ok || cat.size > c.maxBytes {
		return
	}
	for c.bytes+cat.size > c.maxBytes {
		oldest := c.order[0]
		c.order = c.order[1:]
		c.bytes -= c.entries[oldest].size
		delete(c.entries, oldest)
	}
	c.entries[key] = cat
	c.order = append(c.order, key)
	c.bytes += cat.size
}
