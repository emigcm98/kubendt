package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
)

func TestVXLANTunnelChecks(t *testing.T) {
	ok := types.ActionEntry{Type: "vxlan_add_tunnel", Iface: "vxlan10", VNI: 10, Local: "10.255.0.1", Remote: "10.255.0.2"}
	with := func(change func(*types.ActionEntry)) types.ActionEntry {
		a := ok
		change(&a)
		return a
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string // substring of the error, empty when it is taken
	}{
		"both ends and a number": {ok, ""},
		"the highest number":     {with(func(a *types.ActionEntry) { a.VNI = 16777214 }), ""},
		"a name of a link end":   {with(func(a *types.ActionEntry) { a.Iface = "eth5" }), "named vxlan<N>"},
		"no number":              {with(func(a *types.ActionEntry) { a.VNI = 0 }), "between 1 and 16777214"},
		"a number too high":      {with(func(a *types.ActionEntry) { a.VNI = 16777216 }), "between 1 and 16777214"},
		"no remote":              {with(func(a *types.ActionEntry) { a.Remote = "" }), "remote is an IPv4 address"},
		"an IPv6 end":            {with(func(a *types.ActionEntry) { a.Local = "fd00::1" }), "local is an IPv4 address"},
		"one end twice":          {with(func(a *types.ActionEntry) { a.Remote = a.Local }), "the two ends"},
		"an MTU of 40":           {with(func(a *types.ActionEntry) { a.MTU = 40 }), "between 68 and 65535"},
	} {
		_, err := vxlanTunnel(c.a)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

// With none given the MTU is the links' own, not less: the tunnel's bridge
// has to carry what its other ports do.
func TestVXLANTunnelMTU(t *testing.T) {
	was := UnderlayMTU
	defer func() { UnderlayMTU = was }()
	UnderlayMTU = func() int { return 1400 }
	a := types.ActionEntry{Type: "vxlan_add_tunnel", Iface: "vxlan10", VNI: 10, Local: "10.0.0.1", Remote: "10.0.0.2"}
	if tun, err := vxlanTunnel(a); err != nil || tun.MTU != 1400 {
		t.Errorf("the default: %+v %v", tun, err)
	}
	a.MTU = 1350
	if tun, err := vxlanTunnel(a); err != nil || tun.MTU != 1350 {
		t.Errorf("a given one: %+v %v", tun, err)
	}
}

func TestVXLANBaseRows(t *testing.T) {
	got := VXLANBase{}.VXLANAddTunnel(VXLANTunnel{Iface: "vxlan10", VNI: 10, Local: "10.0.0.1", Remote: "10.0.0.2", MTU: 1450})
	spec := "vxlan10 type vxlan id 10 local 10.0.0.1 remote 10.0.0.2"
	want := [][]string{
		{"sh", "-c", "if ip link show vxlan10 >/dev/null 2>&1; then ip link set " + spec + "; else ip link add " + spec + " dstport 4789; fi"},
		{"ip", "link", "set", "vxlan10", "mtu", "1450", "up"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a tunnel:\n got  %v\n want %v", got, want)
	}
	if got := (VXLANBase{}).VXLANRemoveTunnel("vxlan10"); !reflect.DeepEqual(got, [][]string{{"ip", "link", "del", "vxlan10"}}) {
		t.Errorf("no tunnel: %v", got)
	}
}

// The tunnels of a router as `ip -d link show type vxlan` prints them: one
// in a bridge and up, one alone and down.
func TestVXLANRows(t *testing.T) {
	text := `8: vxlan10: <BROADCAST,MULTICAST,UP,LOWER_UP> mtu 1450 qdisc noqueue master br0 state UNKNOWN mode DEFAULT group default qlen 1000
    link/ether a2:03:c6:5b:e0:86 brd ff:ff:ff:ff:ff:ff promiscuity 1 allmulti 1 minmtu 68 maxmtu 65535 
    vxlan id 10 remote 10.255.0.2 local 10.255.0.1 srcport 0 0 dstport 4789 ttl auto ageing 300 
    bridge_slave state forwarding priority 32 cost 100 hairpin off guard off root_block off
9: vxlan7: <BROADCAST,MULTICAST> mtu 1400 qdisc noop state DOWN mode DEFAULT group default qlen 1000
    link/ether 82:11:ae:f3:86:14 brd ff:ff:ff:ff:ff:ff promiscuity 0 allmulti 0 minmtu 68 maxmtu 65535 
    vxlan id 4096 remote 10.80.1.1 local 10.80.3.1 srcport 0 0 dstport 4789 tos inherit ttl 64 ageing 300 reserved_bits 0xf7ffffff000000ff addrgenmode eui64
`
	want := Rows{
		{"interface": "vxlan10", "vni": "10", "local": "10.255.0.1", "remote": "10.255.0.2", "bridge": "br0", "mtu": "1450", "state": "UP"},
		{"interface": "vxlan7", "vni": "4096", "local": "10.80.3.1", "remote": "10.80.1.1", "bridge": "", "mtu": "1400", "state": "DOWN"},
	}
	if got := vxlanRows(text); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %v\nwant %v", got, want)
	}
	if got := vxlanRows(""); len(got) != 0 {
		t.Errorf("no tunnels: %v", got)
	}
}
