package alerts

import "sync"

// Hub tells connected streams that a new alert exists. It never blocks the writer: a
// stream with a full buffer misses the nudge and picks the alert up on its next resend
// pass from the store.
type Hub struct {
	mu          sync.Mutex
	subscribers map[chan Alert]struct{}
}

// NewHub returns an empty hub.
func NewHub() *Hub { return &Hub{subscribers: map[chan Alert]struct{}{}} }

// Subscribe registers a buffered channel; call the returned function to leave.
func (h *Hub) Subscribe(buffer int) (<-chan Alert, func()) {
	ch := make(chan Alert, buffer)
	h.mu.Lock()
	h.subscribers[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subscribers, ch)
		h.mu.Unlock()
	}
}

// Publish offers the alert to every subscriber without waiting.
func (h *Hub) Publish(a Alert) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subscribers {
		select {
		case ch <- a:
		default:
		}
	}
}

// Connected is the number of open streams.
func (h *Hub) Connected() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subscribers)
}
