package socket

import (
	"encoding/json"
	"fmt"
	"html"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gofiber/contrib/websocket"
	"github.com/gofiber/fiber/v2/log"

	"msg.atrin.dev/mskas/types"
)

const (
	// MaxMessageBytes is the largest frame a client may send. static/index.js
	// has the same number, to warn before sending.
	MaxMessageBytes = 32 << 10

	// A client that falls this far behind is disconnected, so that it can't
	// hold up the room or use up the memory.
	maxQueuedMessages = 512
	maxQueuedBytes    = 512 << 10

	writeTimeout = 30 * time.Second
	// The server pings because browsers slow down timers in background tabs.
	pingEvery   = 25 * time.Second
	readTimeout = 75 * time.Second

	// A client sending faster than this is slowed down, not disconnected.
	messagesPerSecond = 20
	messageBurst      = 40
)

// Identity is who a connection belongs to. UserID is public: the whole room
// sees it, so it must never be usable as a login.
type Identity struct {
	RoomID   string
	UserID   string
	UserName string
	IP       string
}

// client is one websocket connection. Only writeLoop writes data frames to it:
// the websocket library allows one writer at a time.
type client struct {
	Identity
	ws     *websocket.Conn
	out    chan []byte
	queued atomic.Int64

	stopOnce  sync.Once
	stopped   chan struct{}
	closeCode int
	closeText string
}

func newClient(ws *websocket.Conn, id Identity) *client {
	return &client{
		Identity: id,
		ws:       ws,
		out:      make(chan []byte, maxQueuedMessages),
		stopped:  make(chan struct{}),
	}
}

func (c *client) stop(code int, text string) {
	c.stopOnce.Do(func() {
		c.closeCode, c.closeText = code, text
		close(c.stopped)
	})
}

func (c *client) enqueue(data []byte) {
	select {
	case <-c.stopped:
		return
	default:
	}
	if c.queued.Add(int64(len(data))) > maxQueuedBytes {
		c.stop(websocket.CloseTryAgainLater, "connection too slow")
		return
	}
	select {
	case c.out <- data:
	default:
		c.stop(websocket.CloseTryAgainLater, "connection too slow")
	}
}

func (c *client) writeLoop() {
	defer c.ws.Close()
	ping := time.NewTicker(pingEvery)
	defer ping.Stop()
	for {
		select {
		case <-c.stopped:
			closeWith(c.ws, c.closeCode, c.closeText)
			return
		case data := <-c.out:
			c.queued.Add(-int64(len(data)))
			c.ws.SetWriteDeadline(time.Now().Add(writeTimeout))
			if err := c.ws.WriteMessage(websocket.TextMessage, data); err != nil {
				return
			}
		case <-ping.C:
			if err := c.ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(writeTimeout)); err != nil {
				return
			}
		}
	}
}

func closeWith(ws *websocket.Conn, code int, text string) {
	ws.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(code, text), time.Now().Add(time.Second))
}

// Serve runs one connection until it ends.
func (h *Hub) Serve(ws *websocket.Conn, id Identity) {
	c := newClient(ws, id)
	if err := h.add(c); err != nil {
		log.Warn("Connection refused: ", err)
		closeWith(ws, websocket.CloseTryAgainLater, err.Error())
		ws.Close()
		return
	}

	// The connection is recycled when Serve returns, so wait for the writer.
	var writer sync.WaitGroup
	writer.Add(1)
	go func() {
		defer writer.Done()
		c.writeLoop()
	}()
	defer func() {
		h.remove(c)
		c.stop(websocket.CloseNormalClosure, "")
		h.announce(c, types.MessageTypeLeft, "left")
		writer.Wait()
	}()

	c.enqueue([]byte(`{"type": "joining"}`))
	h.announce(c, types.MessageTypeJoined, "joined")
	h.readLoop(c)
}

func (h *Hub) readLoop(c *client) {
	alive := func() { c.ws.SetReadDeadline(time.Now().Add(readTimeout)) }
	c.ws.SetReadLimit(MaxMessageBytes)
	c.ws.SetPongHandler(func(string) error { alive(); return nil })
	alive()

	pong, _ := encode(types.Message{Type: types.MessageTypePong})
	var pace pacer

	for {
		kind, data, err := c.ws.ReadMessage()
		if err != nil {
			return
		}
		alive()
		pace.wait()
		if kind != websocket.TextMessage {
			continue
		}
		var msg types.Message
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case types.MessageTypePing:
			c.enqueue(pong)
		case types.MessageTypeTextMessage, types.MessageTypeEncryptedMessage:
			h.send(c, msg.Type, msg.Message)
		}
	}
}

func (h *Hub) announce(c *client, kind types.MessageType, verb string) {
	h.send(c, kind, fmt.Sprintf("%s (%.7s) %s the chat!", c.UserName, c.UserID, verb))
}

// send broadcasts to the client's room. The sender's identity comes from the
// session, never from the message.
func (h *Hub) send(c *client, kind types.MessageType, text string) {
	err := h.broadcast(c.RoomID, types.Message{
		RoomID:   c.RoomID,
		UserID:   c.UserID,
		UserName: c.UserName,
		Type:     kind,
		Message:  html.EscapeString(text),
	})
	if err != nil {
		log.Error("Failed to encode message: ", err)
	}
}

// pacer is a token bucket that sleeps when it runs out.
type pacer struct {
	tokens float64
	last   time.Time
}

func (p *pacer) wait() {
	now := time.Now()
	if p.last.IsZero() {
		p.tokens = messageBurst
	} else {
		p.tokens = min(messageBurst, p.tokens+now.Sub(p.last).Seconds()*messagesPerSecond)
	}
	p.last = now
	p.tokens--
	if p.tokens < 0 {
		time.Sleep(time.Duration(-p.tokens / messagesPerSecond * float64(time.Second)))
	}
}
