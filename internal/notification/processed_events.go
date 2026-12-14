package notification

import (
	"sync"
	"time"

	"github.com/google/uuid"
)

type processedEntry struct {
	id uuid.UUID
	at time.Time
}

type processedEvents struct {
	mu    sync.Mutex
	ttl   time.Duration
	limit int
	queue []processedEntry
	seen  map[uuid.UUID]struct{}
	now   func() time.Time
}

func newProcessedEvents(ttl time.Duration, limit int) *processedEvents {
	return &processedEvents{
		ttl:   ttl,
		limit: limit,
		seen:  make(map[uuid.UUID]struct{}),
		now:   time.Now,
	}
}

func (p *processedEvents) markSeen(id uuid.UUID) bool {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.now()
	p.evict(now)

	if _, ok := p.seen[id]; ok {
		return true
	}

	p.seen[id] = struct{}{}
	p.queue = append(p.queue, processedEntry{id: id, at: now})

	return false
}

func (p *processedEvents) evict(now time.Time) {
	for len(p.queue) > 0 {
		oldest := p.queue[0]
		if now.Sub(oldest.at) < p.ttl && len(p.queue) < p.limit {
			return
		}

		delete(p.seen, oldest.id)
		p.queue = p.queue[1:]
	}
}
