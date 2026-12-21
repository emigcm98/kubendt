package capabilities

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
)

func TestGRETunnelChecks(t *testing.T) {
	ok := types.ActionEntry{Type: "gre_add_tunnel", Iface: "tun0", Local: "172.16.0.1", Remote: "172.18.0.1"}
	with := func(change func(*types.ActionEntry)) types.ActionEntry {
		a := ok
		change(&a)
		return a
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string // substring of the error, empty when it is taken
	}{
		"both ends":            {ok, ""},
		"an address on it":     {with(func(a *types.ActionEntry) { a.CIDR = "10.255.13.1/30" }), ""},
		"an IPv6 one inside":   {with(func(a *types.ActionEntry) { a.CIDR = "fd00:13::1/64" }), ""},
		"a name of a link end": {with(func(a *types.ActionEntry) { a.Iface = "eth5" }), "named tun<N>"},
		"no remote":            {with(func(a *types.ActionEntry) { a.Remote = "" }), "remote is an IPv4 address"},
		"an IPv6 end":          {with(func(a *types.ActionEntry) { a.Local = "fd00::1" }), "local is an IPv4 address"},
		"one end twice":        {with(func(a *types.ActionEntry) { a.Remote = a.Local }), "the two ends"},
		"an address, no mask":  {with(func(a *types.ActionEntry) { a.CIDR = "10.255.13.1" }), "prefix length"},
		"an MTU of 40":         {with(func(a *types.ActionEntry) { a.MTU = 40 }), "between 68 and 65535"},
	} {
		_, err := greTunnel(c.a)
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%s: got %v, want %q", name, err, c.want)
		}
	}
}

// With none given the MTU is the links' less GRE's 24 bytes, so that two
// routers that work it out differently end up with the same.
func TestGRETunnelMTU(t *testing.T) {
	was := UnderlayMTU
	defer func() { UnderlayMTU = was }()
	UnderlayMTU = func() int { return 1400 }
	a := types.ActionEntry{Type: "gre_add_tunnel", Iface: "tun0", Local: "10.0.0.1", Remote: "10.0.0.2"}
	if tun, err := greTunnel(a); err != nil || tun.MTU != 1376 {
		t.Errorf("the default: %+v %v", tun, err)
	}
	a.MTU = 1300
	if tun, err := greTunnel(a); err != nil || tun.MTU != 1300 {
		t.Errorf("a given one: %+v %v", tun, err)
	}
}

func TestGREBaseRows(t *testing.T) {
	got := GREBase{}.GREAddTunnel(GRETunnel{Iface: "tun1", Local: "10.0.0.1", Remote: "10.0.0.2", MTU: 1426})
	spec := "tun1 type gre local 10.0.0.1 remote 10.0.0.2 ttl 64"
	want := [][]string{
		{"sh", "-c", "if ip link show tun1 >/dev/null 2>&1; then ip link set " + spec + "; else ip link add " + spec + "; fi"},
		{"ip", "link", "set", "tun1", "mtu", "1426", "up"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a tunnel with no address:\n got  %v\n want %v", got, want)
	}
	if got := (GREBase{}).GRERemoveTunnel("tun1"); !reflect.DeepEqual(got, [][]string{{"ip", "link", "del", "tun1"}}) {
		t.Errorf("no tunnel: %v", got)
	}
	// Nothing of it goes through the kernel's own gre0, which a pod may not have.
	for _, row := range append(got, GREBase{}.GRERemoveTunnel("tun1")...) {
		if strings.Contains(strings.Join(row, " "), "ip tunnel") {
			t.Errorf("a row through the ioctl interface: %v", row)
		}
	}
}

// The tunnels of a router as `ip -d link show type gre` prints them, with
// the kernel's own gre0 among them where a worker's module left it, and
// their addresses from `ip addr`.
func TestGRERows(t *testing.T) {
	links := `5: gre0@NONE: <NOARP> mtu 1476 qdisc noop state DOWN mode DEFAULT group default qlen 1000
    link/gre 0.0.0.0 brd 0.0.0.0 promiscuity 0 allmulti 0 minmtu 0 maxmtu 0 
    gre remote any local any ttl inherit nopmtudisc addrgenmode eui64 numtxqueues 1 numrxqueues 1
8: tun0@NONE: <POINTOPOINT,NOARP> mtu 1400 qdisc noop state DOWN mode DEFAULT group default qlen 1000
    link/gre 10.0.0.1 peer 10.0.0.2 promiscuity 0 allmulti 0 minmtu 0 maxmtu 0 
    gre remote 10.0.0.2 local 10.0.0.1 ttl 64 addrgenmode eui64 numtxqueues 1 numrxqueues 1
9: tun1@NONE: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1426 qdisc noqueue state UNKNOWN mode DEFAULT group default qlen 1000
    link/gre 172.16.0.1 peer 172.18.0.1 promiscuity 0 allmulti 0 minmtu 0 maxmtu 0 
    gre remote 172.18.0.1 local 172.16.0.1 ttl 64 addrgenmode eui64 numtxqueues 1 numrxqueues 1
`
	addrs := `1: lo: <LOOPBACK,UP,LOWER_UP> mtu 65536 qdisc noqueue state UNKNOWN group default qlen 1000
    inet 127.0.0.1/8 scope host lo
5: gre0@NONE: <NOARP> mtu 1476 qdisc noop state DOWN group default qlen 1000
    link/gre 0.0.0.0 brd 0.0.0.0
6: gretap0@NONE: <BROADCAST,MULTICAST> mtu 1462 qdisc noop state DOWN group default qlen 1000
    link/ether 00:00:00:00:00:00 brd ff:ff:ff:ff:ff:ff
8: tun0@NONE: <POINTOPOINT,NOARP> mtu 1400 qdisc noop state DOWN group default qlen 1000
    link/gre 10.0.0.1 peer 10.0.0.2
9: tun1@NONE: <POINTOPOINT,NOARP,UP,LOWER_UP> mtu 1426 qdisc noqueue state UNKNOWN group default qlen 1000
    link/gre 172.16.0.1 peer 172.18.0.1
    inet 10.255.13.1/30 scope global tun1
    inet6 fe80::ac10:1/64 scope link 
`
	interfaces := parseIPAddr(addrs)
	names := []string{}
	for _, row := range interfaces {
		names = append(names, row["interface"]+"/"+row["parent"])
	}
	if !reflect.DeepEqual(names, []string{"lo/", "tun0/", "tun1/"}) {
		t.Errorf("the interfaces, the kernel's own left out and no parent for a tunnel: %v", names)
	}
	want := Rows{
		{"interface": "tun0", "local": "10.0.0.1", "remote": "10.0.0.2", "addresses": "", "mtu": "1400", "state": "DOWN"},
		{"interface": "tun1", "local": "172.16.0.1", "remote": "172.18.0.1", "addresses": "10.255.13.1/30", "mtu": "1426", "state": "UP"},
	}
	if got := greRows(links, interfaces); !reflect.DeepEqual(got, want) {
		t.Errorf("the tunnels:\n got  %v\n want %v", got, want)
	}
	if got := greRows("", interfaces); len(got) != 0 {
		t.Errorf("no tunnels: %v", got)
	}
}
