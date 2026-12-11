package skills

import "time"

// MarketplaceSummary is one Marketplace in GET /marketplaces. Commit, SyncedAt
// and SkillCount are nil until the Marketplace has been crawled.
type MarketplaceSummary struct {
	Slug       string     `json:"slug"`
	Origin     string     `json:"origin"`
	Name       string     `json:"name"`
	Repository string     `json:"repository"`
	Ref        string     `json:"ref"`
	Commit     *string    `json:"commit"`
	SyncedAt   *time.Time `json:"syncedAt"`
	SkillCount *int       `json:"skillCount"`
}

// ListMarketplacesResponse is the response of GET /marketplaces.
type ListMarketplacesResponse struct {
	Marketplaces []MarketplaceSummary `json:"marketplaces"`
}

// SkillSummary is one skill in GET /marketplaces/skills.
type SkillSummary struct {
	Marketplace string   `json:"marketplace"`
	Path        string   `json:"path"`
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Version     *string  `json:"version"`
	Tags        []string `json:"tags"`
	Tools       []string `json:"tools"`
	ManualOnly  bool     `json:"manualOnly"`
}

// MarketplaceFailure is a Marketplace left out of an all-Marketplaces page.
type MarketplaceFailure struct {
	Marketplace string `json:"marketplace"`
	Message     string `json:"message"`
}

// SkillPage is the response of GET /marketplaces/skills.
type SkillPage struct {
	Skills   []SkillSummary       `json:"skills"`
	Total    int                  `json:"total"`
	Offset   int                  `json:"offset"`
	Limit    int                  `json:"limit"`
	Failures []MarketplaceFailure `json:"failures,omitempty"`
}

// SkillDetail is the response of GET /marketplaces/{slug}/skills/{path...}.
// Content is the full SKILL.md. Files lists the supporting files without
// content.
type SkillDetail struct {
	// SkillSummary carries the same fields as the skill's list item.
	SkillSummary
	Origin     string          `json:"origin"`
	Repository string          `json:"repository"`
	Ref        string          `json:"ref"`
	Commit     string          `json:"commit"`
	Content    string          `json:"content"`
	Files      []SkillFileInfo `json:"files"`
}

// SkillFileContent is the response of a skill request with ?file=.
type SkillFileContent struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// marketplaceHead is the served commit of a Marketplace as cached in Redis.
// Source records the repository and ref it was read from, so an edited
// Marketplace is crawled again instead of serving the old repository.
type marketplaceHead struct {
	Source string `json:"source"`
	SHA    string `json:"sha"`
	// SyncedAt is when the commit was last read or confirmed unchanged, and
	// CrawledAt when it was last read, which names the crawl in memory.
	SyncedAt  time.Time `json:"syncedAt"`
	CrawledAt time.Time `json:"crawledAt"`
	// Limits are the crawl limits the commit was read with.
	Limits     Limits `json:"limits"`
	SkillCount int    `json:"skillCount"`
	// Bytes is the size of the commit's distinct skill files, which count
	// against the tenant's bytesPerTenant.
	Bytes int64 `json:"bytes"`
	// RefETag makes the next check conditional, so an unchanged Marketplace
	// costs a 304.
	RefETag string `json:"refETag,omitempty"`
	// RefreshedAt is when the commit's content keys were last given a full TTL.
	RefreshedAt time.Time `json:"refreshedAt"`
}

// skillList is one crawl of a Marketplace, before it is split into the
// cache's head, summaries, bodies and manifests.
type skillList struct {
	marketplaceHead
	Skills []skillRecord
}

// skillManifest is one skill at one commit as cached in Redis: its files,
// SKILL.md first, each stored under its Git blob.
type skillManifest struct {
	Files []manifestFile `json:"files"`
}

// size is the bytes of the skill's files, SKILL.md included.
func (m skillManifest) size() int64 {
	var n int64
	for _, f := range m.Files {
		n += f.Size
	}
	return n
}

// manifestFile is one file of a skill and the Git blob that holds its content.
type manifestFile struct {
	SkillFileInfo
	SHA string `json:"sha"`
}

// SkillFileInfo is one supporting file of a skill, its path relative to the
// skill folder.
type SkillFileInfo struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	// Executable marks a file with mode 100755 in the Marketplace tree.
	Executable bool `json:"executable,omitempty"`
}

// skillRecord is one crawled skill. Content is the full SKILL.md, used for the
// manifest and search. Files are the supporting files, fetched on first use.
type skillRecord struct {
	Path        string   `json:"path"`
	Name        string   `json:"name"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Version     *string  `json:"version,omitempty"`
	Tags        []string `json:"tags"`
	Tools       []string `json:"tools"`
	ManualOnly  bool     `json:"manualOnly,omitempty"`
	Content     string   `json:"content"`
	// BodyStart is where the text after the frontmatter starts in Content.
	BodyStart int            `json:"bodyStart"`
	Files     []manifestFile `json:"files,omitempty"`
}

// crawlFailure is a failed crawl as cached in Redis.
type crawlFailure struct {
	Source   string `json:"source"`
	NotFound bool   `json:"notFound,omitempty"`
	// Credential marks a credential failure; otherwise GitHub failed.
	Credential bool `json:"credential,omitempty"`
	// Transient marks an outage, timeout or rate limit, during which a stale
	// list may still be served.
	Transient bool `json:"transient,omitempty"`
	// OverBudget marks a commit past the tenant's skill storage budget.
	OverBudget bool `json:"overBudget,omitempty"`
}
