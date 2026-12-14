package health

import (
	"context"
	"sync"
	"time"
)

// Sampler keeps the last hour of a process's memory, one point a minute.
type Sampler struct {
	PID func() int

	mu     sync.Mutex
	points []float64
}

// Run samples until ctx ends.
func (s *Sampler) Run(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		s.sample()
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (s *Sampler) sample() {
	v := MemoryMB(s.PID())
	s.mu.Lock()
	s.points = append(s.points, v)
	if len(s.points) > 60 {
		s.points = s.points[len(s.points)-60:]
	}
	s.mu.Unlock()
}

// Points returns the samples, oldest first.
func (s *Sampler) Points() []float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]float64(nil), s.points...)
}
