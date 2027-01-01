package socket

import (
	"testing"
	"time"
)

func stopped(c *client) bool {
	select {
	case <-c.stopped:
		return true
	default:
		return false
	}
}

// A client that doesn't read must be dropped, without blocking the sender or
// queueing without limit.
func TestSlowClientIsDropped(t *testing.T) {
	for name, tc := range map[string]struct{ size, fits int }{
		"many small": {10, maxQueuedMessages},
		"few large":  {100 << 10, maxQueuedBytes / (100 << 10)},
	} {
		c := newClient(nil, Identity{})
		for i := 0; i < tc.fits; i++ {
			c.enqueue(make([]byte, tc.size))
		}
		if stopped(c) {
			t.Errorf("%s messages: dropped too early", name)
		}
		c.enqueue(make([]byte, tc.size))
		if !stopped(c) {
			t.Errorf("%s messages: client still connected", name)
		}
	}
}

func TestPacerAllowsBurstsThenSlowsDown(t *testing.T) {
	var p pacer
	start := time.Now()
	for i := 0; i < messageBurst; i++ {
		p.wait()
	}
	if d := time.Since(start); d > 100*time.Millisecond {
		t.Errorf("burst took %v", d)
	}
	start = time.Now()
	for i := 0; i < messagesPerSecond/2; i++ {
		p.wait()
	}
	if d := time.Since(start); d < 300*time.Millisecond {
		t.Errorf("flood took only %v", d)
	}
}
