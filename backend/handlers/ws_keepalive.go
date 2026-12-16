package handlers

import (
	"time"

	"github.com/gorilla/websocket"
)

// wsPingPeriod sits under a proxy's idle timeout, nginx's default of a
// minute included.
var wsPingPeriod = 30 * time.Second

// keepAlive pings the browser until done closes, so a socket with nothing to
// say, an idle shell or a quiet log, is not cut by a proxy for being idle.
// WriteControl may run next to the handler's own writes.
func keepAlive(ws *websocket.Conn, done <-chan struct{}) {
	t := time.NewTicker(wsPingPeriod)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case <-t.C:
			if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(captureWriteWait)); err != nil {
				return
			}
		}
	}
}
