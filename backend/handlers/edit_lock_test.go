package handlers

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kubendt/auth"
	"kubendt/helpers"

	"github.com/gin-gonic/gin"
)

// What a route does while another edits the lab, spelled out for every route
// that names a namespace and is not a read. A new one has to be placed here.
func TestWhatWaitsForAnEdit(t *testing.T) {
	goesOn := map[string]bool{
		"POST /network/diff-network/:namespace":                         true,
		"POST /network/undo-conf/:namespace":                            true,
		"POST /namespaces/edit/:namespace":                              true,
		"PUT /namespaces/edit/:namespace":                               true,
		"DELETE /namespaces/edit/:namespace":                            true,
		"PUT /namespaces/access/:namespace":                             true,
		"PUT /namespaces/external/:namespace":                           true,
		"PUT /namespaces/configuration/:namespace":                      true,
		"DELETE /state/:namespace/:kind/:name":                          true,
		"POST /capture/clear/:namespace/:podName/:container":            true,
		"DELETE /drivers/history/:id":                                   false,
		"DELETE /network/clear-topology/:namespace":                     false,
		"DELETE /namespaces/:namespace":                                 false,
		"POST /network/deploy-network/:namespace":                       false,
		"POST /network/modify-network/:namespace":                       false,
		"POST /network/configure/:namespace":                            false,
		"POST /network/positions/:namespace":                            false,
		"PUT /network/layout/:namespace":                                false,
		"PUT /network/node-icon/:namespace/:node":                       false,
		"PATCH /pods/restart/:namespace/:podName":                       false,
		"POST /pods/expose/:namespace/:podName":                         false,
		"DELETE /pods/expose/:namespace/:podName/:port":                 false,
		"POST /file-ops/:namespace/folder":                              false,
		"POST /file-ops/:namespace/import":                              false,
		"POST /file-ops/:namespace/rename":                              false,
		"DELETE /files/:namespace":                                      false,
		"POST /files/:namespace/":                                       false,
		"PUT /files/:namespace/*filename":                               false,
		"PUT /file-meta/:namespace/*filename":                           false,
		"DELETE /files/:namespace/*filename":                            false,
		"DELETE /drivers/history/namespace/:namespace":                  false,
		"DELETE /drivers/history/namespace/:namespace/pod/:podName":     false,
		"DELETE /drivers/history/namespace/:namespace/pod/:podName/:id": false,
	}
	for _, rule := range RouteRules() {
		route := rule.Method + " " + rule.Path
		waits := WaitsForEdit(rule.Method, rule.Path)
		if rule.Method == http.MethodGet || (!strings.Contains(rule.Path, ":namespace") && rule.Path != "/drivers/history/:id") {
			if waits {
				t.Errorf("%s changes no lab and waits for the edit", route)
			}
			continue
		}
		on, placed := goesOn[route]
		if !placed {
			t.Errorf("%s is not said to wait or to go on", route)
		} else if waits == on {
			t.Errorf("%s: waits %v", route, waits)
		}
	}
}

func withEdit(t *testing.T, edit *helpers.EditLock, err error) {
	t.Helper()
	prev := currentEdit
	currentEdit = func(string) (*helpers.EditLock, error) { return edit, err }
	t.Cleanup(func() { currentEdit = prev })
}

func TestAnEditHoldsBackWhatIsNotIts(t *testing.T) {
	r := accessRouter(t, nil, nil)
	guarded := gin.New()
	guarded.Use(RequireNoOtherEdit())
	for _, route := range r.Routes() {
		guarded.Handle(route.Method, route.Path, func(c *gin.Context) { c.Status(http.StatusOK) })
	}
	ana := &helpers.EditLock{By: "ana", StartedAt: "2026-12-28T10:32:00Z", ID: "id-1"}
	cases := []struct {
		name         string
		edit         *helpers.EditLock
		err          error
		method, path string
		id           string
		want         int
		code         string
	}{
		{"nobody edits", nil, nil, "POST", "/network/modify-network/lab", "", 200, ""},
		{"another edits", ana, nil, "POST", "/network/modify-network/lab", "", 409, "BEING_EDITED"},
		{"the edit's own", ana, nil, "POST", "/network/modify-network/lab", "id-1", 200, ""},
		{"an id of before", ana, nil, "POST", "/network/modify-network/lab", "id-2", 409, "EDIT_LOST"},
		{"an id with no edit", nil, nil, "POST", "/network/modify-network/lab", "id-1", 409, "EDIT_LOST"},
		{"a history entry finds its lab", ana, nil, "DELETE", "/drivers/history/42", "", 409, "BEING_EDITED"},
		{"the owner's deletion", ana, nil, "DELETE", "/namespaces/lab", "", 409, "BEING_EDITED"},
		{"sharing goes on", ana, nil, "PUT", "/namespaces/access/lab", "", 200, ""},
		{"reading goes on", ana, nil, "GET", "/pods/lab", "", 200, ""},
		{"a shell goes on", ana, nil, "GET", "/shell/ws/lab/r1-0", "", 200, ""},
		{"the difference goes on", ana, nil, "POST", "/network/diff-network/lab", "", 200, ""},
		{"creating a namespace", ana, nil, "POST", "/namespaces/", "", 200, ""},
		{"not known", nil, errors.New("down"), "POST", "/network/modify-network/lab", "", 500, ""},
	}
	for _, c := range cases {
		withEdit(t, c.edit, c.err)
		req := httptest.NewRequest(c.method, c.path, nil)
		if c.id != "" {
			req.Header.Set(EditHeader, c.id)
		}
		w := httptest.NewRecorder()
		guarded.ServeHTTP(w, req)
		if w.Code != c.want || !strings.Contains(w.Body.String(), c.code) {
			t.Errorf("%s: %d %s, want %d %s", c.name, w.Code, w.Body.String(), c.want, c.code)
		}
		if strings.Contains(w.Body.String(), "id-1") {
			t.Errorf("%s: the answer gives the edit's id away: %s", c.name, w.Body.String())
		}
	}
}

func TestTheRefusalNamesWhoEdits(t *testing.T) {
	for by, want := range map[string]string{"ana": "'ana' is editing this lab", "": "Someone is editing this lab"} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		writeBeingEdited(c, &helpers.EditLock{By: by, StartedAt: "2026-12-28T10:32:00Z", ID: "id-1"})
		if !strings.Contains(w.Body.String(), want) || !strings.Contains(w.Body.String(), "2026-12-28T10:32:00Z") {
			t.Errorf("%q: %s", by, w.Body.String())
		}
	}
}

func TestWhoEndsAnEditFromOutside(t *testing.T) {
	t.Setenv("KUBENDT_AUTH_DISABLED", "")
	if !auth.Enabled() {
		t.Setenv("KUBENDT_ADMIN_PASSWORD", "pw")
		_ = auth.Init()
	}
	user := func(name string) *auth.Principal {
		return &auth.Principal{Identity: name, Role: auth.RoleUser, Roles: []string{auth.RoleUser}}
	}
	accessRouter(t, nil, map[string]string{"lab": auth.LevelEditor})
	edit := &helpers.EditLock{By: "ana", ID: "id-1"}
	for _, c := range []struct {
		who   *auth.Principal
		level string
		want  bool
	}{
		{user("ana"), auth.LevelEditor, true},
		{user("bob"), auth.LevelEditor, false},
		{user("own"), auth.LevelOwner, true},
		{&auth.Principal{Identity: "adm", Role: auth.RoleAdmin, Roles: []string{auth.RoleAdmin}}, "", true},
		{nil, "", false},
	} {
		levelFor = func(string, *auth.Principal) (string, error) { return c.level, nil }
		ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
		if c.who != nil {
			ctx.Set("principal", c.who)
		}
		if got, err := mayEndEdit(ctx, "lab", edit); err != nil || got != c.want {
			t.Errorf("%+v: %v %v, want %v", c.who, got, err, c.want)
		}
		withEdit(t, edit, nil)
		if shown := editShown(ctx, "lab"); shown["may_end"] != c.want || shown["by"] != "ana" || len(shown) != 3 {
			t.Errorf("%+v is shown %v", c.who, shown)
		}
	}
	t.Setenv("KUBENDT_AUTH_DISABLED", "true")
	_ = auth.Init()
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	if got, err := mayEndEdit(ctx, "lab", &helpers.EditLock{}); err != nil || !got {
		t.Errorf("with no accounts anyone may: %v %v", got, err)
	}
}
