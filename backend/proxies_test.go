package main

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestTrustedProxiesSetting(t *testing.T) {
	for value, want := range map[string]int{
		"":                            len(privateNetworks),
		" private ":                   len(privateNetworks),
		"none":                        0,
		"203.0.113.7":                 1,
		"203.0.113.0/24, 2001:db8::1": 2,
		"private,203.0.113.7":         len(privateNetworks) + 1,
	} {
		got, err := trustedProxies(value)
		if err != nil || len(got) != want {
			t.Errorf("%q: %v %v, want %d entries", value, got, err, want)
		}
	}
	for _, value := range []string{"none,private", "proxy.example.org", "10.0.0.0/33", "all"} {
		if got, err := trustedProxies(value); err == nil {
			t.Errorf("%q should be refused, got %v", value, got)
		}
	}
}

// Who the backend takes a request to come from, for the login limit: what a
// trusted proxy forwards, and never what the client itself wrote.
func TestClientAddressBehindProxies(t *testing.T) {
	gin.SetMode(gin.TestMode)
	clientOf := func(setting, remote, forwarded string) string {
		t.Helper()
		proxies, err := trustedProxies(setting)
		if err != nil {
			t.Fatal(err)
		}
		r := gin.New()
		if err := r.SetTrustedProxies(proxies); err != nil {
			t.Fatal(err)
		}
		r.GET("/", func(c *gin.Context) { c.String(http.StatusOK, c.ClientIP()) })
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.RemoteAddr = remote + ":40000"
		if forwarded != "" {
			req.Header.Set("X-Forwarded-For", forwarded)
		}
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w.Body.String()
	}
	for name, tc := range map[string]struct{ setting, remote, forwarded, want string }{
		"the UI's nginx behind a site's proxy and a NodePort": {"", "10.244.5.105", "198.51.100.7, 10.244.0.0", "198.51.100.7"},
		"a header the client wrote itself":                    {"", "10.244.5.105", "192.0.2.1, 198.51.100.7, 10.244.0.0", "198.51.100.7"},
		"the UI's nginx of the compose":                       {"", "172.18.0.3", "192.168.1.50", "192.168.1.50"},
		"a public address is no proxy":                        {"", "203.0.113.9", "192.0.2.1", "203.0.113.9"},
		"nobody trusted":                                      {"none", "10.244.5.105", "198.51.100.7", "10.244.5.105"},
		"a proxy on a public address, listed":                 {"private,203.0.113.7", "10.244.5.105", "198.51.100.7, 203.0.113.7", "198.51.100.7"},
		"the same proxy, not listed":                          {"", "10.244.5.105", "198.51.100.7, 203.0.113.7", "203.0.113.7"},
		"no header":                                           {"", "127.0.0.1", "", "127.0.0.1"},
	} {
		if got := clientOf(tc.setting, tc.remote, tc.forwarded); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
}
