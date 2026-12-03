package helpers

import (
	"os"
	"regexp"
	"strings"
	"testing"

	drivers_base "kubendt/drivers"
	"kubendt/types"
)

func TestFillNodeTypeFromTheDriver(t *testing.T) {
	registerShapingDrivers.Do(drivers_base.RegisterAllDrivers)
	cases := []struct {
		node     types.NodeSpec
		wantType string
		wantErr  string
	}{
		{types.NodeSpec{Name: "r", Driver: "FRRRouterDriver"}, "router", ""},
		{types.NodeSpec{Name: "s", Driver: "OpenVSwitchDriver"}, "switch", ""},
		{types.NodeSpec{Name: "c", Driver: "FaucetControllerDriver"}, "host", ""},
		// a deprecated alias names its driver's type too
		{types.NodeSpec{Name: "h", Driver: "BasicHostDriver"}, "host", ""},
		// a type alone, as every 1.x file
		{types.NodeSpec{Name: "h", Type: "host"}, "host", ""},
		// both, kept as written: the resolver checks they agree
		{types.NodeSpec{Name: "r", Type: "router", Driver: "FRRRouterDriver"}, "router", ""},
		{types.NodeSpec{Name: "x"}, "", "names neither a type nor a driver"},
		{types.NodeSpec{Name: "x", Driver: "NopeDriver"}, "", `driver "NopeDriver" is not registered`},
		{types.NodeSpec{Name: "x", Type: "firewall"}, "", "invalid type 'firewall'"},
	}
	for _, c := range cases {
		n := c.node
		err := FillNodeType(&n)
		if c.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), c.wantErr) {
				t.Errorf("%+v: error %v, want one saying %q", c.node, err, c.wantErr)
			}
			continue
		}
		if err != nil || n.Type != c.wantType {
			t.Errorf("%+v: type %q, error %v, want %q", c.node, n.Type, err, c.wantType)
		}
	}

	// The resolver takes a node without a type, and refuses a type its driver
	// is not for, as before.
	nodes := []types.NodeSpec{{Name: "r", Driver: "FRRRouterDriver", Image: "frr"}, {Name: "h", Type: "host", Image: "alpine"}}
	if _, err := ResolveDriversForNodes(nodes); err != nil || nodes[0].Type != "router" || nodes[1].Driver != "HostDriver" {
		t.Errorf("resolved %+v, %v", nodes, err)
	}
	if _, err := ResolveDriversForNodes([]types.NodeSpec{{Name: "r", Type: "switch", Driver: "FRRRouterDriver"}}); err == nil {
		t.Error("a router's driver on a switch is refused")
	}
}

func TestNodeIconsAreChecked(t *testing.T) {
	if err := validateNodeIcon(types.NodeSpec{Name: "pc", Icon: "desktop"}); err != nil {
		t.Errorf("desktop: %v", err)
	}
	if err := validateNodeIcon(types.NodeSpec{Name: "pc"}); err != nil {
		t.Errorf("no icon: %v", err)
	}
	err := validateNodeIcon(types.NodeSpec{Name: "pc", Icon: "toaster"})
	if err == nil || !strings.Contains(err.Error(), `icon "toaster" is not one of server, desktop`) {
		t.Errorf("an unknown icon: %v", err)
	}
	for typ, icon := range IconsOfTypes() {
		if !iconKnown(icon) {
			t.Errorf("type %s draws with %q, not in the catalogue", typ, icon)
		}
	}
}

// The frontend draws every icon the backend accepts. Its registry is read
// from the source, where the repository has it beside the backend.
func TestEveryNodeIconHasADrawing(t *testing.T) {
	src, err := os.ReadFile("../../frontend/src/components/nodeIcons.js")
	if err != nil {
		t.Skipf("the frontend is not here: %v", err)
	}
	drawn := map[string]bool{}
	for _, m := range regexp.MustCompile(`(?m)^\s*'?([a-z0-9-]+)'?: \{ src:`).FindAllStringSubmatch(string(src), -1) {
		drawn[m[1]] = true
	}
	for _, i := range NodeIcons() {
		if !drawn[i.Name] {
			t.Errorf("the frontend has no drawing for %q", i.Name)
		}
	}
	if len(drawn) == 0 {
		t.Error("no drawing found in the frontend's registry")
	}
}
