package drivers_base

import (
	"testing"

	"kubendt/drivers/drivers/frr"
	"kubendt/drivers/drivers/linuxhost"
	"kubendt/drivers/drivers/linuxrouter"
	"kubendt/drivers/drivers/linuxswitch"
	"kubendt/drivers/drivers/vyos"
	drivers_meta "kubendt/drivers/meta"
)

// A routing daemon or a guest's config holds a static route past its link;
// the kernel of a Linux node drops it with the interface.
func TestWhoKeepsStaticRoutes(t *testing.T) {
	for name, c := range map[string]struct {
		driver any
		keeps  bool
	}{
		"FRR": {frr.NewFRRRouterDriver(), true}, "VyOS": {vyos.NewVyOSRouterDriver(), true},
		"Linux router": {linuxrouter.NewLinuxRouterDriver(), false}, "host": {linuxhost.NewHostDriver(), false}, "Linux switch": {linuxswitch.NewLinuxSwitchDriver(), false},
	} {
		if got := drivers_meta.KeepsStaticRoutes(c.driver); got != c.keeps {
			t.Errorf("%s keeps its static routes: %v, want %v", name, got, c.keeps)
		}
	}
}
