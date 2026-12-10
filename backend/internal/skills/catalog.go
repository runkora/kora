package skills

import (
	"strings"
	"sync"
)

// catalog is one crawl of a Marketplace decoded for listing: its skills in
// path order and the lowercased fields a search matches.
type catalog struct {
	skills []SkillSummary
	byPath map[string]int
	// titles and fields hold each skill's lowercased title, and its title,
	// name and description, the sort key and the search fields.
	titles []string
	fields []string
	// bodies holds each skill's lowercased SKILL.md body, nil when Redis lost them.
	bodies []string
	size   int64
}

// newCatalog prepares skills and their bodies once for every request that
// lists or searches them. Bodies that do not match the skills one to one are
// treated as missing.
func newCatalog(skills []SkillSummary, bodies []string) *catalog {
	c := &catalog{skills: skills, byPath: make(map[string]int, len(skills)), titles: make([]string, len(skills)), fields: make([]string, len(skills))}
	if len(bodies) == len(skills) {
		c.bodies = bodies
	}
	for i, s := range skills {
		c.byPath[s.Path] = i
		c.titles[i] = strings.ToLower(s.Title)
		c.fields[i] = c.titles[i] + bodySeparator + strings.ToLower(s.Name+bodySeparator+s.Description)
		// Every string is held twice, as read and lowercased, beside the slice and map entries.
		c.size += int64(2*(len(s.Path)+len(s.Name)+len(s.Title)+len(s.Description)) + 256)
	}
	for _, b := range c.bodies {
		c.size += int64(len(b))
	}
	return c
}

// matches reports whether skill i holds query, lowercased, in its title,
// name, description or body.
func (c *catalog) matches(i int, query string) bool {
	return strings.Contains(c.fields[i], query) || (c.bodies != nil && strings.Contains(c.bodies[i], query))
}

// paths lists the skills' folder paths in path order.
func (c *catalog) paths() []string {
	out := make([]string, len(c.skills))
	for i, s := range c.skills {
		out[i] = s.Path
	}
	return out
}

// find returns the skill at path.
func (c *catalog) find(path string) (SkillSummary, bool) {
	i, ok := c.byPath[path]
	if !ok {
		return SkillSummary{}, false
	}
	return c.skills[i], true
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

// put holds cat under key. A catalog read without its bodies is not held, so
// the next request reads them again.
func (c *catalogCache) put(key string, cat *catalog) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.entries[key]; ok || cat.size > c.maxBytes || (cat.bodies == nil && len(cat.skills) > 0) {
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
