// Package socket runs the chat rooms: who is connected to which room, and
// how messages reach them.
package socket

import (
	"bytes"
	"encoding/json"
	"errors"
	"sync"

	"msg.atrin.dev/mskas/types"
)

var (
	ErrServerFull  = errors.New("server is full, try again later")
	ErrTooManyUser = errors.New("too many open chats for this user, close another tab")
	ErrTooManyIP   = errors.New("too many connections from your address")
)

// Limits caps the open connections. Zero means no cap.
type Limits struct {
	Total   int
	PerUser int
	PerIP   int
}

// Hub tracks every connection. All of its state is guarded by mu.
type Hub struct {
	limits Limits

	mu      sync.Mutex
	rooms   map[string]map[*client]struct{}
	total   int
	perUser map[string]int
	perIP   map[string]int
}

func NewHub(limits Limits) *Hub {
	return &Hub{
		limits:  limits,
		rooms:   make(map[string]map[*client]struct{}),
		perUser: make(map[string]int),
		perIP:   make(map[string]int),
	}
}

// add claims a slot for the client, or says why there is none. It never waits.
func (h *Hub) add(c *client) error {
	h.mu.Lock()
	defer h.mu.Unlock()

	over := func(count, limit int) bool { return limit > 0 && count >= limit }
	switch {
	case over(h.total, h.limits.Total):
		return ErrServerFull
	case over(h.perUser[c.UserID], h.limits.PerUser):
		return ErrTooManyUser
	case over(h.perIP[c.IP], h.limits.PerIP):
		return ErrTooManyIP
	}

	h.total++
	h.perUser[c.UserID]++
	h.perIP[c.IP]++
	if h.rooms[c.RoomID] == nil {
		h.rooms[c.RoomID] = make(map[*client]struct{})
	}
	h.rooms[c.RoomID][c] = struct{}{}
	return nil
}

func (h *Hub) remove(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()

	release := func(counts map[string]int, key string) {
		if counts[key]--; counts[key] <= 0 {
			delete(counts, key)
		}
	}
	h.total--
	release(h.perUser, c.UserID)
	release(h.perIP, c.IP)
	delete(h.rooms[c.RoomID], c)
	if len(h.rooms[c.RoomID]) == 0 {
		delete(h.rooms, c.RoomID)
	}
}

// broadcast queues the message for everyone in the room. Queueing never
// blocks, so holding the lock gives the whole room one message order.
func (h *Hub) broadcast(room string, msg types.Message) error {
	data, err := encode(msg)
	if err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.rooms[room] {
		c.enqueue(data)
	}
	return nil
}

// Count returns the number of open connections.
func (h *Hub) Count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.total
}

// encode leaves <, > and & alone: the text is already HTML-escaped, and
// escaping it again for JSON would double its size.
func encode(msg types.Message) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(msg); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
