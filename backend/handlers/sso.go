package handlers

import (
	"crypto/subtle"
	"net/http"
	"net/url"
	"slices"

	"kubendt/applog"
	"kubendt/auth"
	"kubendt/kubeclient"

	"github.com/gin-gonic/gin"
)

// Sign-in with a provider is two redirects. The browser goes to the
// provider from /auth/sso/start and comes back to /auth/sso/callback with a
// code, which the backend trades for who signed in; then it gets the same
// session cookie a password gives, and is sent to the UI. A sign-in that
// fails goes to the UI too, with a word for the login page to explain.

const ssoCookie = "kubendt_sso"

// The state's cookie is Lax and not Strict as the session's is: it has to
// come back on the provider's redirect, which starts at another site.
func setSSOCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     ssoCookie,
		Value:    value,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   cookieSecure(),
		MaxAge:   maxAge,
	})
}

// ssoReturn is where the UI is: the backend's own host, which a relative
// address reaches, unless the page that asked is at a listed origin, as the
// development UI is. Nothing else is ever redirected to.
func ssoReturn(origin string) string {
	socketOriginsMu.RLock()
	defer socketOriginsMu.RUnlock()
	if origin != "" && slices.Contains(socketOrigins, origin) {
		return origin
	}
	return ""
}

func ssoBack(c *gin.Context, to, code string) {
	target := to + "/"
	if code != "" {
		target += "?sso=" + url.QueryEscape(code)
	}
	c.Redirect(http.StatusFound, target)
}

// SSOStart sends the browser to the provider.
func SSOStart(c *gin.Context) {
	to := ssoReturn(c.Query("return"))
	if !auth.Enabled() {
		ssoBack(c, to, "")
		return
	}
	if kubeclient.Waiting() {
		ssoBack(c, to, "cluster")
		return
	}
	target, st, err := auth.SSOStart(c.Request.Context(), to)
	if err != nil {
		applog.Warnf("Sign-in with the provider could not start: %v", err)
		ssoBack(c, to, auth.SSOCode(err))
		return
	}
	sealed, err := auth.SealSSOState(st)
	if err != nil {
		ssoBack(c, to, "failed")
		return
	}
	setSSOCookie(c, sealed, 600)
	c.Redirect(http.StatusFound, target)
}

// SSOCallback is where the provider sends the browser back.
func SSOCallback(c *gin.Context) {
	raw, _ := c.Cookie(ssoCookie)
	setSSOCookie(c, "", -1)
	st, ok := auth.OpenSSOState(raw)
	to := ssoReturn(st.Return)
	if !ok || subtle.ConstantTimeCompare([]byte(c.Query("state")), []byte(st.State)) != 1 {
		ssoBack(c, to, auth.SSOCode(auth.ErrSSOState))
		return
	}
	if refused := c.Query("error"); refused != "" {
		// Quoted: the two come from the address, and may hold anything.
		applog.Warnf("The provider refused a sign-in: %q %q", refused, c.Query("error_description"))
		ssoBack(c, to, "provider")
		return
	}
	p, err := auth.SSOFinish(c.Request.Context(), c.Query("code"), st)
	if err != nil {
		applog.Warnf("Sign-in with the provider refused: %v", err)
		ssoBack(c, to, auth.SSOCode(err))
		return
	}
	session, err := auth.CreateSession(p.Identity)
	if err != nil {
		ssoBack(c, to, "failed")
		return
	}
	setSessionCookie(c, session)
	applog.Infof("%s signed in with the provider", p.Identity)
	ssoBack(c, to, "")
}

// ssoOffer is what the login page learns of the provider, nothing while it
// is off or lacks a setting.
func ssoOffer() gin.H {
	c := auth.OIDC()
	if !c.Usable() {
		return nil
	}
	return gin.H{"name": c.Name}
}
