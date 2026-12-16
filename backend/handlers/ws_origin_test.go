package handlers

import (
	"net/http/httptest"
	"testing"
)

func TestSocketOrigin(t *testing.T) {
	SetSocketOrigins([]string{"http://localhost:3000", "*", "/^https://.*$/"})
	t.Cleanup(func() { SetSocketOrigins(nil) })
	for name, tc := range map[string]struct {
		host, origin string
		want         bool
	}{
		"a script, no Origin":              {"kubendt.example.org", "", true},
		"the UI on the backend's own host": {"kubendt.example.org", "https://kubendt.example.org", true},
		"the same host on a NodePort":      {"10.0.0.5:30080", "http://10.0.0.5:30080", true},
		"the development frontend, listed": {"localhost:8080", "http://localhost:3000", true},
		"another site":                     {"kubendt.example.org", "https://evil.example", false},
		"the same name on another port":    {"kubendt.example.org", "https://kubendt.example.org:8443", false},
		"a sandboxed page":                 {"kubendt.example.org", "null", false},
	} {
		r := httptest.NewRequest("GET", "/shell/ws/lab/r-0", nil)
		r.Host = tc.host
		if tc.origin != "" {
			r.Header.Set("Origin", tc.origin)
		}
		if got := socketOriginAllowed(r); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}
