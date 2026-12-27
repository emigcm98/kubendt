package freertr

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"kubendt/actions"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/types"
)

// A router's config as its API prints it, with what the tests below look
// for: an interface with three addresses, one with none, and routes.
const freertrSample = "hostname r1\r\nbuggy\r\n!\r\nvrf definition v1\r\n rd 1:1\r\n exit\r\n!\r\n" +
	"interface loopback0\r\n vrf forwarding v1\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface loopback1\r\n vrf forwarding v1\r\n ipv4 address 3.3.3.3 255.255.255.255\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet0\r\n mtu 1450\r\n macaddr 3ef0.864a.9c32\r\n vrf forwarding v1\r\n ipv4 address 10.244.1.7 255.255.255.0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet1\r\n mtu 1400\r\n macaddr 0200.0000.0102\r\n vrf forwarding v1\r\n" +
	" ipv4 address 10.0.1.1 255.255.255.0\r\n ipv4 secondary-network 10.0.7.1 255.255.255.0\r\n ipv4 secondary-network 10.0.8.1 255.255.255.0\r\n" +
	" ipv4 host-static 10.0.1.9 0200.0000.0109\r\n ipv6 address 2001:db8::1:1:1:1:1 ffff:ffff:ffff:ffff::\r\n router isis4 1 enable\r\n no shutdown\r\n no log-link-change\r\n exit\r\n!\r\n" +
	"interface ethernet2\r\n mtu 1400\r\n macaddr 0200.0000.0202\r\n vrf forwarding v1\r\n shutdown\r\n exit\r\n!\r\n" +
	"interface ethernet2.10\r\n vrf forwarding v1\r\n ipv4 address 10.0.10.1 255.255.255.0\r\n no shutdown\r\n exit\r\n!\r\n" +
	"ipv4 route v1 0.0.0.0 0.0.0.0 10.244.1.1 interface ethernet0\r\n" +
	"ipv4 route v1 10.9.0.0 255.255.0.0 10.0.1.2 id 807089473 distance 7\r\n" +
	"ipv4 route v1 10.8.0.0 255.255.0.0 10.0.1.2 id 5 interface ethernet1\r\n" +
	"ipv4 route mgmt 10.9.0.0 255.255.0.0 10.0.1.2\r\n" +
	"ipv6 route v1 2001:db8:50:: ffff:ffff:ffff:: 2001:db8::2\r\n!\r\n" +
	"client domain-name lab.example\r\nclient name-server 10.0.0.53 2001:db8::53\r\n!\r\nend\r\n"

func freertrRows(t *testing.T, a types.ActionEntry) string {
	t.Helper()
	rows, err := freertrFromConfig(parseFreertrConfig(freertrSample), a)
	if err != nil {
		t.Fatalf("%s: %v", a.Type, err)
	}
	var out []string
	for _, r := range rows {
		out = append(out, strings.Join(r, " "))
	}
	return strings.Join(out, " ; ")
}

func TestFreeRtrIsAContainerWithItsOwnDataplane(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	if d.Name() != "FreeRtrRouterDriver" || d.Type() != "router" || d.ExecutorName() != "freertr_config" {
		t.Errorf("it is %s, a %s, through %s", d.Name(), d.Type(), d.ExecutorName())
	}
	if !drivers_meta.IsGuest(d) || drivers_meta.IsGuestVM(d) || drivers_meta.TakesLinksLive(d) || drivers_meta.KeepsStateOnRestart(d) || !drivers_meta.KeepsStaticRoutes(d) {
		t.Errorf("guest %v, VM %v, links live %v", drivers_meta.IsGuest(d), drivers_meta.IsGuestVM(d), drivers_meta.TakesLinksLive(d))
	}
	c := d.InterfaceNameConstraints()
	if !c.Pattern.MatchString("ethernet12") || c.Pattern.MatchString("eth1") || c.Pattern.MatchString("ethernet0") || c.Template != "ethernet%d" || c.First != 1 {
		t.Errorf("interface names: %v, template %s from %d", c.Pattern, c.Template, c.First)
	}
}

// An action names a link as the topology does, and the old spelling is told
// the new one instead of reaching the router.
func TestFreeRtrActionsTakeOneSpelling(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for _, name := range []string{"ethernet1", "ethernet2.10", "eth0", "lo", "dum0"} {
		if got, err := d.GuestInterface("ns", "r1", name); err != nil || got != name {
			t.Errorf("%s: %q, %v", name, got, err)
		}
	}
	for name, told := range map[string]string{"eth1": "ethernet1 on a freeRtr node", "eth2.10": "ethernet2.10 on a freeRtr node", "ethernet0": "the pod's own", "ethernet0.5": "the pod's own"} {
		if _, err := d.GuestInterface("ns", "r1", name); err == nil || !strings.Contains(err.Error(), told) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The freeRtr version the driver knows is the one the image's Dockerfile pins.
func TestFreeRtrImageFollowsTheDriver(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/custom_images/freertr/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	versions := regexp.MustCompile(`(?m)^ARG FREERTR_VERSION=(\S+)$`).FindAllStringSubmatch(string(raw), -1)
	revisions := regexp.MustCompile(`(?m)^LABEL org\.kubendt\.revision="(\d+)"$`).FindAllStringSubmatch(string(raw), -1)
	if len(versions) != 1 || len(revisions) != 1 {
		t.Fatalf("the Dockerfile pins %v at revision %v, the image's workflow reads one of each", versions, revisions)
	}
	if want := "ghcr.io/emigcm98/kubendt-freertr:" + versions[0][1] + "-" + revisions[0][1]; NewFreeRtrRouterDriver().KnownImages()[0] != want {
		t.Errorf("the driver knows %s, the Dockerfile builds %s", NewFreeRtrRouterDriver().KnownImages()[0], want)
	}
}

func TestFreeRtrInterfaceNames(t *testing.T) {
	for pod, router := range map[string]string{"ethernet1": "ethernet1", "ethernet2.10": "ethernet2.10", "eth0": "ethernet0", "lo": "loopback0", "dum0": "loopback1", "dum7": "loopback8"} {
		if got := freertrIface(pod); got != router {
			t.Errorf("%s is %s on the router, want %s", pod, got, router)
		}
		if got := freertrPodIface(router); got != pod {
			t.Errorf("%s is %s to the platform, want %s", router, got, pod)
		}
	}
}

// What an action sends to a router that holds nothing of the kind: a row is
// a line, or the line that enters a mode and the ones inside it.
func TestFreeRtrPlannedRows(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"link down":      {d.LinkDown("ethernet1"), "interface ethernet1 / shutdown"},
		"mac":            {d.SetMAC("ethernet1", "02:00:00:00:01:02"), "interface ethernet1 / macaddr 02:00:00:00:01:02"},
		"mtu":            {d.GuestMTUCommands("ethernet1", 1400), "interface ethernet1 / mtu 1400"},
		"address":        {d.SetIP("ethernet1", "10.0.1.1/24"), "interface ethernet1 / ipv4 address 10.0.1.1 255.255.255.0"},
		"v6 address":     {d.SetIP("lo", "2001:db8::1/128"), "interface loopback0 / ipv6 address 2001:db8::1 ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"},
		"bare address":   {d.SetIP("ethernet1", "10.0.1.1"), "interface ethernet1 / ipv4 address 10.0.1.1 255.255.255.255"},
		"default route":  {d.SetDefaultRoute("10.0.1.2"), "ipv4 route v1 0.0.0.0 0.0.0.0 10.0.1.2"},
		"v6 default":     {d.SetDefaultRoute("2001:db8::2"), "ipv6 route v1 :: :: 2001:db8::2"},
		"no default":     {d.RemoveDefaultRoute(), "no ipv4 route v1 0.0.0.0 0.0.0.0 0.0.0.0"},
		"no v6 default":  {d.RemoveDefaultRoute6(), "no ipv6 route v1 :: :: ::"},
		"route":          {d.AddStaticRoute("10.9.1.0/16", "10.0.1.2", "", 7), "ipv4 route v1 10.9.0.0 255.255.0.0 10.0.1.2 id 807089473 distance 7"},
		"route by iface": {d.AddStaticRoute("2001:db8:9::/48", "2001:db8::2", "ethernet1.10", 0), "ipv6 route v1 2001:db8:9:: ffff:ffff:ffff:: 2001:db8::2 id 286988875 interface ethernet1.10"},
		"neighbour":      {d.AddStaticNeighbor("ethernet1", "10.0.1.9", "02:00:00:00:01:09"), "interface ethernet1 / ipv4 host-static 10.0.1.9 02:00:00:00:01:09"},
		"no neighbour":   {d.RemoveStaticNeighbor("ethernet1", "2001:db8::9"), "interface ethernet1 / no ipv6 host-static 2001:db8::9 0000.0000.0000"},
		"resolver":       {d.SetDNS([]string{"10.0.0.53", "10.0.0.54"}, []string{"lab.example"}), "client name-server 10.0.0.53 10.0.0.54 ; client domain-name lab.example"},
		"no resolver":    {d.SetDNS(nil, nil), "no client name-server ; no client domain-name"},
		"loopback":       {d.AddLoopback("dum0", ""), "interface loopback1 / vrf forwarding v1"},
		"no loopback":    {d.RemoveLoopback("dum0"), "no interface loopback1"},
		"subinterface":   {d.AddVLANSubinterface("ethernet2", 10, "10.0.10.1/24"), "interface ethernet2.10 / vrf forwarding v1 / ipv4 address 10.0.10.1 255.255.255.0"},
		"no subiface":    {d.RemoveVLANSubinterface("ethernet2", 10), "no interface ethernet2.10"},
	} {
		var rows []string
		for _, r := range c.got {
			rows = append(rows, strings.Join(r, " "))
		}
		if got := strings.Join(rows, " ; "); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
	if d.SetIP("ethernet1", "not an address") != nil || d.AddStaticRoute("10.9.0.0/16", "nowhere", "", 0) != nil {
		t.Error("an address that does not parse yields a row")
	}
}

// An interface has one address of its own per family and the rest hang from
// it, so what an address action sends depends on what the interface holds.
func TestFreeRtrAddressesAgainstTheNode(t *testing.T) {
	ip := func(kind, iface, cidr string) types.ActionEntry {
		return types.ActionEntry{Type: kind, Iface: iface, CIDR: cidr}
	}
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"the first of an interface":     {ip("set_ip", "ethernet2", "10.0.2.1/24"), "interface ethernet2 / ipv4 address 10.0.2.1 255.255.255.0"},
		"one more":                      {ip("set_ip", "ethernet1", "10.0.9.1/24"), "interface ethernet1 / ipv4 secondary-network 10.0.9.1 255.255.255.0"},
		"its own again":                 {ip("set_ip", "ethernet1", "10.0.1.1/24"), ""},
		"one it has again":              {ip("set_ip", "ethernet1", "10.0.8.1/24"), ""},
		"the router's own v6 spelling":  {ip("set_ip", "ethernet1", "2001:db8:0:1:1:1:1:1/64"), ""},
		"its own with another mask":     {ip("set_ip", "ethernet1", "10.0.1.1/16"), "interface ethernet1 / ipv4 address 10.0.1.1 255.255.0.0 / ipv4 secondary-network 10.0.7.1 255.255.255.0 / ipv4 secondary-network 10.0.8.1 255.255.255.0 / ipv4 host-static 10.0.1.9 0200.0000.0109 / router isis4 1 enable"},
		"one it has with another mask":  {ip("set_ip", "ethernet1", "10.0.8.1/16"), "interface ethernet1 / no ipv4 secondary-network 10.0.8.1 255.255.255.0 / ipv4 secondary-network 10.0.8.1 255.255.0.0"},
		"the first of the other family": {ip("set_ip", "ethernet2.10", "2001:db8:10::1/64"), "interface ethernet2.10 / ipv6 address 2001:db8:10::1 ffff:ffff:ffff:ffff::"},
		"on lo":                         {ip("set_ip", "lo", "1.1.1.1/32"), "interface loopback0 / ipv4 address 1.1.1.1 255.255.255.255"},
		"remove one that hangs":         {ip("remove_ip", "ethernet1", "10.0.7.1/24"), "interface ethernet1 / no ipv4 secondary-network 10.0.7.1 255.255.255.0"},
		"remove its own, others stay":   {ip("remove_ip", "ethernet1", "10.0.1.1/24"), "interface ethernet1 / ipv4 address 10.0.7.1 255.255.255.0 / ipv4 secondary-network 10.0.8.1 255.255.255.0 / ipv4 host-static 10.0.1.9 0200.0000.0109 / router isis4 1 enable"},
		"remove its only one":           {ip("remove_ip", "ethernet1", "2001:db8:0:1:1:1:1:1/64"), "interface ethernet1 / no ipv6 address 2001:db8::1:1:1:1:1 ffff:ffff:ffff:ffff:: / router isis4 1 enable"},
		"remove one it has not":         {ip("remove_ip", "ethernet1", "10.0.5.1/24"), ""},
		"remove on no interface":        {ip("remove_ip", "ethernet9", "10.0.5.1/24"), ""},
		"replace all of them":           {ip("replace_ip", "ethernet1", "10.0.8.1/24"), "interface ethernet1 / ipv4 address 10.0.8.1 255.255.255.0 / ipv4 host-static 10.0.1.9 0200.0000.0109 / no ipv6 address 2001:db8::1:1:1:1:1 ffff:ffff:ffff:ffff:: / router isis4 1 enable"},
		"replace by what it has alone":  {ip("replace_ip", "ethernet2.10", "10.0.10.1/24"), ""},
		"a loopback with one more":      {ip("add_loopback", "dum0", "3.3.3.4/32"), "interface loopback1 / vrf forwarding v1 / ipv4 secondary-network 3.3.3.4 255.255.255.255"},
		"a new loopback":                {ip("add_loopback", "dum1", "4.4.4.4/32"), "interface loopback2 / vrf forwarding v1 / ipv4 address 4.4.4.4 255.255.255.255"},
		"a new subinterface":            {types.ActionEntry{Type: "add_vlan_subinterface", Iface: "ethernet1", VLAN: 20, CIDR: "10.0.20.1/24"}, "interface ethernet1.20 / vrf forwarding v1 / ipv4 address 10.0.20.1 255.255.255.0"},
		// A new MAC is taken by what is made after it: each family is made again, with what it had,
		// and IS-IS, which holds both, after them.
		"a MAC on a busy interface": {types.ActionEntry{Type: "set_mac", Iface: "ethernet1", MAC: "02:00:00:00:01:11"}, "interface ethernet1 / macaddr 02:00:00:00:01:11 / ipv4 address 10.0.1.1 255.255.255.0 / ipv4 secondary-network 10.0.7.1 255.255.255.0 / ipv4 secondary-network 10.0.8.1 255.255.255.0 / ipv4 host-static 10.0.1.9 0200.0000.0109 / ipv6 address 2001:db8::1:1:1:1:1 ffff:ffff:ffff:ffff:: / router isis4 1 enable / router isis4 1 other-enable"},
		"a MAC on an empty one":     {types.ActionEntry{Type: "set_mac", Iface: "ethernet2", MAC: "02:00:00:00:02:22"}, "interface ethernet2 / macaddr 02:00:00:00:02:22"},
	} {
		if got := freertrRows(t, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
	if _, err := freertrFromConfig(parseFreertrConfig(freertrSample), ip("set_ip", "ethernet9", "10.0.9.1/24")); err == nil || !strings.Contains(err.Error(), "no interface ethernet9") {
		t.Errorf("an address on an interface the router has not: %v", err)
	}
}

// The router keeps a route by prefix, id and distance: one sent again at
// another distance would stand next to the first, and a removal has to name
// the distance the route has.
func TestFreeRtrRoutesAgainstTheNode(t *testing.T) {
	route := func(kind, dst, gw, dev string, distance int) types.ActionEntry {
		return types.ActionEntry{Type: kind, DstCIDR: dst, Gateway: gw, Device: dev, Distance: distance}
	}
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"a new route":               {route("add_static_route", "10.7.0.0/16", "10.0.1.2", "", 0), "ipv4 route v1 10.7.0.0 255.255.0.0 10.0.1.2 id 807089473"},
		"the one it has":            {route("add_static_route", "10.9.0.0/16", "10.0.1.2", "", 7), ""},
		"at another distance":       {route("add_static_route", "10.9.0.0/16", "10.0.1.2", "", 9), "no ipv4 route v1 10.9.0.0 255.255.0.0 10.0.1.2 id 807089473 distance 7 ; ipv4 route v1 10.9.0.0 255.255.0.0 10.0.1.2 id 807089473 distance 9"},
		"another gateway stands":    {route("add_static_route", "10.9.0.0/16", "10.0.1.3", "", 0), "ipv4 route v1 10.9.0.0 255.255.0.0 10.0.1.3 id 169392856"},
		"remove at its distance":    {route("remove_static_route", "10.9.0.0/16", "10.0.1.2", "", 0), "no ipv4 route v1 10.9.0.0 255.255.0.0 10.0.1.2 id 807089473 distance 7"},
		"remove one made by hand":   {route("remove_static_route", "10.8.0.0/16", "10.0.1.2", "ethernet1", 0), "no ipv4 route v1 10.8.0.0 255.255.0.0 10.0.1.2 id 5 interface ethernet1"},
		"remove one it has not":     {route("remove_static_route", "10.8.0.0/16", "10.0.1.2", "", 0), ""},
		"remove a v6 one":           {route("remove_static_route", "2001:db8:50::/48", "2001:db8::2", "", 0), "no ipv6 route v1 2001:db8:50:: ffff:ffff:ffff:: 2001:db8::2"},
		"the undo of a default set": {route("remove_static_route", "0.0.0.0/0", "10.244.1.1", "eth0", 0), "no ipv4 route v1 0.0.0.0 0.0.0.0 10.244.1.1 interface ethernet0"},
	} {
		if got := freertrRows(t, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
}

// The name servers are one list written whole, and the search domain one value.
func TestFreeRtrResolverAgainstTheNode(t *testing.T) {
	for name, c := range map[string]struct {
		action types.ActionEntry
		want   string
	}{
		"one more server":     {types.ActionEntry{Type: "add_dns_nameserver", DNSServer: "10.0.0.54"}, "client name-server 10.0.0.53 2001:db8::53 10.0.0.54"},
		"a server it has":     {types.ActionEntry{Type: "add_dns_nameserver", DNSServer: "2001:db8:0::53"}, ""},
		"one server less":     {types.ActionEntry{Type: "remove_dns_nameserver", DNSServer: "10.0.0.53"}, "client name-server 2001:db8::53"},
		"a server it has not": {types.ActionEntry{Type: "remove_dns_nameserver", DNSServer: "10.0.0.99"}, ""},
		"the domain it has":   {types.ActionEntry{Type: "add_dns_search", DNSDomain: "lab.example"}, ""},
		"its domain goes":     {types.ActionEntry{Type: "remove_dns_search", DNSDomain: "lab.example"}, "no client domain-name"},
		"another's does not":  {types.ActionEntry{Type: "remove_dns_search", DNSDomain: "other.example"}, ""},
	} {
		if got := freertrRows(t, c.action); got != c.want {
			t.Errorf("%s:\n got  %s\n want %s", name, got, c.want)
		}
	}
	cfg := parseFreertrConfig(freertrSample)
	if _, err := freertrFromConfig(cfg, types.ActionEntry{Type: "add_dns_search", DNSDomain: "other.example"}); err == nil || !strings.Contains(err.Error(), "lab.example") {
		t.Errorf("a second search domain: %v", err)
	}
	last := parseFreertrConfig("client name-server 10.0.0.53\r\n")
	if rows, _ := freertrFromConfig(last, types.ActionEntry{Type: "remove_dns_nameserver", DNSServer: "10.0.0.53"}); len(rows) != 1 || rows[0][0] != "no client name-server" {
		t.Errorf("the last server: %v", rows)
	}
	d := NewFreeRtrRouterDriver()
	two := types.ActionEntry{Type: "set_dns", DNSServers: []string{"10.0.0.53"}, DNSSearch: []string{"a.example", "b.example"}}
	if !d.ReadsNode(two) || d.ReadsNode(types.ActionEntry{Type: "set_dns", DNSSearch: []string{"a.example"}}) {
		t.Error("set_dns is held back for more than one search domain alone")
	}
	if _, err := d.CommandsFromNode("ns", "pod", two); err == nil || !strings.Contains(err.Error(), "one search domain") {
		t.Errorf("two search domains: %v", err)
	}
}

// Which actions wait for their turn to read the router, and which it leaves out.
func TestFreeRtrReadsAndDeclines(t *testing.T) {
	d := NewFreeRtrRouterDriver()
	for kind, reads := range map[string]bool{"set_ip": true, "set_mac": true, "remove_static_route": true, "add_dns_nameserver": true, "link_down": false, "set_default_route": false, "add_static_neighbor": false, "clear_dns": false} {
		if got := d.ReadsNode(types.ActionEntry{Type: kind}); got != reads {
			t.Errorf("%s reads the node: %v", kind, got)
		}
	}
	if d.ReadsNode(types.ActionEntry{Type: "add_loopback", Iface: "dum0"}) || !d.ReadsNode(types.ActionEntry{Type: "add_loopback", Iface: "dum0", CIDR: "1.1.1.1/32"}) {
		t.Error("a loopback is read for its address alone")
	}
	offered := map[string]bool{}
	for _, c := range actions.ForDriver(d) {
		for _, a := range c.Actions {
			offered[a.Type] = true
		}
	}
	if offered["add_blackhole_route"] || offered["remove_blackhole_route"] || !offered["add_static_route"] || !offered["add_loopback"] || !offered["add_vlan_subinterface"] || !offered["set_mac"] {
		t.Errorf("offered: %v", offered)
	}
	if why := d.DeclinesAction("add_blackhole_route"); !strings.Contains(why, "discards") {
		t.Errorf("why no blackhole route: %q", why)
	}
}

func TestFreeRtrInterfacesFromItsConfig(t *testing.T) {
	entries := freertrIfaceEntries(parseFreertrConfig(freertrSample))
	var names []string
	byName := map[string]map[string]string{}
	for _, e := range entries {
		names = append(names, e["interface"])
		byName[e["interface"]] = e
	}
	if want := []string{"lo", "dum0", "ethernet1", "ethernet2", "ethernet2.10"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("interfaces %v, want %v", names, want)
	}
	ethernet1 := byName["ethernet1"]
	if ethernet1["state"] != "up" || ethernet1["mtu"] != "1400" || ethernet1["mac"] != "02:00:00:00:01:02" || ethernet1["guestInterface"] != "ethernet1" ||
		ethernet1["ipv4"] != "10.0.1.1/24" || ethernet1["ipv6"] != "2001:db8:0:1:1:1:1:1/64" || ethernet1["addresses"] != "10.0.1.1/24,10.0.7.1/24,10.0.8.1/24,2001:db8:0:1:1:1:1:1/64" {
		t.Errorf("ethernet1: %v", ethernet1)
	}
	if byName["ethernet2"]["state"] != "down" || byName["ethernet2"]["addresses"] != "" {
		t.Errorf("ethernet2: %v", byName["ethernet2"])
	}
}

func TestFreeRtrTables(t *testing.T) {
	routes := freertrRouteRows("typ;prefix;metric;iface;hop;time\r\nS;0.0.0.0/0;5/0;ethernet2;10.91.12.50;00:00:00\r\nC;3.3.3.3/32;0/0;loopback1;null;00:00:00\r\n"+
		"LOC;10.91.1.11/32;0/1;ethernet1;null;00:00:00\r\nO E2;10.5.0.0/16;110/20;ethernet2.10;10.0.10.2;00:01:00\r\n\r\n", "4")
	want := []map[string]string{
		{"destination": "0.0.0.0/0", "family": "4", "protocol": "static", "gateway": "10.91.12.50", "interface": "ethernet2", "distance": "5", "metric": "0", "status": ""},
		{"destination": "3.3.3.3/32", "family": "4", "protocol": "connected", "gateway": "", "interface": "dum0", "distance": "0", "metric": "0", "status": ""},
		{"destination": "10.91.1.11/32", "family": "4", "protocol": "local", "gateway": "", "interface": "ethernet1", "distance": "0", "metric": "1", "status": ""},
		{"destination": "10.5.0.0/16", "family": "4", "protocol": "ospf", "gateway": "10.0.10.2", "interface": "ethernet2.10", "distance": "110", "metric": "20", "status": ""},
	}
	if !reflect.DeepEqual([]map[string]string(routes), want) {
		t.Errorf("routes:\n got  %v\n want %v", routes, want)
	}
	if got := freertrMAC("0200.0000.0a0b"); got != "02:00:00:00:0a:0b" {
		t.Errorf("mac %s", got)
	}
}
