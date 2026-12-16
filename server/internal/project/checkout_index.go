package project

import (
	"sync"
	"time"

	"github.com/TheAmbitiousCorry/trails/internal/index"
)

// indexIdle is how long a checkout's index stays in memory unused.
const indexIdle = 30 * time.Minute

// checkoutIndex is one checkout's parsed .trail/ files. An index.Index is not safe for concurrent use, so each has its own lock.
type checkoutIndex struct {
	mu   sync.Mutex
	ix   *index.Index
	used time.Time
}

// indexes holds the index of every checkout read recently, keyed by the checkout's real path; see Project.Index.
type indexes struct {
	mu sync.Mutex
	by map[string]*checkoutIndex
}

// Index runs fn on the index of checkout (the primary when empty), built on first use, refreshed from the files on every call (a stat walk: only changed files are parsed again) and dropped after 30 idle minutes. Each checkout has its own, so two worktrees on two branches answer from their own files.
func (p *Project) Index(checkout string, fn func(*index.Index) error) error {
	if checkout == "" {
		checkout = p.Repo()
	}
	key := realPath(checkout)
	now := time.Now()
	p.idx.mu.Lock()
	if p.idx.by == nil {
		p.idx.by = map[string]*checkoutIndex{}
	}
	for k, ci := range p.idx.by {
		if k != key && now.Sub(ci.used) > indexIdle {
			delete(p.idx.by, k)
		}
	}
	ci := p.idx.by[key]
	if ci == nil {
		ci = &checkoutIndex{ix: index.New(checkout)}
		p.idx.by[key] = ci
	}
	ci.used = now
	p.idx.mu.Unlock()

	ci.mu.Lock()
	defer ci.mu.Unlock()
	if _, err := ci.ix.Refresh(); err != nil {
		return err
	}
	return fn(ci.ix)
}
