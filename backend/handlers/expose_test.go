package handlers

import (
	"errors"
	"net/http/httptest"
	"testing"

	"kubendt/auth"
	"kubendt/helpers"

	"github.com/gin-gonic/gin"
)

// Who may open a port is the setting's word once the route let the account
// in: admins alone by default, whoever edits the namespace when set so.
func TestMayExposeByRole(t *testing.T) {
	t.Setenv("KUBENDT_AUTH_DISABLED", "")
	if !auth.Enabled() {
		t.Setenv("KUBENDT_ADMIN_PASSWORD", "pw")
		_ = auth.Init()
	}
	as := func(p *auth.Principal) *gin.Context {
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Set("principal", p)
		return c
	}
	user := &auth.Principal{Identity: "ed", Role: auth.RoleUser, Roles: []string{auth.RoleUser}}
	admin := &auth.Principal{Identity: "adm", Role: auth.RoleAdmin, Roles: []string{auth.RoleAdmin}}
	for _, c := range []struct {
		mode    string
		who     *auth.Principal
		refused bool
	}{
		{"", admin, false}, {"", user, true},
		{helpers.ExposeModeEditor, user, false},
		{helpers.ExposeModeOff, admin, true},
	} {
		t.Setenv(helpers.ExposeEnv, c.mode)
		err := mayExpose(as(c.who))
		if (err != nil) != c.refused || (err != nil && !errors.Is(err, helpers.ErrExposeRefused)) {
			t.Errorf("mode %q, %s: %v", c.mode, c.who.Identity, err)
		}
	}
}
