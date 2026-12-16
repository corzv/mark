package projects

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// MaxAge is how old the index may get before it is rebuilt.
const MaxAge = 6 * time.Hour

// Cache keeps the index on disk and rebuilds it in the background.
type Cache struct {
	path    string
	folders func() []string
	run     Run
	log     *slog.Logger

	mu       sync.RWMutex
	ix       Index
	building bool
}

// NewCache loads the saved index from path, if any.
func NewCache(path string, folders func() []string, run Run, log *slog.Logger) *Cache {
	c := &Cache{path: path, folders: folders, run: run, log: log}
	if ix, err := Load(path); err == nil {
		c.ix = ix
	}
	return c
}

// Start rebuilds the index now if it's old, then every MaxAge, until ctx ends.
func (c *Cache) Start(ctx context.Context) {
	go func() {
		c.mu.RLock()
		age := time.Since(c.ix.Built)
		c.mu.RUnlock()
		if age < MaxAge {
			select {
			case <-ctx.Done():
				return
			case <-time.After(MaxAge - age):
			}
		}
		for {
			c.Refresh(ctx)
			select {
			case <-ctx.Done():
				return
			case <-time.After(MaxAge):
			}
		}
	}()
}

// Refresh rebuilds the index (one build at a time).
func (c *Cache) Refresh(ctx context.Context) {
	c.mu.Lock()
	if c.building {
		c.mu.Unlock()
		return
	}
	c.building = true
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		c.building = false
		c.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	start := time.Now()
	ix := Build(ctx, c.run, c.folders())
	if len(ix.Projects) == 0 && len(ix.Problems) > 0 {
		c.log.Warn("project index not rebuilt", "problems", ix.Problems)
		return
	}
	c.mu.Lock()
	c.ix = ix
	c.mu.Unlock()
	if err := ix.Save(c.path); err != nil {
		c.log.Warn("project index not saved", "err", err)
	}
	c.log.Info("project index built", "projects", len(ix.Projects), "took", time.Since(start).Round(time.Second), "problems", len(ix.Problems))
}

// Find searches the current index (see Index.Find).
func (c *Cache) Find(query string, filter Filter) string {
	c.mu.RLock()
	ix := c.ix
	c.mu.RUnlock()
	if ix.Built.IsZero() {
		return "The project index is still being built (it takes a minute after Mark starts). Look the project up with gh / vercel / railway meanwhile."
	}
	return ix.Find(query, filter)
}

// VercelTeams looks up which teams have a Vercel project with this name.
func (c *Cache) VercelTeams(project string) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.ix.VercelTeams(project)
}
