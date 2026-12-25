package helpers_test

import (
	"strings"
	"testing"

	drivers_base "kubendt/drivers"
	"kubendt/helpers"
	"kubendt/types"
)

// A driver that names its interfaces its own way has its link ends checked
// against those names, gives them to whoever proposes one, and sees the
// action samples written with them.
func TestDriverNamesItsLinkEnds(t *testing.T) {
	registerDrivers.Do(drivers_base.RegisterAllDrivers)

	naming := helpers.DriverInterfaceNaming("XRDRouterDriver")
	if naming == nil || naming.Template != "Gi0-0-0-%d" || naming.First != 0 {
		t.Fatalf("XRd's naming: %+v", naming)
	}
	if got := helpers.DriverInterfaceNaming("HostDriver"); got != nil {
		t.Errorf("a host takes any name, got %+v", got)
	}

	nodes := []types.NodeSpec{{Name: "x1", Driver: "XRDRouterDriver"}, {Name: "h1", Driver: "HostDriver"}}
	fine := types.LinkSpec{Node: "x1-0", LocalIntf: "Gi0-0-0-3", PeerNode: "h1-0", PeerIntf: "eth1"}
	if err := helpers.ValidateLinkInterfaceNamesForDrivers([]types.LinkSpec{fine}, nodes); err != nil {
		t.Errorf("%+v refused: %v", fine, err)
	}
	for _, wrong := range []types.LinkSpec{
		{Node: "x1-0", LocalIntf: "eth1", PeerNode: "h1-0", PeerIntf: "eth1"},
		{Node: "h1-0", LocalIntf: "eth1", PeerNode: "x1-0", PeerIntf: "Te0-0-0-1"},
	} {
		err := helpers.ValidateLinkInterfaceNamesForDrivers([]types.LinkSpec{wrong}, nodes)
		if err == nil || !strings.Contains(err.Error(), "Gi0-0-0-N") {
			t.Errorf("%+v: want a refusal naming Gi0-0-0-N, got %v", wrong, err)
		}
	}

	xrd, host := helpers.SamplesFor(loadDriver(t, "XRDRouterDriver")), helpers.SamplesFor(loadDriver(t, "HostDriver"))
	if xrd["set_ip"].Iface != "Gi0-0-0-0" || host["set_ip"].Iface != "eth1" {
		t.Errorf("set_ip's sample: %q on XRd, %q on a host", xrd["set_ip"].Iface, host["set_ip"].Iface)
	}
	if len(xrd) != len(host) {
		t.Errorf("XRd has %d samples, a host %d", len(xrd), len(host))
	}
}
