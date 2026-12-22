package identityproxy

import (
	"bytes"
	"context"
	"time"

	"github.com/spiffe/go-spiffe/v2/spiffeid"

	"github.com/runkora/kora/backend/internal/platform/workloadsvid"
)

// WatchCertificate reports each new public leaf, including rotations that
// keep the same SPIFFE ID.
func WatchCertificate(ctx context.Context, path string, notify func(spiffeid.ID)) error {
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
				notify(svid.ID)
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
