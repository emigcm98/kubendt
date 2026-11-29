package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kubendt/auth"
	"kubendt/kubeclient"

	"github.com/gin-gonic/gin"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

// silentCluster gives the backend a client for an API that is not there and
// marks the start as waiting for it, as main does.
func silentCluster(t *testing.T) *gin.Engine {
	t.Helper()
	gone := httptest.NewServer(http.NotFoundHandler())
	gone.Close()
	cs, err := kubernetes.NewForConfig(&rest.Config{Host: gone.URL})
	if err != nil {
		t.Fatal(err)
	}
	prev := kubeclient.Clientset
	kubeclient.Clientset = cs
	if kubeclient.CheckCluster(t.Context()) == nil {
		t.Fatal("a closed port answered")
	}
	kubeclient.SetWaiting(true)
	t.Setenv("KUBENDT_AUTH_DISABLED", "")
	if err := auth.Init(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		kubeclient.SetWaiting(false)
		kubeclient.Clientset = prev
		// The package's other tests run as they did: no cluster, no auth.
		t.Setenv("KUBENDT_AUTH_DISABLED", "true")
		_ = auth.Init()
	})

	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(RequireClusterAnswered(), RequireAuth(), RequireKubeconfig())
	r.GET("/readyz", Readyz)
	r.POST("/auth/login", Login)
	r.GET("/namespaces", func(c *gin.Context) { c.JSON(http.StatusOK, gin.H{}) })
	return r
}

func answer(r *gin.Engine, method, path, body string) (int, map[string]any) {
	w := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func TestASilentClusterAtStartIsSaidNotFailed(t *testing.T) {
	r := silentCluster(t)

	code, body := answer(r, http.MethodGet, "/readyz", "")
	checks, _ := body["checks"].(map[string]any)
	if code != http.StatusOK || body["status"] != "degraded" || checks["kubernetes"] != kubeclient.ClusterUnreachable {
		t.Errorf("/readyz must stay 200 so the backend keeps its Service, got %d %v", code, body)
	}
	code, body = answer(r, http.MethodPost, "/auth/login", `{"password":"anything"}`)
	if code != http.StatusServiceUnavailable || body["code"] != "CLUSTER_UNREACHABLE" {
		t.Errorf("a login while the accounts cannot be read: %d %v", code, body)
	}
	// With no session, with a cookie and with a token alike: none can be
	// checked, so none is told it is wrong.
	for _, header := range [][2]string{{"", ""}, {"Cookie", "kubendt_session=signed-by-an-earlier-process"}, {"Authorization", "Bearer kndt_a-token"}} {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/namespaces", nil)
		if header[0] != "" {
			req.Header.Set(header[0], header[1])
		}
		r.ServeHTTP(w, req)
		if w.Code != http.StatusServiceUnavailable || !strings.Contains(w.Body.String(), "CLUSTER_UNREACHABLE") {
			t.Errorf("a cluster request while waiting (%s): %d %s", header[0], w.Code, w.Body.String())
		}
	}

	// Once the start's work is done the wait is over and the session check
	// is the one that answers.
	kubeclient.SetWaiting(false)
	if code, _ = answer(r, http.MethodGet, "/namespaces", ""); code != http.StatusUnauthorized {
		t.Errorf("after the wait a request with no session: %d", code)
	}
}
