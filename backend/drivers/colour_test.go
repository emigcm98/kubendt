package drivers_base

import (
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/drivers/drivers/frr"
	"kubendt/drivers/drivers/openwrt"
	"kubendt/drivers/drivers/vyos"
	"kubendt/drivers/drivers/xrd"
	"kubendt/types"
)

// A colour in an import policy is for the routers that have paths from a
// PCE to send routes into. The others keep their policies and refuse it.
func TestColourOnlyWhereThereArePaths(t *testing.T) {
	desc, ok := actions.Lookup("bgp_set_import_policy")
	if !ok {
		t.Fatal("bgp_set_import_policy is no action")
	}
	coloured := types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.4", Color: 10}
	plain := types.ActionEntry{Type: "bgp_set_import_policy", Neighbor: "10.0.0.4", LocalPreference: new(int)}
	for name, c := range map[string]struct {
		driver any
		takes  bool
	}{
		"FRR": {frr.NewFRRRouterDriver(), true}, "XRd": {xrd.NewXRDRouterDriver(), true},
		"VyOS": {vyos.NewVyOSRouterDriver(), false}, "OpenWrt": {openwrt.NewOpenWrtRouterDriver(), false},
	} {
		rows, err := desc.Run(c.driver, coloured)
		if c.takes && (err != nil || len(rows) == 0) {
			t.Errorf("%s takes a colour: %v %v", name, rows, err)
		}
		if !c.takes && (err == nil || !strings.Contains(err.Error(), "which this node has none of")) {
			t.Errorf("%s refuses a colour saying why: %v", name, err)
		}
		if rows, err := desc.Run(c.driver, plain); err != nil || len(rows) == 0 {
			t.Errorf("%s keeps its policies without one: %v %v", name, rows, err)
		}
	}
}
