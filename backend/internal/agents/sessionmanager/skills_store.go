package sessionmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sync"
	"time"

	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
	"github.com/runkora/kora/backend/internal/platform/gitblob"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// The skills store (docs/adr/2026-11-26-skill-bundles.md, Decision 6).

// storeDir is the store under the workspaces volume. It is outside every run
// folder, so no sandbox mounts it.
const storeDir = ".skills-store"

const (
	// storeKeep is how long a file no run copies and no last manifest lists stays.
	storeKeep = 7 * 24 * time.Hour
	// sweepEvery is how often a run start sweeps the store.
	sweepEvery = time.Hour
)

// blobFetcher reads the files of a run's skills by blob SHA, after
// skills-service checks the run may use their bundles. The skills-service
// client implements it.
type blobFetcher interface {
	FetchBlobs(ctx context.Context, runID string, req skillsclient.BlobsRequest) (map[string]string, error)
}

// skillStore holds the files of the skills this pod's runs started with, by
// Git blob SHA, and the last skills each agent received.
type skillStore struct {
	dir    string
	fetch  blobFetcher
	logger logging.Logger
	// fill serializes fetches, so concurrent run starts fetch each SHA once.
	fill      sync.Mutex
	lastSweep time.Time
}

// newSkillStore keeps its files under workspaces. A nil fetch reads nothing.
func newSkillStore(workspaces string, fetch blobFetcher, logger logging.Logger) *skillStore {
	return &skillStore{dir: filepath.Join(workspaces, storeDir), fetch: fetch, logger: logger}
}

var (
	// errBlobMismatch is fetched content that does not hash to its blob SHA.
	errBlobMismatch = errors.New("skill file does not match its blob SHA")
	// errNoFetcher is a run whose skills need files with no skills-service configured.
	errNoFetcher = errors.New("no skills-service to fetch skill files from")
)

// agentKey admits an agent slug as one path segment.
var agentKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// prepare returns the skills run runID of the agent with slug agentSlug
// starts with, every file in the store, and those of them started from the
// agent's last skills. A run whose skills skills-service could not resolve
// starts with the agent's last skills when the store holds their files. Any
// other run keeps its skills, none included, as the agent's last skills.
func (st *skillStore) prepare(ctx context.Context, runID, agentSlug string, skills []SessionSkill, unavailable bool) (deliver, stale []SessionSkill, err error) {
	st.sweep(ctx)
	if unavailable {
		last := st.last(agentSlug)
		if len(last) > 0 && st.holds(last) {
			return last, last, nil
		}
		return nil, nil, nil
	}
	// A skill the runner would not write needs no files.
	valid := slices.DeleteFunc(slices.Clone(skills), func(s SessionSkill) bool { return s.Check() != nil })
	if err := st.fetchFiles(ctx, runID, valid); err != nil {
		return nil, nil, err
	}
	if err := st.saveLast(agentSlug, skills); err != nil {
		st.logger.Warn(ctx, "failed to keep the agent's last skills", logging.Field{Key: "agent_slug", Value: agentSlug}, logging.Field{Key: "error", Value: err.Error()})
	}
	return skills, nil, nil
}

// blobPath is where the store keeps f, or "" for a SHA that is not a blob ID,
// which no read or write can then use.
func (st *skillStore) blobPath(f SkillFile) string {
	if !gitblob.ID.MatchString(f.SHA) {
		return ""
	}
	return filepath.Join(st.dir, f.SHA)
}

// holds reports whether the store has every file of skills intact. A file
// that no longer hashes to its SHA is fetched again.
func (st *skillStore) holds(skills []SessionSkill) bool {
	for _, s := range skills {
		for _, f := range s.Files {
			data, err := os.ReadFile(st.blobPath(f))
			if err != nil || gitblob.SHA(data) != f.SHA {
				return false
			}
		}
	}
	return true
}

// fetchFiles asks skills-service, in one call, for the files of skills the
// store lacks, checks each against its blob SHA and writes it. The call names
// every skill and its bundles even when the store holds all their files, so
// skills-service checks at each run start that the run may use them.
func (st *skillStore) fetchFiles(ctx context.Context, runID string, skills []SessionSkill) error {
	if len(skills) == 0 {
		return nil
	}
	if st.fetch == nil {
		return errNoFetcher
	}
	st.fill.Lock()
	defer st.fill.Unlock()
	req := skillsclient.BlobsRequest{Bundles: []string{}, Skills: []skillsclient.BlobSkill{}}
	var missing []SkillFile
	seen := map[string]bool{}
	for _, s := range skills {
		for _, b := range s.Bundles {
			if !slices.Contains(req.Bundles, b) {
				req.Bundles = append(req.Bundles, b)
			}
		}
		want := skillsclient.BlobSkill{Marketplace: s.Marketplace, Commit: s.Commit, Path: s.Path, SHAs: []string{}}
		for _, f := range s.Files {
			if seen[st.blobPath(f)] || st.holds([]SessionSkill{{Files: []SkillFile{f}}}) {
				continue
			}
			seen[st.blobPath(f)] = true
			missing = append(missing, f)
			want.SHAs = append(want.SHAs, f.SHA)
		}
		req.Skills = append(req.Skills, want)
	}
	blobs, err := st.fetch.FetchBlobs(ctx, runID, req)
	if err != nil {
		return fmt.Errorf("fetch skill files: %w", err)
	}
	if err := os.MkdirAll(st.dir, 0o700); err != nil {
		return fmt.Errorf("create skills store: %w", err)
	}
	for _, f := range missing {
		data := []byte(blobs[f.SHA])
		if gitblob.SHA(data) != f.SHA {
			return fmt.Errorf("%w: %s", errBlobMismatch, f.SHA)
		}
		if err := st.write(f, data); err != nil {
			return err
		}
	}
	return nil
}

// write stores one verified file read-only, through a rename so no reader
// sees it half written.
func (st *skillStore) write(f SkillFile, data []byte) error {
	tmp, err := os.CreateTemp(st.dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("store %s: %w", f.SHA, err)
	}
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), 0o444)
	}
	if err == nil {
		err = os.Rename(tmp.Name(), st.blobPath(f))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("store %s: %w", f.SHA, err)
	}
	return nil
}

// lastPath is where the store keeps the last skills of agentSlug, or "" for a
// slug that is not one path segment.
func (st *skillStore) lastPath(agentSlug string) string {
	if !agentKey.MatchString(agentSlug) {
		return ""
	}
	return filepath.Join(st.dir, "agents", agentSlug+".json")
}

// last returns the last skills agentSlug received, if the store kept them.
func (st *skillStore) last(agentSlug string) []SessionSkill {
	p := st.lastPath(agentSlug)
	if p == "" {
		return nil
	}
	data, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var skills []SessionSkill
	if json.Unmarshal(data, &skills) != nil {
		return nil
	}
	return skills
}

// saveLast keeps skills as the last skills agentSlug received, through a
// temporary file of its own so concurrent run starts never share one.
func (st *skillStore) saveLast(agentSlug string, skills []SessionSkill) error {
	p := st.lastPath(agentSlug)
	if p == "" {
		return nil
	}
	data, err := json.Marshal(skills)
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return err
	}
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), p)
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
	}
	return err
}

// sweep removes, at most once a sweepEvery, the files no last manifest lists
// that a run last copied storeKeep ago.
func (st *skillStore) sweep(ctx context.Context) {
	st.fill.Lock()
	defer st.fill.Unlock()
	if time.Since(st.lastSweep) < sweepEvery {
		return
	}
	st.lastSweep = time.Now()
	listed := st.listed()
	entries, err := os.ReadDir(st.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(st.dir, e.Name())
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() || listed[p] || time.Since(fi.ModTime()) < storeKeep {
			continue
		}
		if err := os.Remove(p); err != nil {
			st.logger.Warn(ctx, "failed to sweep a skill file", logging.Field{Key: "path", Value: p}, logging.Field{Key: "error", Value: err.Error()})
		}
	}
}

// listed is the store path of every file an agent's last skills list.
func (st *skillStore) listed() map[string]bool {
	listed := map[string]bool{}
	agents, _ := filepath.Glob(filepath.Join(st.dir, "agents", "*.json"))
	for _, a := range agents {
		var skills []SessionSkill
		if data, err := os.ReadFile(a); err == nil && json.Unmarshal(data, &skills) == nil {
			for _, s := range skills {
				for _, f := range s.Files {
					listed[st.blobPath(f)] = true
				}
			}
		}
	}
	return listed
}
