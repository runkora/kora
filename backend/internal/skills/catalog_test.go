package skills

import "testing"

// The catalog cache drops its oldest crawls past its byte bound and never
// holds one larger than the bound.
func TestCatalogCache_Bound(t *testing.T) {
	cat := func(n int) *catalog {
		skills := make([]SkillSummary, n)
		for i := range skills {
			skills[i] = SkillSummary{Path: string(rune('a' + i))}
		}
		return newCatalog(skills, make([]string, n))
	}
	one := cat(1)
	c := newCatalogCache(2*one.size + 1)
	c.put("a", one)
	c.put("b", cat(1))
	c.put("c", cat(1))
	if _, ok := c.get("a"); ok {
		t.Error("the oldest crawl was kept past the bound")
	}
	for _, key := range []string{"b", "c"} {
		if _, ok := c.get(key); !ok {
			t.Errorf("crawl %s was dropped", key)
		}
	}
	c.put("big", cat(10))
	if _, ok := c.get("big"); ok {
		t.Error("a crawl larger than the bound was cached")
	}
	c.put("bodiless", newCatalog([]SkillSummary{{Path: "a"}}, nil))
	if _, ok := c.get("bodiless"); ok {
		t.Error("a crawl read without its bodies was cached")
	}
}
