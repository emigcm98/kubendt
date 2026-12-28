package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kubendt/handlers"

	"github.com/gin-gonic/gin"
)

func TestAllowedOrigins(t *testing.T) {
	for value, want := range map[string]string{
		"":                                      defaultOrigin,
		" , ":                                   defaultOrigin,
		"https://a.example, https://b.example ": "https://a.example|https://b.example",
	} {
		if got := strings.Join(allowedOrigins(value), "|"); got != want {
			t.Errorf("%q: %s, want %s", value, got, want)
		}
	}
}

// A page of another site must not get as far as a socket's handler: a shell
// into a pod opens with the browser's cookie. Refused before the upgrade, on
// every socket there is.
func TestAnotherSitesPageOpensNoSocket(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	useCORS(router)
	SetupRoutes(router)
	sockets := 0
	for _, r := range router.Routes() {
		socket := strings.Contains(r.Path, "/ws/") || strings.Contains(r.Path, "/logstream/")
		if r.Method != http.MethodGet || !socket {
			continue
		}
		sockets++
		path := strings.NewReplacer(":namespace", "lab", ":podName", "r-0", ":interface", "eth1").Replace(r.Path)
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "kubendt.example.org"
		req.Header.Set("Origin", "https://evil.example")
		req.Header.Set("Connection", "Upgrade")
		req.Header.Set("Upgrade", "websocket")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Errorf("%s from another site: %d, want 403", r.Path, w.Code)
		}
	}
	if sockets != 5 {
		t.Errorf("expected the five sockets, found %d: a new one has to be in this test's net", sockets)
	}
}

// The browser asks before it sends the edit's header from another origin, as
// the dev frontend's is.
func TestTheEditsHeaderIsAllowedAcrossOrigins(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	useCORS(router)
	SetupRoutes(router)
	req := httptest.NewRequest(http.MethodOptions, "/namespaces/edit/lab", nil)
	req.Header.Set("Origin", defaultOrigin)
	req.Header.Set("Access-Control-Request-Method", http.MethodPut)
	req.Header.Set("Access-Control-Request-Headers", strings.ToLower(handlers.EditHeader))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if !strings.Contains(strings.ToLower(w.Header().Get("Access-Control-Allow-Headers")), strings.ToLower(handlers.EditHeader)) {
		t.Errorf("allowed headers: %q", w.Header().Get("Access-Control-Allow-Headers"))
	}
}
