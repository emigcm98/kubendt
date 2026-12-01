package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"kubendt/helpers"
	"kubendt/types"

	"github.com/gin-gonic/gin"
)

func TestLinkKindsRefused(t *testing.T) {
	gin.SetMode(gin.TestMode)
	link := func(peer, kind string) types.LinkSpec {
		return types.LinkSpec{Node: "a-0", LocalIntf: "eth1", PeerNode: peer, PeerIntf: "eth1", Kind: kind}
	}
	cases := []struct {
		name      string
		links     []types.LinkSpec
		supported bool
		refused   bool
		reason    string
	}{
		{"no kind asked, any cluster", []types.LinkSpec{link("b-0", "")}, false, false, ""},
		{"an unknown kind is said first, as a bad request", []types.LinkSpec{link("b-0", "coax")}, false, true, ""},
		{"an unknown kind, also where kinds are taken", []types.LinkSpec{link("b-0", "coax")}, true, true, ""},
		{"a kind on an uplink", []types.LinkSpec{link("external", "ethernet")}, true, true, ""},
		{"a known kind where the cluster takes none", []types.LinkSpec{link("b-0", "serial")}, false, true, helpers.LinkKindsUnsupported},
		{"a known kind where it is taken", []types.LinkSpec{link("b-0", "serial")}, true, false, ""},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		got := linkKindsRefused(c, MeshnetStatus{LinkKinds: tc.supported}, tc.links)
		if got != tc.refused {
			t.Errorf("%s: refused %v, want %v", tc.name, got, tc.refused)
			continue
		}
		if !got {
			continue
		}
		var body map[string]interface{}
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		reason, _ := body["reason"].(string)
		if w.Code != http.StatusBadRequest || reason != tc.reason {
			t.Errorf("%s: %d with reason %q, want 400 with %q: %s", tc.name, w.Code, reason, tc.reason, w.Body.String())
		}
	}
}
