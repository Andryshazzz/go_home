package notification

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func serveOnce(t *testing.T, h *Hub) (*httptest.Server, chan error) {
	t.Helper()

	result := make(chan error, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		result <- h.Serve(w, r, "user-1")
	}))
	t.Cleanup(srv.Close)

	return srv, result
}

func dial(t *testing.T, srv *httptest.Server) *websocket.Conn {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	conn, resp, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	return conn
}

func waitServe(t *testing.T, result chan error) error {
	t.Helper()

	select {
	case err := <-result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return")

		return nil
	}
}

func TestServeNormalDisconnectReturnsNil(t *testing.T) {
	srv, result := serveOnce(t, NewHub())

	conn := dial(t, srv)
	_ = conn.Close(websocket.StatusNormalClosure, "")

	if err := waitServe(t, result); err != nil {
		t.Fatalf("Serve() = %v, want nil", err)
	}
}

func TestServeRejectsWhenHubClosed(t *testing.T) {
	h := NewHub()
	h.Close()

	srv, result := serveOnce(t, h)

	conn := dial(t, srv)
	defer conn.CloseNow()

	go func() { _, _, _ = conn.Read(context.Background()) }()

	if err := waitServe(t, result); !errors.Is(err, ErrHubClosed) {
		t.Fatalf("Serve() = %v, want ErrHubClosed", err)
	}
}
