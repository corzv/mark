package bridge

import (
	"sync/atomic"
	"time"
)

// typingRefresh keeps WhatsApp's typing bubble up: it fades after ~25 s on its own.
var typingRefresh = 8 * time.Second

// typing is the single sender of Mark's typing bubble on WhatsApp. One goroutine
// sends every update, in order, so a late "typing" can never land after "paused"
// and leave the bubble stuck open.
type typing struct {
	want   atomic.Bool
	notify chan struct{} // want changed
	kick   chan struct{} // a message went out: WhatsApp cleared the bubble
}

func newTyping() *typing {
	return &typing{notify: make(chan struct{}, 1), kick: make(chan struct{}, 1)}
}

func (t *typing) set(on bool) {
	t.want.Store(on)
	select {
	case t.notify <- struct{}{}:
	default:
	}
}

func (t *typing) sent() {
	select {
	case t.kick <- struct{}{}:
	default:
	}
}

func (b *Bridge) typingLoop() {
	t := b.typing
	tick := time.NewTicker(typingRefresh)
	defer tick.Stop()
	cur := false
	send := func(on bool) { _ = b.Messenger.SetTyping(b.root, on) }
	for {
		select {
		case <-b.root.Done():
			return
		case <-t.notify:
			if on := t.want.Load(); on != cur {
				cur = on
				send(on)
			}
		case <-t.kick:
			if cur {
				send(true)
			}
		case <-tick.C:
			if cur {
				send(true)
			}
		}
	}
}

// holdTyping drops the bubble while Mark waits on the owner (a question or an
// approval) and returns a func that brings it back if the task is still running.
func (b *Bridge) holdTyping() func() {
	b.mu.Lock()
	wa := b.turn != nil && !b.local(b.turn.origin)
	b.mu.Unlock()
	if !wa {
		return func() {}
	}
	b.typing.set(false)
	return func() {
		b.mu.Lock()
		still := b.turn != nil && !b.local(b.turn.origin)
		b.mu.Unlock()
		if still {
			b.typing.set(true)
		}
	}
}
