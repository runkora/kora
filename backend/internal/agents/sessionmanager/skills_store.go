package sessionmanager

import (
	"context"
	"crypto/sha1" // #nosec G505 -- Git names a blob by its SHA-1; it is an ID, not a security check.
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"

	skillsclient "github.com/runkora/kora/backend/internal/platform/clients/skills"
	"github.com/runkora/kora/backend/internal/platform/logging"
)

// The skills store (docs/adr/2026-11-26-skill-bundles.md, Decision 6).

// storeDir is the store under the workspaces volume. It is outside every run
// folder, so no sandbox mounts it.
const storeDir = ".skills-store"

const (
	// storeKeep is how long a file no run links and no last manifest lists stays.
	storeKeep = 7 * 24 * time.Hour
	// sweepEvery is how often a run start sweeps the store.
	sweepEvery = time.Hour
)

// blobFetcher reads the files of a run's skills by blob SHA. The skills-service client implements it.
type blobFetcher interface {
	FetchBlobs(ctx context.Context, req skillsclient.BlobsRequest) (map[string]string, error)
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

// agentKey admits an agent type ID as one path segment.
var agentKey = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// prepare returns the skills a run starts with, every file in the store, and
// those of them started from the agent's last skills. A run whose skills
// skills-service could not resolve starts with the agent's last skills when
// the store holds their files.
func (st *skillStore) prepare(ctx context.Context, agentID string, skills []SessionSkill, unavailable bool) (deliver, stale []SessionSkill, err error) {
	if len(skills) == 0 && !unavailable {
		return nil, nil, nil
	}
	st.sweep(ctx)
	if unavailable && len(skills) == 0 {
		last := st.last(agentID)
		if len(last) > 0 && st.holds(last) {
			return last, last, nil
		}
		return nil, nil, nil
	}
	if len(skills) == 0 {
		return nil, nil, nil
	}
	if err := st.fillMissing(ctx, skills); err != nil {
		return nil, nil, err
	}
	if err := st.saveLast(agentID, skills); err != nil {
		st.logger.Warn(ctx, "failed to keep the agent's last skills", logging.Field{Key: "agent_type_id", Value: agentID}, logging.Field{Key: "error", Value: err.Error()})
	}
	return skills, nil, nil
}

// blobPath is where the store keeps f. An executable file is kept apart, since
// its links share its mode.
func (st *skillStore) blobPath(f SkillFile) string {
	if f.Executable {
		return filepath.Join(st.dir, f.SHA+".x")
	}
	return filepath.Join(st.dir, f.SHA)
}

// holds reports whether the store has every file of skills intact. Each file
// is hashed again, since a run linked to it could have rewritten it; one
// that no longer matches is fetched again.
func (st *skillStore) holds(skills []SessionSkill) bool {
	for _, s := range skills {
		for _, f := range s.Files {
			fi, err := os.Stat(st.blobPath(f))
			if err != nil || fi.Mode().Perm()&0o222 != 0 {
				return false
			}
			data, err := os.ReadFile(st.blobPath(f))
			if err != nil || gitBlobSHA(data) != f.SHA {
				return false
			}
		}
	}
	return true
}

// fillMissing fetches the files of skills the store lacks in one call, checks
// each against its blob SHA and writes it.
func (st *skillStore) fillMissing(ctx context.Context, skills []SessionSkill) error {
	st.fill.Lock()
	defer st.fill.Unlock()
	var req skillsclient.BlobsRequest
	var missing []SkillFile
	seen := map[string]bool{}
	for _, s := range skills {
		want := skillsclient.BlobSkill{Marketplace: s.Marketplace, Commit: s.Commit, Path: s.Path}
		for _, f := range s.Files {
			if seen[st.blobPath(f)] || st.holds([]SessionSkill{{Files: []SkillFile{f}}}) {
				continue
			}
			seen[st.blobPath(f)] = true
			missing = append(missing, f)
			want.SHAs = append(want.SHAs, f.SHA)
		}
		if len(want.SHAs) > 0 {
			req.Skills = append(req.Skills, want)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if st.fetch == nil {
		return errNoFetcher
	}
	blobs, err := st.fetch.FetchBlobs(ctx, req)
	if err != nil {
		return fmt.Errorf("fetch skill files: %w", err)
	}
	if err := os.MkdirAll(st.dir, 0o700); err != nil {
		return fmt.Errorf("create skills store: %w", err)
	}
	for _, f := range missing {
		data := []byte(blobs[f.SHA])
		if gitBlobSHA(data) != f.SHA {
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
	mode := os.FileMode(0o444)
	if f.Executable {
		mode = 0o555
	}
	tmp, err := os.CreateTemp(st.dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("store %s: %w", f.SHA, err)
	}
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(tmp.Name(), mode)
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

// lastPath is where the store keeps the last skills of agentID, or "" for an
// ID that is not one path segment.
func (st *skillStore) lastPath(agentID string) string {
	if !agentKey.MatchString(agentID) {
		return ""
	}
	return filepath.Join(st.dir, "agents", agentID+".json")
}

// last returns the last skills agentID received, if the store kept them.
func (st *skillStore) last(agentID string) []SessionSkill {
	p := st.lastPath(agentID)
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

// saveLast keeps skills as the last skills agentID received.
func (st *skillStore) saveLast(agentID string, skills []SessionSkill) error {
	p := st.lastPath(agentID)
	if p == "" {
		return nil
	}
	data, err := json.Marshal(skills)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// sweep removes, at most once a sweepEvery, the files no run folder links and
// no last manifest lists that were last linked storeKeep ago.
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
		if stat, ok := fi.Sys().(*syscall.Stat_t); ok && stat.Nlink > 1 {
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

// gitBlobSHA is the Git object ID of a file with content data.
func gitBlobSHA(data []byte) string {
	h := sha1.New() // #nosec G401 -- Git names a blob by its SHA-1.
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}
