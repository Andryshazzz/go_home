package notification

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/prometheus/client_golang/prometheus/promhttp"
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

func scrapeConnections(t *testing.T) float64 {
	t.Helper()

	rec := httptest.NewRecorder()
	promhttp.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/metrics", nil))

	for _, line := range strings.Split(rec.Body.String(), "\n") {
		if value, ok := strings.CutPrefix(line, "notification_websocket_connections "); ok {
			v, err := strconv.ParseFloat(value, 64)
			if err != nil {
				t.Fatalf("parse metric %q: %v", line, err)
			}

			return v
		}
	}

	t.Fatal("notification_websocket_connections not found in /metrics")

	return 0
}

func waitConnections(t *testing.T, want float64) {
	t.Helper()

	deadline := time.Now().Add(5 * time.Second)
	for scrapeConnections(t) != want {
		if time.Now().After(deadline) {
			t.Fatalf("notification_websocket_connections = %v, want %v", scrapeConnections(t), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestConnectionsGauge(t *testing.T) {
	h := NewHub()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = h.Serve(w, r, "user-1")
	}))
	t.Cleanup(srv.Close)

	base := scrapeConnections(t)

	first := dial(t, srv)
	second := dial(t, srv)
	waitConnections(t, base+2)

	_ = first.Close(websocket.StatusNormalClosure, "")
	_ = second.Close(websocket.StatusNormalClosure, "")
	waitConnections(t, base)
}
