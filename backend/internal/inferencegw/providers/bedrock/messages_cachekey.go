package bedrock

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"

	"github.com/runkora/kora/backend/internal/platform/middleware"
	"github.com/runkora/kora/backend/internal/platform/token"
)

const cacheKeySecretBytes = 32

// newCacheKeySecret draws a per-process secret: the gateway has no signing
// secret to reuse, so derived keys change on restart and differ between
// replicas. Replace this function to share one secret.
func newCacheKeySecret() []byte {
	secret := make([]byte, cacheKeySecretBytes)
	_, _ = rand.Read(secret)
	return secret
}

func (c *Connector) cacheKey(ctx context.Context, m messagesModel) string {
	if !m.PromptCacheKey {
		return ""
	}
	return promptCacheKey(ctx, c.cacheKeySecret)
}

// promptCacheKey returns hex(HMAC-SHA256(secret, tenantID/principalID/runID)).
// The run id is the platform-verified run that AGENT principals carry in the
// request path. With no run id (human or token), no verified claims or no
// secret, there is no key. The key never carries client-supplied identifiers.
func promptCacheKey(ctx context.Context, secret []byte) string {
	runID := middleware.RunIDFromContext(ctx)
	claims, ok := token.ClaimsFromContext(ctx)
	if len(secret) == 0 || runID == "" || !ok || claims == nil {
		return ""
	}
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte(claims.Kora.TenantID + "/" + claims.Subject + "/" + runID))
	return hex.EncodeToString(mac.Sum(nil))
}
