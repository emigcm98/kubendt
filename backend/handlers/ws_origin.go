package handlers

import (
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/gorilla/websocket"
)

// A socket opens a shell or a capture on a pod with the browser's cookie, so
// the page that asks has to be ours: the backend's own host or an origin of
// CORS_ALLOWED_ORIGINS by name. The CORS middleware already refuses the rest
// before the upgrade; this is the same rule at the upgrade itself, and
// without the list's wildcard, which says nothing about who may hold a shell.
var (
	socketOriginsMu sync.RWMutex
	socketOrigins   []string
)

// SetSocketOrigins gives the sockets the CORS list, exact origins only.
func SetSocketOrigins(origins []string) {
	var exact []string
	for _, o := range origins {
		if o != "*" && !strings.HasPrefix(o, "/") {
			exact = append(exact, o)
		}
	}
	socketOriginsMu.Lock()
	socketOrigins = exact
	socketOriginsMu.Unlock()
}

// socketOriginAllowed lets through a request with no Origin, which no
// browser sends, the backend's own host, and the listed origins.
func socketOriginAllowed(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" || origin == "http://"+r.Host || origin == "https://"+r.Host {
		return true
	}
	socketOriginsMu.RLock()
	defer socketOriginsMu.RUnlock()
	return slices.Contains(socketOrigins, origin)
}

var upgrader = websocket.Upgrader{CheckOrigin: socketOriginAllowed}
