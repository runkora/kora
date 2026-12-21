package identityproxy

import (
	"bytes"
	"context"
	"time"

	"github.com/spiffe/go-spiffe/v2/svid/x509svid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/runkora/kora/backend/internal/platform/workloadsvid"
)

// WatchCertificate bridges the helper's read-only public leaf into the same
// binding and delegation state machines used by the Workload API path.
func WatchCertificate(ctx context.Context, path string, watcher workloadapi.X509ContextWatcher) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	var previous []byte
	var expiry time.Time
	failures := 0
	for {
		svid, err := workloadsvid.Read(path)
		if err != nil {
			// Retry a short publication gap only while the last leaf remains valid.
			failures++
			if failures >= 3 || !time.Now().Before(expiry) {
				return err
			}
		} else {
			failures = 0
			expiry = svid.Certificates[0].NotAfter
			der := svid.Certificates[0].Raw
			if !bytes.Equal(der, previous) {
				watcher.OnX509ContextUpdate(&workloadapi.X509Context{SVIDs: []*x509svid.SVID{svid}})
				previous = der
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
