package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// A socket nobody writes on still carries pings, and they end with it.
func TestKeepAlivePingsAnIdleSocket(t *testing.T) {
	prev := wsPingPeriod
	wsPingPeriod = 20 * time.Millisecond
	t.Cleanup(func() { wsPingPeriod = prev })

	done := make(chan struct{})
	stopped := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		keepAlive(ws, done)
		close(stopped)
	}))
	defer srv.Close()

	client, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	var pings atomic.Int32
	client.SetPingHandler(func(string) error { pings.Add(1); return nil })
	go func() {
		for {
			if _, _, err := client.ReadMessage(); err != nil {
				return
			}
		}
	}()

	time.Sleep(200 * time.Millisecond)
	if n := pings.Load(); n < 3 {
		t.Fatalf("an idle socket should have been pinged several times, got %d", n)
	}
	close(done)
	select {
	case <-stopped:
	case <-time.After(time.Second):
		t.Fatal("the pings should end with the stream")
	}
}
