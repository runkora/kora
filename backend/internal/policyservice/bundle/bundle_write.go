package bundle

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// writeBundle serves a compiled bundle as the gzip tarball OPA and the
// in-process evaluators download. api.JSON would encode the bytes, so the status is written directly here.
// A poller sends the last ETag it loaded as If-None-Match. An unchanged bundle
// answers 304 with no body, and the poller keeps the bundle it has.
func writeBundle(w http.ResponseWriter, r *http.Request, cached *CachedBundle) {
	etag := fmt.Sprintf("%q", cached.Revision)
	w.Header().Set("ETag", etag)
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/vnd.openpolicyagent.bundle")
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(cached.Data)))
	w.Header().Set("Last-Modified", cached.CompiledAt.Format(time.RFC1123))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(cached.Data)
}

// etagMatches reports whether an If-None-Match header names etag. The header
// is a comma-separated list of entity tags, or "*" for any.
func etagMatches(ifNoneMatch, etag string) bool {
	for candidate := range strings.SplitSeq(ifNoneMatch, ",") {
		candidate = strings.TrimPrefix(strings.TrimSpace(candidate), "W/")
		if candidate == etag || candidate == "*" {
			return true
		}
	}
	return false
}
