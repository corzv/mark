// Package pending tracks what Mark is waiting on from the owner: approvals of tool
// calls and answers to Claude's questions.
package pending

import (
	"sort"
	"sync"
	"time"
)

// Kind is what the owner is being asked for.
type Kind int

const (
	Approval Kind = iota + 1
	Question
)

// Response is the owner's answer.
type Response struct {
	Approved bool
	Answer   string
	Reason   string
}

// Item is one open request.
type Item struct {
	ID       int
	Kind     Kind
	NeedTOTP bool
	Tool     string
	Detail   string
	Reason   string
	Question string
	Options  []string
	PollID   string
	Created  time.Time
	// Person is who asked, when it isn't the owner (an approval for someone in the
	// agenda). Those items outlive the owner's turns.
	Person string

	resp chan Response
}

// Wait returns the channel that receives the owner's response.
func (it *Item) Wait() <-chan Response { return it.resp }

// Registry holds open items.
type Registry struct {
	mu    sync.Mutex
	next  int
	items map[int]*Item
}

// New returns an empty registry.
func New() *Registry { return &Registry{items: map[int]*Item{}} }

// Add registers an item and assigns its ID.
func (r *Registry) Add(it *Item) *Item {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.next++
	it.ID = r.next
	it.Created = time.Now()
	it.resp = make(chan Response, 1)
	r.items[it.ID] = it
	return it
}

// Resolve answers an item and removes it. It reports whether the item was open.
func (r *Registry) Resolve(id int, resp Response) bool {
	r.mu.Lock()
	it, ok := r.items[id]
	delete(r.items, id)
	r.mu.Unlock()
	if ok {
		it.resp <- resp
	}
	return ok
}

// Remove drops an item without answering it.
func (r *Registry) Remove(id int) {
	r.mu.Lock()
	delete(r.items, id)
	r.mu.Unlock()
}

// List returns open items of a kind, oldest first.
func (r *Registry) List(kind Kind) []*Item {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []*Item
	for _, it := range r.items {
		if it.Kind == kind {
			out = append(out, it)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// SetPoll links an open item to the poll message that asks it.
func (r *Registry) SetPoll(id int, pollID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if it, ok := r.items[id]; ok {
		it.PollID = pollID
	}
}

// ByPoll finds the open item asked by a poll.
func (r *Registry) ByPoll(pollID string) *Item {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, it := range r.items {
		if it.PollID != "" && it.PollID == pollID {
			return it
		}
	}
	return nil
}

// RejectWhere answers the open items that match negatively.
func (r *Registry) RejectWhere(reason string, match func(*Item) bool) int {
	r.mu.Lock()
	var items []*Item
	for id, it := range r.items {
		if match(it) {
			items = append(items, it)
			delete(r.items, id)
		}
	}
	r.mu.Unlock()
	for _, it := range items {
		it.resp <- Response{Approved: false, Reason: reason}
	}
	return len(items)
}

// RejectOwner answers the owner's own open items negatively (not those asked for
// people in the agenda, whose sessions run on their own).
func (r *Registry) RejectOwner(reason string) int {
	return r.RejectWhere(reason, func(it *Item) bool { return it.Person == "" })
}

// RejectPerson answers the open items asked for one person negatively.
func (r *Registry) RejectPerson(name, reason string) int {
	return r.RejectWhere(reason, func(it *Item) bool { return it.Person != "" && it.Person == name })
}

// RejectAll answers every open item negatively.
func (r *Registry) RejectAll(reason string) int {
	r.mu.Lock()
	items := r.items
	r.items = map[int]*Item{}
	r.mu.Unlock()
	for _, it := range items {
		it.resp <- Response{Approved: false, Reason: reason}
	}
	return len(items)
}
