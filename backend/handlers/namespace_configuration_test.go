package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kubendt/auth"
	"kubendt/helpers"
	"kubendt/types"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// Configuring is about how a lab is worked on, so its owner turns it off and
// on, where the external network is the site's and an admin's.
func TestConfigurationIsTheOwnersWord(t *testing.T) {
	perm, known := RoutePermission("PUT", "/namespaces/configuration/:namespace")
	if !known || perm != auth.PermOwn {
		t.Fatalf("the route needs %q", perm)
	}
	if !auth.LevelGrants(auth.LevelOwner, perm) {
		t.Error("the owner of the namespace may not use it")
	}
	if auth.LevelGrants(auth.LevelEditor, perm) {
		t.Error("an editor may use it")
	}
}

func TestConfigurationSaysWhichWay(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, body := range []string{`{}`, `{"configuration":null}`, `{"configuration":"off"}`, ``} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest("PUT", "/namespaces/configuration/lab", strings.NewReader(body))
		PutNamespaceConfiguration(c)
		if w.Code != http.StatusBadRequest {
			t.Errorf("%q answers %d: %s", body, w.Code, w.Body.String())
		}
	}
}

// What a namespace is made with is checked before the cluster is asked for
// anything: its external network is an admin's, and a guest has a level.
func TestCreateNamespaceChecksWhatItStartsWith(t *testing.T) {
	t.Setenv("KUBENDT_AUTH_DISABLED", "")
	if !auth.Enabled() {
		t.Setenv("KUBENDT_ADMIN_PASSWORD", "pw")
		_ = auth.Init()
	}
	gin.SetMode(gin.TestMode)
	create := func(p *auth.Principal, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/namespaces/", strings.NewReader(body))
		c.Request.Header.Set("Content-Type", "application/json")
		if p != nil {
			c.Set("principal", p)
		}
		CreateNamespace(c)
		return w
	}
	user := &auth.Principal{Identity: "alice", Role: auth.RoleUser, Roles: []string{auth.RoleUser}}
	for _, body := range []string{`{"namespace":"lab","external":true}`, `{"namespace":"lab","external":false}`} {
		if w := create(user, body); w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), "FORBIDDEN") {
			t.Errorf("%s from an account that is no admin answers %d: %s", body, w.Code, w.Body.String())
		}
	}
}

func TestGuestsAreAccountsWithALevel(t *testing.T) {
	known := func(name string) bool { return name != "nobody" }
	if said := guestsWrong("alice", map[string]string{"bob": "boss"}, known); !strings.Contains(said, "bob: a guest's level") {
		t.Errorf("a level that is none: %q", said)
	}
	// An account that is not there is said before a level that is none.
	if said := guestsWrong("alice", map[string]string{"bob": "boss", "nobody": "viewer"}, known); said != "no such user: nobody" {
		t.Errorf("an account that is not there: %q", said)
	}
	guests := map[string]string{"alice": "editor", "bob": "operator"}
	if said := guestsWrong("alice", guests, known); said != "" || len(guests) != 1 || guests["bob"] != "operator" {
		t.Errorf("the owner is nobody's guest: %q %v", said, guests)
	}
	if said := guestsWrong("", nil, known); said != "" {
		t.Errorf("nobody else in it: %q", said)
	}
}

// Off, configure and the plan that takes configuration away answer before
// anything else of the request is looked at.
func TestConfigureIsRefusedWhereItIsOff(t *testing.T) {
	gin.SetMode(gin.TestMode)
	prevCheck, prevOn := checkConfiguration, configurationOn
	checkConfiguration = func(_ string, targets []types.PodConfig) error {
		if len(targets) == 0 {
			return nil
		}
		return fmt.Errorf("%w: %s configures a node", helpers.ErrConfigurationOff, targets[0].Actions[0].Type)
	}
	configurationOn = func(string) (bool, error) { return false, nil }
	t.Cleanup(func() { checkConfiguration, configurationOn = prevCheck, prevOn })

	ask := func(handler gin.HandlerFunc, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		c.Params = gin.Params{{Key: "namespace", Value: "by-hand"}}
		handler(c)
		return w
	}
	refused := func(what string, w *httptest.ResponseRecorder) {
		t.Helper()
		if w.Code != http.StatusForbidden || !strings.Contains(w.Body.String(), `"code":"CONFIGURATION_OFF"`) {
			t.Errorf("%s answers %d: %s", what, w.Code, w.Body.String())
		}
	}
	w := ask(ConfigureNetwork, `{"targets":[{"pod":"r1-0","actions":[{"type":"set_ip","iface":"eth1","cidr":"10.0.0.1/24"}]}]}`)
	refused("a driver's action", w)
	if !strings.Contains(w.Body.String(), "set_ip configures a node") {
		t.Errorf("it names what was asked: %s", w.Body.String())
	}
	refused("a plan", ask(UndoConf, `{"rows":[{"pod":"r1-0","id":7}]}`))

	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	if configurationRefused(c, "by-hand", nil) {
		t.Error("a request with no action of a node is refused")
	}
	// A namespace that is not there is the rest of the request's to say.
	checkConfiguration = func(string, []types.PodConfig) error {
		return apierrors.NewNotFound(schema.GroupResource{Resource: "namespaces"}, "gone")
	}
	if configurationRefused(c, "gone", nil) {
		t.Error("a namespace that is not there is refused here")
	}
}
