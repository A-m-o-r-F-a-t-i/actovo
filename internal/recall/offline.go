package recall

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"sync"
	"time"
)

const knowledgeCacheTTL = 5 * time.Minute
const knowledgeCacheLimit = 64

type knowledgeCache struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]Response
}

func (r *Router) LocalKnowledgeSearch(ctx context.Context, input SearchRequest) (Response, error) {
	return r.search(ctx, input, true)
}

func (r *Router) LocalKnowledgeRead(ctx context.Context, input ReadRequest) (Response, error) {
	return r.read(ctx, input, true)
}

func (c *knowledgeCache) read(key [sha256.Size]byte) (Response, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, ok := c.entries[key]
	if !ok || time.Since(*value.CachedAt) >= knowledgeCacheTTL {
		delete(c.entries, key)
		return Response{}, false
	}
	return value, true
}

func (c *knowledgeCache) save(key [sha256.Size]byte, result Response) {
	clean := Response{Authority: result.Authority, StoreRevision: result.StoreRevision, Connection: "offline_copy", Frozen: result.Frozen}
	redact := func(entry Entry) Entry {
		entry.Content, entry.Snippet = "", ""
		entry.EntryMetadata = EntryMetadata{}
		return entry
	}
	if result.Entry != nil {
		entry := redact(*result.Entry)
		clean.Entry = &entry
	}
	for _, entry := range result.Entries {
		clean.Entries = append(clean.Entries, redact(entry))
	}
	now := time.Now().UTC()
	clean.CachedAt = &now

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = make(map[[sha256.Size]byte]Response)
	}
	var oldest [sha256.Size]byte
	var oldestTime time.Time
	for id, item := range c.entries {
		if now.Sub(*item.CachedAt) >= knowledgeCacheTTL {
			delete(c.entries, id)
		} else if oldestTime.IsZero() || item.CachedAt.Before(oldestTime) {
			oldest, oldestTime = id, *item.CachedAt
		}
	}
	if len(c.entries) >= knowledgeCacheLimit {
		delete(c.entries, oldest)
	}
	c.entries[key] = clean
}

func (c *knowledgeCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	clear(c.entries)
}

func unavailableRecallDial(err error) bool {
	var netErr *net.OpError
	return errors.As(err, &netErr) && netErr.Op == "dial"
}
