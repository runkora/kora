// Package gitblob names file content the way Git does, so skills-service,
// kora-agents and session-manager agree on which blob SHAs they accept.
package gitblob

import (
	"crypto/sha1" // #nosec G505 -- Git names a blob by its SHA-1; it is an ID, not a security check.
	"encoding/hex"
	"fmt"
	"regexp"
)

// ID matches a Git blob SHA-1 in lowercase hex.
var ID = regexp.MustCompile(`^[0-9a-f]{40}$`)

// SHA is the Git blob ID of content data.
func SHA(data []byte) string {
	h := sha1.New() // #nosec G401 -- Git names a blob by its SHA-1.
	fmt.Fprintf(h, "blob %d\x00", len(data))
	h.Write(data)
	return hex.EncodeToString(h.Sum(nil))
}
