package xrd

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/types"
)

// The samples under testdata are what a router of the image printed, cut
// down to what the tests read. It is the border of a lab with four links:
// its fourth interface holds two IPv4 and two IPv6 addresses and a MAC of
// its own, and it has static routes, a static neighbour and a resolver.
func sample(t *testing.T, name string) string {
	t.Helper()
	text, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

func held(t *testing.T) xrdConfig {
	t.Helper()
	return parseXRDConfig(sample(t, "running-config.txt"))
}

func joined(rows [][]string) string {
	var out []string
	for _, r := range rows {
		out = append(out, strings.Join(r, " "))
	}
	return strings.Join(out, " ; ")
}

func fromNode(t *testing.T, cfg xrdConfig, a types.ActionEntry) string {
	t.Helper()
	rows, err := xrdFromConfig(cfg, a)
	if err != nil {
		t.Fatalf("%s: %v", a.Type, err)
	}
	return joined(rows)
}

func TestXRdIsAContainerWithItsOwnDataplane(t *testing.T) {
	d := NewXRDRouterDriver()
	if d.Name() != "XRDRouterDriver" || d.Type() != "router" || d.ExecutorName() != "xr_apply" {
		t.Errorf("it is %s, a %s, through %s", d.Name(), d.Type(), d.ExecutorName())
	}
	if !drivers_meta.IsGuest(d) || drivers_meta.IsGuestVM(d) || drivers_meta.TakesLinksLive(d) || drivers_meta.KeepsStateOnRestart(d) {
		t.Errorf("guest %v, VM %v, links live %v, keeps its state %v", drivers_meta.IsGuest(d), drivers_meta.IsGuestVM(d), drivers_meta.TakesLinksLive(d), drivers_meta.KeepsStateOnRestart(d))
	}
	c := d.InterfaceNameConstraints()
	for _, name := range []string{"Gi0-0-0-0", "Gi0-0-0-12", "Gi0-0-0-999"} {
		if !c.Pattern.MatchString(name) {
			t.Errorf("%s is an interface of the router's", name)
		}
	}
	// The router takes no type but GigabitEthernet for a pod's interface.
	for _, name := range []string{"eth1", "Gi0-0-0-01", "Gi0-0-0-1000", "Gi0-0-1-0", "Te0-0-0-0", "Gi0/0/0/0", "gi0-0-0-0"} {
		if c.Pattern.MatchString(name) {
			t.Errorf("%s was taken for an interface of the router's", name)
		}
	}
	if fmt.Sprintf(c.Template, c.First) != "Gi0-0-0-0" || !c.Pattern.MatchString(fmt.Sprintf(c.Template, 7)) {
		t.Errorf("its names are proposed as %q from %d", c.Template, c.First)
	}
	if images := d.KnownImages(); len(images) != 1 || !strings.HasPrefix(images[0], "localhost/") {
		t.Errorf("the image is each site's own, never one to pull: %v", images)
	}
}

// The image starts the router and tells when it is ready: the driver brings
// no script of its own.
func TestXRdLeavesTheStartToItsImage(t *testing.T) {
	var d any = NewXRDRouterDriver()
	if _, ok := d.(drivers_meta.StartupCommandsProvider); ok {
		t.Error("the image's entrypoint starts the router, the driver has no start command")
	}
	probe := NewXRDRouterDriver().ReadinessProbeCommands()
	if len(probe.Command) != 1 || !strings.HasPrefix(probe.Command[0], "/usr/local/bin/") {
		t.Errorf("the readiness check is the image's own: %v", probe.Command)
	}
}

// Two ways into the router: its console, which the pod's terminal is, and a
// session of its own over ssh, which a change left open must not hold.
func TestXRdOffersItsConsoleAndItsCLI(t *testing.T) {
	d := NewXRDRouterDriver()
	if !drivers_meta.HasConsole(d) {
		t.Error("the pod's terminal is the router's console")
	}
	shells := d.Shells()
	if len(shells) != 1 || shells[0].Mode != "xr" || len(shells[0].Command) != 1 || shells[0].Leave != "no\nabort\n" {
		t.Errorf("shells: %+v", shells)
	}
}

func TestXRdInterfaceNames(t *testing.T) {
	for pod, router := range map[string]string{"Gi0-0-0-0": "GigabitEthernet0/0/0/0", "Gi0-0-0-12": "GigabitEthernet0/0/0/12", "lo": "Loopback0", "eth0": "MgmtEth0/RP0/CPU0/0", "Null0": "Null0"} {
		if got := xrdIface(pod); got != router {
			t.Errorf("%s: the router calls it %s, want %s", pod, got, router)
		}
		if got := xrdPodIface(router); got != pod {
			t.Errorf("%s: the platform calls it %s, want %s", router, got, pod)
		}
	}
	// Some tables shorten the name.
	if got := xrdPodIface("Gi0/0/0/3"); got != "Gi0-0-0-3" {
		t.Errorf("Gi0/0/0/3 is %s", got)
	}
	if got := xrdPodIface("Mg0/RP0/CPU0/0"); got != "eth0" {
		t.Errorf("Mg0/RP0/CPU0/0 is %s", got)
	}
	if got := xrdMAC("02:92:01:02:00:01"); got != "0292.0102.0001" || xrdPodMAC(got) != "02:92:01:02:00:01" {
		t.Errorf("MAC: %s, back %s", got, xrdPodMAC(got))
	}
}

func TestXRdPlannedRows(t *testing.T) {
	d := NewXRDRouterDriver()
	for name, c := range map[string]struct {
		got  [][]string
		want string
	}{
		"link down":                    {d.LinkDown("Gi0-0-0-1"), "interface GigabitEthernet0/0/0/1 shutdown"},
		"link up":                      {d.LinkUp("Gi0-0-0-1"), "no interface GigabitEthernet0/0/0/1 shutdown"},
		"a MAC":                        {d.SetMAC("Gi0-0-0-0", "02:92:01:02:00:01"), "interface GigabitEthernet0/0/0/0 mac-address 0292.0102.0001"},
		"a link's MTU":                 {d.GuestMTUCommands("Gi0-0-0-0", 1450), "interface GigabitEthernet0/0/0/0 mtu 1464"},
		"an address":                   {d.SetIP("Gi0-0-0-0", "10.0.0.1/24"), "interface GigabitEthernet0/0/0/0 ipv4 address 10.0.0.1 255.255.255.0"},
		"the loopback's":               {d.SetIP("lo", "10.255.0.1/32"), "interface Loopback0 ipv4 address 10.255.0.1 255.255.255.255"},
		"an IPv6 address":              {d.SetIP("Gi0-0-0-0", "2001:db8::1/64"), "interface GigabitEthernet0/0/0/0 ipv6 address 2001:db8::1/64"},
		"an address off":               {d.RemoveIP("Gi0-0-0-0", "10.0.0.1/24"), "no interface GigabitEthernet0/0/0/0 ipv4 address 10.0.0.1 255.255.255.0"},
		"a default route":              {d.SetDefaultRoute("10.0.0.254"), "router static address-family ipv4 unicast 0.0.0.0/0 10.0.0.254"},
		"an IPv6 default":              {d.SetDefaultRoute("2001:db8::fe"), "router static address-family ipv6 unicast ::/0 2001:db8::fe"},
		"a route":                      {d.AddStaticRoute("10.9.0.7/24", "10.0.0.2", "", 0), "router static address-family ipv4 unicast 10.9.0.0/24 10.0.0.2"},
		"a route by interface":         {d.AddStaticRoute("10.9.0.0/24", "10.0.0.2", "Gi0-0-0-1", 200), "router static address-family ipv4 unicast 10.9.0.0/24 GigabitEthernet0/0/0/1 10.0.0.2 200"},
		"a route off":                  {d.RemoveStaticRoute("10.9.0.0/24", "10.0.0.2", "Gi0-0-0-1"), "no router static address-family ipv4 unicast 10.9.0.0/24 GigabitEthernet0/0/0/1 10.0.0.2"},
		"an IPv6 route":                {d.AddStaticRoute("2001:db8:9::/64", "2001:db8::2", "", 0), "router static address-family ipv6 unicast 2001:db8:9::/64 2001:db8::2"},
		"a route to nowhere":           {d.AddBlackholeRoute("10.9.0.0/24", 250), "router static address-family ipv4 unicast 10.9.0.0/24 Null0 250"},
		"nowhere, off":                 {d.RemoveBlackholeRoute("10.9.0.0/24"), "no router static address-family ipv4 unicast 10.9.0.0/24 Null0"},
		"a neighbour":                  {d.AddStaticNeighbor("Gi0-0-0-0", "10.0.0.77", "02:00:00:00:00:77"), "arp 10.0.0.77 0200.0000.0077 ARPA"},
		"a neighbour off":              {d.RemoveStaticNeighbor("Gi0-0-0-0", "10.0.0.77"), "no arp 10.0.0.77 0000.0000.0000 ARPA"},
		"a name server":                {d.AddDNSNameserver("10.0.0.53"), "domain name-server 10.0.0.53"},
		"a search domain off":          {d.RemoveDNSSearch("lab.example"), "no domain list lab.example"},
		"a resolver":                   {d.SetDNS([]string{"10.0.0.53", "10.0.0.54"}, []string{"lab.example"}), "domain name-server 10.0.0.53 ; domain name-server 10.0.0.54 ; domain list lab.example"},
		"a gateway that is no address": {d.AddStaticRoute("10.9.0.0/24", "router-b", "", 0), ""},
	} {
		if got := joined(c.got); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

// Gi0-0-0-3 holds 10.92.102.1/24, 10.92.112.1/24 secondary to it and two IPv6
// addresses; Gi0-0-0-0 holds one address and Gi0-0-0-8 does not exist.
func TestXRdAddressesAgainstTheNode(t *testing.T) {
	cfg := held(t)
	const gi3, gi0 = "interface GigabitEthernet0/0/0/3 ", "interface GigabitEthernet0/0/0/0 "
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string
	}{
		"the first address is the interface's own":   {types.ActionEntry{Type: "set_ip", Iface: "Gi0-0-0-8", CIDR: "10.9.0.1/24"}, "interface GigabitEthernet0/0/0/8 ipv4 address 10.9.0.1 255.255.255.0"},
		"the next is secondary to it":                {types.ActionEntry{Type: "set_ip", Iface: "Gi0-0-0-3", CIDR: "10.92.122.1/24"}, gi3 + "ipv4 address 10.92.122.1 255.255.255.0 secondary"},
		"one it holds is left":                       {types.ActionEntry{Type: "set_ip", Iface: "Gi0-0-0-3", CIDR: "10.92.102.1/24"}, ""},
		"a secondary it holds is left":               {types.ActionEntry{Type: "set_ip", Iface: "Gi0-0-0-3", CIDR: "10.92.112.1/24"}, ""},
		"IPv6 addresses stand side by side":          {types.ActionEntry{Type: "set_ip", Iface: "Gi0-0-0-3", CIDR: "fd92:122::1/64"}, gi3 + "ipv6 address fd92:122::1/64"},
		"a secondary leaves":                         {types.ActionEntry{Type: "remove_ip", Iface: "Gi0-0-0-3", CIDR: "10.92.112.1/24"}, "no " + gi3 + "ipv4 address 10.92.112.1 255.255.255.0 secondary"},
		"the own one leaves, a secondary takes over": {types.ActionEntry{Type: "remove_ip", Iface: "Gi0-0-0-3", CIDR: "10.92.102.1/24"}, "no " + gi3 + "ipv4 address 10.92.112.1 255.255.255.0 secondary ; " + gi3 + "ipv4 address 10.92.112.1 255.255.255.0"},
		"the only one leaves":                        {types.ActionEntry{Type: "remove_ip", Iface: "Gi0-0-0-0", CIDR: "10.92.1.10/30"}, "no " + gi0 + "ipv4 address 10.92.1.10 255.255.255.252"},
		"an IPv6 one leaves":                         {types.ActionEntry{Type: "remove_ip", Iface: "Gi0-0-0-3", CIDR: "fd92:112::1/64"}, "no " + gi3 + "ipv6 address fd92:112::1/64"},
		"one it does not hold":                       {types.ActionEntry{Type: "remove_ip", Iface: "Gi0-0-0-3", CIDR: "10.1.1.1/24"}, ""},
		"replaced by another":                        {types.ActionEntry{Type: "replace_ip", Iface: "Gi0-0-0-3", CIDR: "10.92.200.1/24"}, "no " + gi3 + "ipv4 address 10.92.112.1 255.255.255.0 secondary ; no " + gi3 + "ipv6 address fd92:102::1/64 ; no " + gi3 + "ipv6 address fd92:112::1/64 ; " + gi3 + "ipv4 address 10.92.200.1 255.255.255.0"},
		"replaced by its own, the rest goes":         {types.ActionEntry{Type: "replace_ip", Iface: "Gi0-0-0-3", CIDR: "10.92.102.1/24"}, "no " + gi3 + "ipv4 address 10.92.112.1 255.255.255.0 secondary ; no " + gi3 + "ipv6 address fd92:102::1/64 ; no " + gi3 + "ipv6 address fd92:112::1/64"},
		"replaced by an IPv6 one":                    {types.ActionEntry{Type: "replace_ip", Iface: "Gi0-0-0-3", CIDR: "fd92:102::1/64"}, "no " + gi3 + "ipv4 address 10.92.112.1 255.255.255.0 secondary ; no " + gi3 + "ipv6 address fd92:112::1/64 ; no " + gi3 + "ipv4 address 10.92.102.1 255.255.255.0"},
		"replaced where one address is":              {types.ActionEntry{Type: "replace_ip", Iface: "Gi0-0-0-0", CIDR: "10.92.1.10/30"}, ""},
	} {
		if got := fromNode(t, cfg, c.a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	if _, err := xrdFromConfig(cfg, types.ActionEntry{Type: "set_ip", Iface: "Gi0-0-0-0", CIDR: "ten"}); err == nil {
		t.Error("an address that is none was taken")
	}
}

// The router holds a default route with a distance, a backup some static
// route put there, which the default route's own actions leave alone.
func TestXRdDefaultRouteAgainstTheNode(t *testing.T) {
	const static = "router static address-family ipv4 unicast "
	cfg := held(t)
	if got := fromNode(t, cfg, types.ActionEntry{Type: "set_default_route", Gateway: "10.92.102.254"}); got != static+"0.0.0.0/0 10.92.102.254" {
		t.Errorf("next to a backup: %q", got)
	}
	if got := fromNode(t, cfg, types.ActionEntry{Type: "remove_default_route"}); got != "" {
		t.Errorf("only a backup there, nothing to remove: %q", got)
	}
	plain := parseXRDConfig("router static\n address-family ipv4 unicast\n  0.0.0.0/0 10.0.0.254\n  0.0.0.0/0 10.0.0.253 250\n !\n address-family ipv6 unicast\n  ::/0 2001:db8::fe\n !\n!\nend\n")
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string
	}{
		"another gateway takes over": {types.ActionEntry{Type: "set_default_route", Gateway: "10.0.0.1"}, "no " + static + "0.0.0.0/0 10.0.0.254 ; " + static + "0.0.0.0/0 10.0.0.1"},
		"the same gateway":           {types.ActionEntry{Type: "set_default_route", Gateway: "10.0.0.254"}, ""},
		"removed, the backup stays":  {types.ActionEntry{Type: "remove_default_route"}, "no " + static + "0.0.0.0/0 10.0.0.254"},
		"the IPv6 one removed":       {types.ActionEntry{Type: "remove_default_route", Family: "6"}, "no router static address-family ipv6 unicast ::/0 2001:db8::fe"},
		"an IPv6 gateway":            {types.ActionEntry{Type: "set_default_route", Gateway: "2001:db8::1"}, "no router static address-family ipv6 unicast ::/0 2001:db8::fe ; router static address-family ipv6 unicast ::/0 2001:db8::1"},
	} {
		if got := fromNode(t, plain, c.a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

// The router holds the name server 10.92.102.53 and the search domain lab.example.
func TestXRdResolverAgainstTheNode(t *testing.T) {
	cfg := held(t)
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string
	}{
		"another server, the same domain": {types.ActionEntry{Type: "set_dns", DNSServers: []string{"10.0.0.53"}, DNSSearch: []string{"lab.example"}}, "no domain name-server 10.92.102.53 ; domain name-server 10.0.0.53"},
		"what it holds":                   {types.ActionEntry{Type: "set_dns", DNSServers: []string{"10.92.102.53"}, DNSSearch: []string{"lab.example"}}, ""},
		"two domains":                     {types.ActionEntry{Type: "set_dns", DNSServers: []string{"10.92.102.53"}, DNSSearch: []string{"lab.example", "example.org"}}, "domain list example.org"},
		"cleared":                         {types.ActionEntry{Type: "clear_dns"}, "no domain name-server 10.92.102.53 ; no domain list lab.example"},
	} {
		if got := fromNode(t, cfg, c.a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
}

func TestXRdReadsItsNodeAndRefuses(t *testing.T) {
	d := NewXRDRouterDriver()
	for _, a := range []string{"set_ip", "replace_ip", "remove_ip", "set_default_route", "remove_default_route", "set_dns", "clear_dns"} {
		if !d.ReadsNode(types.ActionEntry{Type: a}) {
			t.Errorf("%s has to read the router first", a)
		}
	}
	for _, a := range []string{"add_static_route", "remove_static_route", "link_down", "set_mac", "add_dns_nameserver"} {
		if d.ReadsNode(types.ActionEntry{Type: a}) {
			t.Errorf("%s is the same whatever the router holds", a)
		}
	}
	v6 := types.ActionEntry{Type: "add_static_neighbor", Iface: "Gi0-0-0-0", Neighbor: "2001:db8::77", MAC: "02:00:00:00:00:77"}
	if !d.ReadsNode(v6) {
		t.Error("an IPv6 static neighbour has to reach the refusal")
	}
	if err := xrdRefusal(v6); err == nil || !strings.Contains(err.Error(), "no static IPv6 neighbours") {
		t.Errorf("an IPv6 static neighbour: %v", err)
	}
	if d.ReadsNode(types.ActionEntry{Type: "add_static_neighbor", Neighbor: "10.0.0.77"}) {
		t.Error("an IPv4 static neighbour needs no read")
	}
	if _, err := xrdFromConfig(xrdConfig{}, types.ActionEntry{Type: "link_up"}); err == nil {
		t.Error("an action that reads nothing was built from the router")
	}
}

func TestXRdConfigIsReadWholeLines(t *testing.T) {
	cfg := held(t)
	for _, want := range []string{
		"hostname e2",
		"interface GigabitEthernet0/0/0/3 ipv4 address 10.92.112.1 255.255.255.0 secondary",
		"router static address-family ipv4 unicast 10.250.2.0/24 GigabitEthernet0/0/0/3 10.92.102.10",
		"router static address-family ipv6 unicast fd92:250::/64 fd92:102::10",
		"domain name-server 10.92.102.53",
	} {
		if !contains(cfg.lines, want) {
			t.Errorf("the configuration lacks %q", want)
		}
	}
	for _, line := range cfg.lines {
		if strings.HasPrefix(line, "!") || line == "end" {
			t.Errorf("%q is no line of the configuration", line)
		}
	}
	routes := cfg.routes(false, "0.0.0.0/0")
	if len(routes) != 1 || routes[0].key != "0.0.0.0/0 10.92.102.10" || routes[0].distance != "250" {
		t.Errorf("the default routes it holds: %+v", routes)
	}
	if got := cfg.addrs("Gi0-0-0-3"); got.primary != "10.92.102.1/24" || len(got.secondary) != 1 || len(got.v6) != 2 {
		t.Errorf("Gi0-0-0-3 holds %+v", got)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func row(rows capabilities.Rows, key, value string) map[string]string {
	for _, r := range rows {
		if r[key] == value {
			return r
		}
	}
	return nil
}

func TestXRdInterfacesAsItShowsThem(t *testing.T) {
	entries := xrdIfaceEntries(sample(t, "show-interfaces.txt"), held(t))
	var names []string
	for _, e := range entries {
		names = append(names, e["interface"])
	}
	if got := strings.Join(names, " "); got != "lo Gi0-0-0-0 Gi0-0-0-3" {
		t.Fatalf("interfaces: %s", got)
	}
	fourth := entries[2]
	want := map[string]string{"interface": "Gi0-0-0-3", "guestInterface": "GigabitEthernet0/0/0/3", "state": "up", "mtu": "1450", "mac": "02:92:01:02:00:01",
		"addresses": "10.92.102.1/24,10.92.112.1/24,fd92:102::1/64,fd92:112::1/64"}
	for k, v := range want {
		if fourth[k] != v {
			t.Errorf("the fourth interface, %s: got %q, want %q", k, fourth[k], v)
		}
	}
	if lo := entries[0]; lo["guestInterface"] != "Loopback0" || lo["addresses"] != "10.92.0.4/32" || lo["state"] != "up" {
		t.Errorf("the loopback: %v", lo)
	}
	down := xrdIfaceEntries("GigabitEthernet0/0/0/0 is administratively down, line protocol is administratively down \n  Hardware is GigabitEthernet, address is 0292.0102.0001 (bia 7245.dd92.d446)\n  MTU 1514 bytes, BW 1000000 Kbit\n", xrdConfig{})
	if len(down) != 1 || down[0]["state"] != "down" || down[0]["mtu"] != "1500" {
		t.Errorf("an interface shut down: %v", down)
	}
}

func TestXRdRoutesAsItShowsThem(t *testing.T) {
	rows := xrdRouteRows(sample(t, "show-route-ipv4.txt"), "4")
	for name, c := range map[string]struct {
		destination string
		want        map[string]string
	}{
		"a static route with its distance": {"10.250.1.0/24", map[string]string{"protocol": "static", "gateway": "10.92.102.10", "distance": "200", "metric": "0", "interface": ""}},
		"one by interface":                 {"10.250.2.0/24", map[string]string{"protocol": "static", "gateway": "10.92.102.10", "interface": "Gi0-0-0-3", "distance": "1"}},
		"one to nowhere":                   {"10.250.3.0/24", map[string]string{"protocol": "static", "gateway": "", "interface": "Null0"}},
		"the default":                      {"0.0.0.0/0", map[string]string{"protocol": "static", "gateway": "10.92.102.10", "distance": "250"}},
		"a connected network":              {"10.92.1.8/30", map[string]string{"protocol": "connected", "gateway": "", "interface": "Gi0-0-0-0"}},
		"its own address":                  {"10.92.0.4/32", map[string]string{"protocol": "local", "interface": "lo"}},
		"one IS-IS learned":                {"10.92.0.1/32", map[string]string{"protocol": "isis", "gateway": "10.92.1.21", "interface": "Gi0-0-0-1", "distance": "115", "metric": "20"}},
		"one BGP learned":                  {"10.93.101.0/24", map[string]string{"protocol": "bgp", "gateway": "10.90.0.2", "distance": "20", "interface": ""}},
	} {
		r := row(rows, "destination", c.destination)
		if r == nil {
			t.Errorf("%s: no row for %s", name, c.destination)
			continue
		}
		for k, v := range c.want {
			if r[k] != v {
				t.Errorf("%s, %s: got %q, want %q", name, k, r[k], v)
			}
		}
	}
	// A prefix with two ways is two rows.
	var ways []string
	for _, r := range rows {
		if r["destination"] == "10.92.0.2/32" {
			ways = append(ways, r["gateway"]+" "+r["interface"])
		}
	}
	if got := strings.Join(ways, ", "); got != "10.92.1.9 Gi0-0-0-0, 10.92.1.21 Gi0-0-0-1" {
		t.Errorf("the two ways to 10.92.0.2: %s", got)
	}
	// IPv6 rows are wrapped over two lines.
	v6 := xrdRouteRows(sample(t, "show-route-ipv6.txt"), "6")
	if r := row(v6, "destination", "fd92:250::/64"); r == nil || r["protocol"] != "static" || r["gateway"] != "fd92:102::10" || r["distance"] != "1" || r["family"] != "6" {
		t.Errorf("the IPv6 static route: %v", r)
	}
	if r := row(v6, "destination", "fd92:102::/64"); r == nil || r["protocol"] != "connected" || r["interface"] != "Gi0-0-0-3" {
		t.Errorf("the IPv6 connected network: %v", r)
	}
}

func TestXRdNeighboursAsItShowsThem(t *testing.T) {
	rows := xrdNeighborRows(sample(t, "show-arp.txt"))
	if r := row(rows, "address", "10.92.102.77"); r == nil || r["state"] != "PERMANENT" || r["mac"] != "02:92:01:02:00:77" || r["interface"] != "Gi0-0-0-3" {
		t.Errorf("the static neighbour: %v", r)
	}
	if r := row(rows, "address", "10.90.0.2"); r == nil || r["state"] != "REACHABLE" || r["interface"] != "Gi0-0-0-2" {
		t.Errorf("a learned neighbour: %v", r)
	}
	if r := row(rows, "address", "10.92.102.1"); r != nil {
		t.Errorf("the router's own address is no neighbour: %v", r)
	}
	v6 := xrdNeighborRows("IPv6 Address                             Age  Link-layer Add State Interface            Location\n" +
		"fd92:102::10                               42 aa9c.5bfb.e7b8 REACH Gi0/0/0/3            0/RP0/CPU0\n" +
		"[Mcast adjacency]                           - 0000.0000.0000 REACH Gi0/0/0/3            0/RP0/CPU0\n")
	if len(v6) != 1 || v6[0]["address"] != "fd92:102::10" || v6[0]["interface"] != "Gi0-0-0-3" || v6[0]["mac"] != "aa:9c:5b:fb:e7:b8" {
		t.Errorf("IPv6 neighbours: %v", v6)
	}
}

// The pod's eth0 is the router's management interface, with the pod's
// address and the cluster's default route in the router's own table. A
// default route of the lab's takes its place, as on any node.
func TestXRdManagementIsThePodsEth0(t *testing.T) {
	cfg := parseXRDConfig("interface MgmtEth0/RP0/CPU0/0\n mtu 1464\n ipv4 address 10.244.1.116 255.255.255.0\n!\n" +
		"router static\n address-family ipv4 unicast\n  0.0.0.0/0 MgmtEth0/RP0/CPU0/0 10.244.1.1\n !\n!\nend\n")
	entries := xrdIfaceEntries(sample(t, "show-interfaces-mgmt.txt"), cfg)
	if len(entries) != 1 {
		t.Fatalf("interfaces: %v", entries)
	}
	want := map[string]string{"interface": "eth0", "guestInterface": "MgmtEth0/RP0/CPU0/0", "state": "up", "mtu": "1450", "mac": "8a:35:0b:09:61:b5", "addresses": "10.244.1.116/24"}
	for k, v := range want {
		if entries[0][k] != v {
			t.Errorf("eth0, %s: got %q, want %q", k, entries[0][k], v)
		}
	}
	rows := xrdRouteRows("S*   0.0.0.0/0 [1/0] via 10.244.1.1, 00:00:48, MgmtEth0/RP0/CPU0/0\n"+
		"C    10.244.1.0/24 is directly connected, 00:00:48, MgmtEth0/RP0/CPU0/0\n", "4")
	if r := row(rows, "destination", "0.0.0.0/0"); r == nil || r["gateway"] != "10.244.1.1" || r["interface"] != "eth0" {
		t.Errorf("the cluster's default route: %v", r)
	}
	if r := row(rows, "destination", "10.244.1.0/24"); r == nil || r["protocol"] != "connected" || r["interface"] != "eth0" {
		t.Errorf("the pod's network: %v", r)
	}
	neighbours := xrdNeighborRows("Address         Age        Hardware Addr   State      Type  Interface\n" +
		"10.244.1.1      00:00:29   a649.596b.4e52  Dynamic    ARPA  MgmtEth0/RP0/CPU0/0\n" +
		"10.244.1.116    -          8a35.0b09.61b5  Interface  ARPA  MgmtEth0/RP0/CPU0/0\n")
	if len(neighbours) != 1 || neighbours[0]["address"] != "10.244.1.1" || neighbours[0]["interface"] != "eth0" {
		t.Errorf("the pod's gateway as a neighbour: %v", neighbours)
	}

	const static = "router static address-family ipv4 unicast "
	const held = "0.0.0.0/0 MgmtEth0/RP0/CPU0/0 10.244.1.1"
	if got := fromNode(t, cfg, types.ActionEntry{Type: "set_default_route", Gateway: "10.94.12.2"}); got != "no "+static+held+" ; "+static+"0.0.0.0/0 10.94.12.2" {
		t.Errorf("the lab's default route: %q", got)
	}
	if got := fromNode(t, cfg, types.ActionEntry{Type: "remove_default_route"}); got != "no "+static+held {
		t.Errorf("the default route removed: %q", got)
	}
}

// A loopback takes a second address beside the one it has, as the catalogue
// says of the action, and the first one as its own.
func TestXRdLoopbackTakesAnAddressMore(t *testing.T) {
	first := types.ActionEntry{Type: "add_loopback", Iface: "dum0", CIDR: "10.9.0.1/32"}
	if got := fromNode(t, parseXRDConfig(""), first); got != "interface Loopback1 ; interface Loopback1 ipv4 address 10.9.0.1 255.255.255.255" {
		t.Errorf("a first address: %q", got)
	}
	held := parseXRDConfig("interface Loopback1\n ipv4 address 10.9.0.1 255.255.255.255\n!\n")
	second := types.ActionEntry{Type: "add_loopback", Iface: "dum0", CIDR: "10.9.0.2/32"}
	if got := fromNode(t, held, second); got != "interface Loopback1 ; interface Loopback1 ipv4 address 10.9.0.2 255.255.255.255 secondary" {
		t.Errorf("a second address: %q", got)
	}
	d := NewXRDRouterDriver()
	if !d.ReadsNode(second) || d.ReadsNode(types.ActionEntry{Type: "add_loopback", Iface: "dum0"}) {
		t.Error("a loopback reads the router for its address, and not without one")
	}
}
