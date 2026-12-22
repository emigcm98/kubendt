package drivers_base

import (
	"strings"
	"testing"

	"kubendt/actions"
	_ "kubendt/capabilities"
	"kubendt/drivers/drivers/freertr"
	"kubendt/drivers/drivers/frr"
	"kubendt/drivers/drivers/linuxrouter"
	"kubendt/drivers/drivers/openwrt"
	"kubendt/drivers/drivers/vyos"
	"kubendt/types"
)

// A static route takes a label on the routers whose labels are written by
// hand, and names the capability on the ones that have none. OpenWrt carries
// FRR's methods and declines them.
func TestLabelOnAStaticRouteByDriver(t *testing.T) {
	desc, ok := actions.Lookup("add_static_route")
	if !ok {
		t.Fatal("add_static_route is not registered")
	}
	a := types.ActionEntry{Type: "add_static_route", DstCIDR: "10.0.0.4/32", Gateway: "10.0.0.2", Label: 2003}
	text := func(rows [][]string) string {
		var out []string
		for _, r := range rows {
			out = append(out, strings.Join(r, " "))
		}
		return strings.Join(out, " ; ")
	}
	for name, c := range map[string]struct {
		driver any
		want   string // in the commands, or in the error when refused
		taken  bool
	}{
		"FRR":     {frr.NewFRRRouterDriver(), "ip route 10.0.0.4/32 10.0.0.2 label 2003", true},
		"freeRtr": {freertr.NewFreeRtrRouterDriver(), "10.0.0.2 id ", true},
		"VyOS":    {vyos.NewVyOSRouterDriver(), "label needs a router whose labels are written by hand", false},
		"Linux":   {linuxrouter.NewLinuxRouterDriver(), "label needs a router whose labels are written by hand", false},
		"OpenWrt": {openwrt.NewOpenWrtRouterDriver(), "label needs a router whose labels are written by hand", false},
	} {
		rows, err := desc.Run(c.driver, a)
		switch {
		case c.taken && (err != nil || !strings.Contains(text(rows), c.want)):
			t.Errorf("%s: %v %q", name, err, text(rows))
		case !c.taken && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s takes a label it has no way to write: %v %q", name, err, text(rows))
		}
	}
	// Without a label the route is the one it always was, everywhere.
	a.Label = 0
	for name, driver := range map[string]any{"VyOS": vyos.NewVyOSRouterDriver(), "OpenWrt": openwrt.NewOpenWrtRouterDriver()} {
		if rows, err := desc.Run(driver, a); err != nil || len(rows) == 0 {
			t.Errorf("%s, a plain route: %v %v", name, err, rows)
		}
	}
	swap, _ := actions.Lookup("mpls_add_label_swap")
	for name, c := range map[string]struct {
		driver any
		offers bool
	}{"FRR": {frr.NewFRRRouterDriver(), true}, "freeRtr": {freertr.NewFreeRtrRouterDriver(), true}, "VyOS": {vyos.NewVyOSRouterDriver(), false},
		"Linux": {linuxrouter.NewLinuxRouterDriver(), false}, "OpenWrt": {openwrt.NewOpenWrtRouterDriver(), false}} {
		if got := swap.Supports(c.driver); got != c.offers {
			t.Errorf("%s offers label entries: %v, want %v", name, got, c.offers)
		}
	}
}
