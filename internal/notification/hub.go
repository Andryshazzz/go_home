package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"go_home/pkg/logger"

	"github.com/coder/websocket"
	"go.uber.org/zap"
)

const (
	sendBufferSize = 16
	readLimitBytes = 512
	writeTimeout   = 5 * time.Second
	pingInterval   = 30 * time.Second
	pingTimeout    = 10 * time.Second
)

var ErrHubClosed = errors.New("notification hub is closed")

type Hub struct {
	log *logger.Logger

	mu      sync.RWMutex
	closed  bool
	clients map[string]map[*client]struct{}

	wg sync.WaitGroup
}

func NewHub(log *logger.Logger) *Hub {
	return &Hub{
		log:     log,
		clients: make(map[string]map[*client]struct{}),
	}
}

func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, userID string) error {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return fmt.Errorf("accept websocket: %w", err)
	}

	c := newClient(userID, conn)

	if !h.add(c) {
		_ = conn.Close(websocket.StatusGoingAway, "server shutting down")

		return ErrHubClosed
	}
	defer h.remove(c)

	h.log.Debug("websocket connected", zap.String("user_id", userID))

	ctx, cancel := context.WithCancel(context.Background())

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer c.close()

		err := c.readLoop(ctx)
		h.log.Debug("websocket read stopped",
			zap.String("user_id", userID),
			zap.Int("close_status", int(websocket.CloseStatus(err))),
			zap.Error(err),
		)
	}()

	writeErr := c.writeLoop(ctx)

	_ = c.conn.Close(websocket.StatusNormalClosure, "")
	cancel()
	<-readDone

	h.log.Debug("websocket disconnected", zap.String("user_id", userID), zap.Error(writeErr))

	return nil
}

func (h *Hub) Send(userID string, event Event) (int, error) {
	payload, err := json.Marshal(event)
	if err != nil {
		return 0, fmt.Errorf("marshal event: %w", err)
	}

	h.mu.RLock()
	defer h.mu.RUnlock()

	delivered := 0
	for c := range h.clients[userID] {
		select {
		case c.send <- payload:
			delivered++
		default:
			h.log.Warn("websocket send buffer full, closing connection", zap.String("user_id", userID))
			c.close()
		}
	}

	return delivered, nil
}

func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true

	all := make([]*client, 0)
	for _, set := range h.clients {
		for c := range set {
			all = append(all, c)
		}
	}
	h.mu.Unlock()

	for _, c := range all {
		c.close()
	}

	h.wg.Wait()
}

func (h *Hub) add(c *client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()

	if h.closed {
		return false
	}

	set, ok := h.clients[c.userID]
	if !ok {
		set = make(map[*client]struct{})
		h.clients[c.userID] = set
	}
	set[c] = struct{}{}
	h.wg.Add(1)

	return true
}

func (h *Hub) remove(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if set, ok := h.clients[c.userID]; ok {
		delete(set, c)
		if len(set) == 0 {
			delete(h.clients, c.userID)
		}
	}
	h.wg.Done()
}

type client struct {
	userID string
	conn   *websocket.Conn
	send   chan []byte

	stop     chan struct{}
	stopOnce sync.Once
}

func newClient(userID string, conn *websocket.Conn) *client {
	return &client{
		userID: userID,
		conn:   conn,
		send:   make(chan []byte, sendBufferSize),
		stop:   make(chan struct{}),
	}
}

func (c *client) close() {
	c.stopOnce.Do(func() { close(c.stop) })
}

func (c *client) readLoop(ctx context.Context) error {
	c.conn.SetReadLimit(readLimitBytes)

	for {
		if _, _, err := c.conn.Read(ctx); err != nil {
			return err
		}
	}
}

func (c *client) writeLoop(ctx context.Context) error {
	ticker := time.NewTicker(pingInterval)
	defer ticker.Stop()

	for {
		select {
		case <-c.stop:
			return nil
		case msg := <-c.send:
			if err := c.write(ctx, msg); err != nil {
				return fmt.Errorf("write message: %w", err)
			}
		case <-ticker.C:
			if err := c.ping(ctx); err != nil {
				return fmt.Errorf("ping: %w", err)
			}
		}
	}
}

func (c *client) write(ctx context.Context, msg []byte) error {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()

	return c.conn.Write(ctx, websocket.MessageText, msg)
}

func (c *client) ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()

	return c.conn.Ping(ctx)
}
