package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kubendt/auth"

	"github.com/gin-gonic/gin"
)

// The owner of a namespace shares it, but only an admin turns its external
// network on or off.
func TestExternalIsAnAdminsWord(t *testing.T) {
	perm, known := RoutePermission("PUT", "/namespaces/external/:namespace")
	if !known || perm != auth.PermAdmin {
		t.Fatalf("the route needs %q", perm)
	}
	if auth.LevelGrants(auth.LevelOwner, perm) {
		t.Error("the owner of the namespace may use it")
	}
}

func TestExternalSaysWhichWay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, body := range []string{`{}`, `{"external":null}`, `{"external":"off"}`, ``} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("PUT", "/namespaces/external/lab", strings.NewReader(body))
		PutNamespaceExternal(c)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%q answers %d: %s", body, w.Code, w.Body.String())
		}
	}
}
