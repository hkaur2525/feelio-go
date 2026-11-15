package server

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/hkaur2525/feelio/internal/web"
)

// Regression: WebSocket upgrades must work through the *whole* middleware chain
// (request id, recover, access log, security headers, compression). A wrapper that
// hides http.Hijacker (as chi's compressor and our access logger once did) makes
// every call fail with a 500 even though handler-level tests pass.
func TestWebSocketUpgradeWorksThroughFullMiddlewareStack(t *testing.T) {
	up := websocket.Upgrader{}
	echo := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			kind, msg, err := c.ReadMessage()
			if err != nil {
				return
			}
			_ = c.WriteMessage(kind, msg)
		}
	})
	h := New(Deps{
		Log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		WS:       echo,
		Security: web.SecurityOptions{CSP: web.CSPEnforce, HSTS: true},
	})
	srv := httptest.NewServer(h)
	defer srv.Close()

	c, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/call", nil)
	if err != nil {
		status := 0
		if resp != nil {
			status = resp.StatusCode
		}
		t.Fatalf("upgrade through the full stack failed: %v (status %d)", err, status)
	}
	defer c.Close()

	_ = c.UnderlyingConn().SetDeadline(time.Now().Add(5 * time.Second))
	if err := c.WriteMessage(websocket.BinaryMessage, []byte{1, 2, 3, 4}); err != nil {
		t.Fatal(err)
	}
	kind, msg, err := c.ReadMessage()
	if err != nil || kind != websocket.BinaryMessage || len(msg) != 4 {
		t.Fatalf("echo = %d %v %v", kind, msg, err)
	}
	_ = resp
}
