package identity

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/runkora/kora/backend/internal/platform/integrations"
)

// An object key is the short name a run source label shows for an outside
// object, such as a Plane project's identifier. Keys rarely change, so each is
// kept for objectKeyTTL. The cache is cleared when it reaches maxObjectKeys.
const (
	objectKeyTTL  = time.Hour
	maxObjectKeys = 1024
)

// objectKeyCache holds the keys identity has read, by integration UID and object.
type objectKeyCache struct {
	mu      sync.Mutex
	now     func() time.Time
	entries map[string]objectKeyEntry
}

type objectKeyEntry struct {
	key     string
	expires time.Time
}

func newObjectKeyCache() *objectKeyCache {
	return &objectKeyCache{now: time.Now, entries: map[string]objectKeyEntry{}}
}

func (c *objectKeyCache) get(id string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[id]
	if !ok || c.now().After(e.expires) {
		return "", false
	}
	return e.key, true
}

func (c *objectKeyCache) put(id, key string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxObjectKeys {
		clear(c.entries)
	}
	c.entries[id] = objectKeyEntry{key: key, expires: c.now().Add(objectKeyTTL)}
}

// ObjectKey returns the key of an outside object in the integration, read
// with the integration's bot token. It is "" when the integration's reader
// reads no keys or identity holds no bot token for it: the bot token reaches
// identity only with account linking on. A failed read is an error and is not
// cached.
func (s *LinkService) ObjectKey(ctx context.Context, tenantID, integration, object string) (string, error) {
	in, ok := s.integrations.Get(tenantID, integration)
	if !ok || in.AccountLinking == nil || object == "" {
		return "", nil
	}
	provider, ok := s.providers(in.Provider, in.Namespace, in.EndpointPins)
	if !ok {
		return "", nil
	}
	reader, ok := provider.Reader.(integrations.ObjectKeyReader)
	if !ok {
		return "", nil
	}
	cacheID := in.UID + "/" + object
	if key, ok := s.objectKeys.get(cacheID); ok {
		return key, nil
	}
	botToken, err := s.integrations.BotToken(in)
	if err != nil {
		return "", nil
	}
	key, err := reader.ObjectKey(ctx, in.AccountLinking.APIURL, botToken, in.AccountLinking.ExternalAccount, object)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrObjectKeyLookupFailed, err)
	}
	s.objectKeys.put(cacheID, key)
	return key, nil
}
