package notification

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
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
	mu     sync.RWMutex
	closed bool
	rooms  map[string]map[*client]struct{}

	wg sync.WaitGroup
}

func NewHub() *Hub {
	return &Hub{
		rooms: make(map[string]map[*client]struct{}),
	}
}

func (h *Hub) Serve(w http.ResponseWriter, r *http.Request, userID string) error {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		return fmt.Errorf("accept websocket: %w", err)
	}

	log := logger.FromContext(r.Context())
	c := newClient(userID, conn)

	if !h.add(c) {
		if err := closeConn(conn, websocket.StatusGoingAway, "server shutting down"); err != nil {
			log.Warn("close websocket on rejected connection failed", zap.String("user_id", userID), zap.Error(err))
		}

		return ErrHubClosed
	}
	defer h.remove(c)

	log.Debug("websocket connected", zap.String("user_id", userID))

	ctx, cancel := context.WithCancel(context.Background())

	readDone := make(chan struct{})
	go func() {
		defer close(readDone)
		defer c.close()

		err := c.readLoop(ctx)
		log.Debug("websocket read stopped",
			zap.String("user_id", userID),
			zap.Int("close_status", int(websocket.CloseStatus(err))),
			zap.Error(err),
		)
	}()

	writeErr := c.writeLoop(ctx)

	closeErr := closeConn(c.conn, websocket.StatusNormalClosure, "")
	cancel()
	<-readDone

	log.Debug("websocket disconnected", zap.String("user_id", userID), zap.Error(writeErr))

	return closeErr
}

func closeConn(conn *websocket.Conn, code websocket.StatusCode, reason string) error {
	err := conn.Close(code, reason)
	if err == nil || errors.Is(err, net.ErrClosed) || errors.Is(err, io.EOF) {
		return nil
	}

	switch websocket.CloseStatus(err) {
	case websocket.StatusNormalClosure, websocket.StatusGoingAway:
		return nil
	}

	return fmt.Errorf("close websocket: %w", err)
}

func (h *Hub) sendNotification(log *logger.Logger, userID string, event Event) (int, error) {
	payload, err := json.Marshal(event)
	if err != nil {
		return 0, fmt.Errorf("marshal event: %w", err)
	}

	h.mu.RLock()
	defer h.mu.RUnlock()

	delivered := 0
	for c := range h.rooms[userID] {
		select {
		case c.send <- payload:
			delivered++
		default:
			log.Warn("websocket send buffer full, closing connection", zap.String("user_id", userID))
			c.close()
		}
	}

	return delivered, nil
}

func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true

	all := make([]*client, 0)
	for _, set := range h.rooms {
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

	set, ok := h.rooms[c.userID]
	if !ok {
		set = make(map[*client]struct{})
		h.rooms[c.userID] = set
	}
	set[c] = struct{}{}
	h.wg.Add(1)
	websocketConnections.Inc()

	return true
}

func (h *Hub) remove(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()

	if set, ok := h.rooms[c.userID]; ok {
		delete(set, c)
		if len(set) == 0 {
			delete(h.rooms, c.userID)
		}
	}
	h.wg.Done()
	websocketConnections.Dec()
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
