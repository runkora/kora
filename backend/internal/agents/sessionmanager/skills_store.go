package sessionmanager

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	// storeKeep is how long a file no run copies stays.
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
// Git blob SHA.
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

// prepare puts in the store every file of the skills run runID starts with.
func (st *skillStore) prepare(ctx context.Context, runID string, skills []SessionSkill) error {
	st.sweep(ctx)
	// A skill the runner would not write needs no files.
	valid := slices.DeleteFunc(slices.Clone(skills), func(s SessionSkill) bool { return s.Check() != nil })
	return st.fetchFiles(ctx, runID, valid)
}

// blobPath is where the store keeps f, or "" for a SHA that is not a blob ID,
// which no read or write can then use.
func (st *skillStore) blobPath(f SkillFile) string {
	if !gitblob.ID.MatchString(f.SHA) {
		return ""
	}
	return filepath.Join(st.dir, f.SHA)
}

// holds reports whether the store has f intact. A file that no longer hashes
// to its SHA is fetched again.
func (st *skillStore) holds(f SkillFile) bool {
	data, err := os.ReadFile(st.blobPath(f))
	return err == nil && gitblob.SHA(data) == f.SHA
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
			if seen[st.blobPath(f)] || st.holds(f) {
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

// sweep removes, at most once a sweepEvery, the files a run last copied
// storeKeep ago.
func (st *skillStore) sweep(ctx context.Context) {
	st.fill.Lock()
	defer st.fill.Unlock()
	if time.Since(st.lastSweep) < sweepEvery {
		return
	}
	st.lastSweep = time.Now()
	entries, err := os.ReadDir(st.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		p := filepath.Join(st.dir, e.Name())
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() || time.Since(fi.ModTime()) < storeKeep {
			continue
		}
		if err := os.Remove(p); err != nil {
			st.logger.Warn(ctx, "failed to sweep a skill file", logging.Field{Key: "path", Value: p}, logging.Field{Key: "error", Value: err.Error()})
		}
	}
}
