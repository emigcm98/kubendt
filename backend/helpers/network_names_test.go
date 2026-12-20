package helpers

import (
	"strings"
	"testing"

	"kubendt/types"
)

// eth0 and lo stay a pod's own, on either end of a link, and dum<N> is a
// loopback's; on the external end the name is a worker's NIC, where only lo
// is refused.
func TestLinkInterfaceNamesByEndpoint(t *testing.T) {
	nodes := []types.NodeSpec{{Name: "r1", Driver: ""}, {Name: "sw", Driver: ""}}
	cases := []struct {
		link    types.LinkSpec
		refused string
	}{
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth4", PeerNode: "external", PeerIntf: "eth0"}, ""},
		{types.LinkSpec{Node: "external", LocalIntf: "eth0", PeerNode: "r1-0", PeerIntf: "eth4"}, ""},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth4", PeerNode: "external", PeerIntf: "ens18"}, ""},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth4", PeerNode: "external", PeerIntf: "lo"}, "loopback"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth0", PeerNode: "external", PeerIntf: "ens18"}, "reserved"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth1", PeerNode: "sw-0", PeerIntf: "eth0"}, "reserved"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth1", PeerNode: "external", PeerIntf: "a/b"}, "invalid"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "dum0", PeerNode: "sw-0", PeerIntf: "eth1"}, "loopbacks"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "tun0", PeerNode: "sw-0", PeerIntf: "eth1"}, "GRE tunnels"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "vxlan10", PeerNode: "sw-0", PeerIntf: "eth1"}, "VXLAN tunnels"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth1", PeerNode: "sw-0", PeerIntf: "gre0"}, "the kernel gives its own devices"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth1", PeerNode: "sw-0", PeerIntf: "dum12"}, "loopbacks"},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "dummy0", PeerNode: "sw-0", PeerIntf: "eth1"}, ""},
		{types.LinkSpec{Node: "r1-0", LocalIntf: "eth4", PeerNode: "external", PeerIntf: "dum0"}, ""},
	}
	for _, c := range cases {
		err := ValidateLinkInterfaceNamesForDrivers([]types.LinkSpec{c.link}, nodes)
		switch {
		case c.refused == "" && err != nil:
			t.Errorf("%+v refused: %v", c.link, err)
		case c.refused != "" && (err == nil || !strings.Contains(err.Error(), c.refused)):
			t.Errorf("%+v: want an error with %q, got %v", c.link, c.refused, err)
		}
	}
}
