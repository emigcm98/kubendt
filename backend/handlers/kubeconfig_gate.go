package handlers

import (
	"net/http"
	"strings"

	"kubendt/kubeclient"

	"github.com/gin-gonic/gin"
)

// kubeconfigGateAllowlist are the path prefixes that stay reachable even when
// no kubeconfig is loaded: infrastructure endpoints and the ones needed to
// actually load a kubeconfig. Everything else requires a configured client.
var kubeconfigGateAllowlist = []string{
	"/healthz",
	"/readyz",
	"/version",
	"/auth",
	"/kube",
	"/backend",
	"/swagger",
}

// clusterSilent is what a request gets while the backend waits for the
// cluster it started on.
const clusterSilent = "The cluster's API does not answer. KubeNDT keeps trying and goes on by itself when it does."

// waitingAllowlist is what answers while the backend waits for its cluster:
// the health endpoints and what the UI needs to say what is happening.
var waitingAllowlist = []string{
	"/healthz",
	"/readyz",
	"/version",
	"/auth/me",
	"/auth/login",
	"/auth/logout",
	"/auth/sso",
	"/swagger",
}

// RequireClusterAnswered answers 503 CLUSTER_UNREACHABLE while the backend
// waits for a cluster that did not answer at start. It runs ahead of the
// session check: without the accounts a session or a token cannot be told
// good from bad, and a 401 would send a signed-in page to a login that cannot
// work and tell a script its token was revoked.
func RequireClusterAnswered() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodOptions || !kubeclient.Waiting() {
			c.Next()
			return
		}
		path := c.Request.URL.Path
		for _, prefix := range waitingAllowlist {
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				c.Next()
				return
			}
		}
		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
			"error": clusterSilent,
			"code":  "CLUSTER_UNREACHABLE",
		})
	}
}

// RequireKubeconfig blocks cluster-dependent requests with 503 NO_KUBECONFIG
// while the server has no usable Kubernetes client. Being an allowlist, any
// route added later is gated by default. CORS preflight (OPTIONS) is let
// through so the browser can still learn the real response.
func RequireKubeconfig() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.Method == http.MethodOptions || kubeclient.IsConfigured() {
			c.Next()
			return
		}

		path := c.Request.URL.Path
		for _, prefix := range kubeconfigGateAllowlist {
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				c.Next()
				return
			}
		}

		c.AbortWithStatusJSON(http.StatusServiceUnavailable, gin.H{
			"error": "No kubeconfig configured. Load a kubeconfig to begin.",
			"code":  "NO_KUBECONFIG",
		})
	}
}
