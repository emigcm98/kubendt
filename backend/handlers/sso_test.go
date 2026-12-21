package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"kubendt/auth"
	"kubendt/kubeclient"

	"github.com/gin-gonic/gin"
)

func ssoRouter() *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.GET("/auth/me", AuthMe)
	r.GET("/auth/sso/start", SSOStart)
	r.GET("/auth/sso/callback", SSOCallback)
	return r
}

// ssoIssuer is a provider as far as its discovery goes, which is all a
// sign-in needs to start. Its token endpoint takes no code.
func ssoIssuer(t *testing.T) string {
	t.Helper()
	var base string
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": base, "authorization_endpoint": base + "/authorize", "token_endpoint": base + "/token", "jwks_uri": base + "/jwks",
		})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	base = server.URL
	t.Setenv("KUBENDT_OIDC_ENABLED", "true")
	t.Setenv("KUBENDT_OIDC_NAME", "authentik")
	t.Setenv("KUBENDT_OIDC_ISSUER", base)
	t.Setenv("KUBENDT_OIDC_CLIENT_ID", "kubendt")
	t.Setenv("KUBENDT_OIDC_CLIENT_SECRET", "the-secret")
	t.Setenv("KUBENDT_OIDC_REDIRECT_URL", "http://localhost:8080/auth/sso/callback")
	return base
}

func ssoGet(r *gin.Engine, path string, cookies ...*http.Cookie) *http.Response {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	r.ServeHTTP(w, req)
	return w.Result()
}

func cookieNamed(res *http.Response, name string) *http.Cookie {
	for _, c := range res.Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// A sign-in starts at the provider with a state the browser keeps, and an
// answer that is not that sign-in's, or that the provider refused, ends at
// the login page with a word for it and no session.
func TestSSOStartAndCallback(t *testing.T) {
	t.Setenv("KUBENDT_AUTH_DISABLED", "")
	t.Setenv("KUBENDT_ADMIN_PASSWORD", "pw")
	if err := auth.Init(); err != nil {
		t.Fatal(err)
	}
	r := ssoRouter()

	// Not set up: nothing offered, nothing started.
	t.Setenv("KUBENDT_OIDC_ENABLED", "")
	var me map[string]any
	_ = json.NewDecoder(ssoGet(r, "/auth/me").Body).Decode(&me)
	if _, offered := me["sso"]; offered {
		t.Errorf("a provider offered with none set up: %v", me)
	}
	if got := ssoGet(r, "/auth/sso/start").Header.Get("Location"); got != "/?sso=off" {
		t.Errorf("a start with no provider: %q", got)
	}

	issuer := ssoIssuer(t)
	_ = json.NewDecoder(ssoGet(r, "/auth/me").Body).Decode(&me)
	if offer, _ := me["sso"].(map[string]any); offer["name"] != "authentik" {
		t.Errorf("the provider as the login page learns it: %v", me)
	}

	res := ssoGet(r, "/auth/sso/start?return=http://evil.example")
	target, err := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound || err != nil || !strings.HasPrefix(target.String(), issuer+"/authorize?") {
		t.Fatalf("the start: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	state := cookieNamed(res, ssoCookie)
	if state == nil || !state.HttpOnly || state.SameSite != http.SameSiteLaxMode || state.MaxAge != 600 {
		t.Fatalf("the state's cookie: %+v", state)
	}
	st, ok := auth.OpenSSOState(state.Value)
	if !ok || st.State != target.Query().Get("state") || st.Return != "" {
		t.Fatalf("the state kept, with no address outside the list to go back to: %+v %v", st, ok)
	}

	back := func(path string, cookies ...*http.Cookie) (string, *http.Response) {
		res := ssoGet(r, path, cookies...)
		if cookieNamed(res, auth.CookieName) != nil {
			t.Errorf("%s gave a session", path)
		}
		if gone := cookieNamed(res, ssoCookie); gone == nil || gone.MaxAge >= 0 {
			t.Errorf("%s left the state's cookie: %+v", path, gone)
		}
		return res.Header.Get("Location"), res
	}
	if got, _ := back("/auth/sso/callback?code=c&state=" + st.State); got != "/?sso=state" {
		t.Errorf("an answer with no sign-in started: %q", got)
	}
	if got, _ := back("/auth/sso/callback?code=c&state=another", state); got != "/?sso=state" {
		t.Errorf("an answer to another sign-in: %q", got)
	}
	if got, _ := back("/auth/sso/callback?error=access_denied&state="+st.State, state); got != "/?sso=provider" {
		t.Errorf("a sign-in the provider refused: %q", got)
	}
	if got, _ := back("/auth/sso/callback?code=c&state="+st.State, state); got != "/?sso=failed" {
		t.Errorf("a code the provider does not take: %q", got)
	}

	// The development UI is at another origin, listed, and gets its answers.
	SetSocketOrigins([]string{"http://localhost:3000"})
	t.Cleanup(func() { SetSocketOrigins(nil) })
	res = ssoGet(r, "/auth/sso/start?return=http://localhost:3000")
	state = cookieNamed(res, ssoCookie)
	st, _ = auth.OpenSSOState(state.Value)
	if got, _ := back("/auth/sso/callback?error=access_denied&state="+st.State, state); got != "http://localhost:3000/?sso=provider" {
		t.Errorf("back to the listed origin: %q", got)
	}

	kubeclient.SetWaiting(true)
	t.Cleanup(func() { kubeclient.SetWaiting(false) })
	if got := ssoGet(r, "/auth/sso/start").Header.Get("Location"); got != "/?sso=cluster" {
		t.Errorf("a start with no cluster to keep the account in: %q", got)
	}
}
