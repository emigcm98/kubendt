package xrd

import (
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"
)

func TestXRdISISPlannedRows(t *testing.T) {
	d := NewXRDRouterDriver()
	const isis = "router isis kubendt "
	const gi1 = isis + "interface GigabitEthernet0/0/0/1 "
	metric := 30
	for name, c := range map[string]struct {
		rows [][]string
		want string
	}{
		"the process, as the platform's routers speak": {d.ISISSetRouter("49.0001.0000.0000.0011.00", "level-2"),
			isis + "net 49.0001.0000.0000.0011.00 ; " + isis + "lsp-mtu 1277 ; " + isis + "is-type level-2-only ; " +
				isis + "address-family ipv4 unicast metric-style wide ; " + isis + "address-family ipv6 unicast metric-style wide ; " + isis + "address-family ipv6 unicast single-topology"},
		"the process stopped": {d.ISISRemoveRouter(), "no router isis kubendt"},
		"an interface for both families": {d.ISISAddInterface("Gi0-0-0-1", "", true, true),
			"interface GigabitEthernet0/0/0/1 ipv6 enable ; " + gi1 + "address-family ipv4 unicast ; " + gi1 + "address-family ipv6 unicast ; no " + gi1 + "circuit-type ; " + gi1 + "hello-padding disable"},
		"an interface for IPv4 alone, at one level": {d.ISISAddInterface("Gi0-0-0-1", "level-1", true, false),
			gi1 + "address-family ipv4 unicast ; no " + gi1 + "address-family ipv6 unicast ; " + gi1 + "circuit-type level-1 ; " + gi1 + "hello-padding disable"},
		"a loopback, which sends no hello": {d.ISISAddInterface("dum0", "", true, false),
			isis + "interface Loopback1 address-family ipv4 unicast ; no " + isis + "interface Loopback1 address-family ipv6 unicast ; no " + isis + "interface Loopback1 circuit-type"},
		"an interface out":       {d.ISISRemoveInterface("lo"), "no " + isis + "interface Loopback0"},
		"passive":                {d.ISISPassiveInterface("lo"), isis + "interface Loopback0 passive"},
		"point to point":         {d.ISISSetNetworkType("Gi0-0-0-1", "point-to-point"), gi1 + "point-to-point"},
		"broadcast, the default": {d.ISISSetNetworkType("Gi0-0-0-1", "broadcast"), "no " + gi1 + "point-to-point"},
		"timers":                 {d.ISISSetTimers("Gi0-0-0-1", 3, 4), gi1 + "hello-interval 3 ; " + gi1 + "hello-multiplier 4"},
		"a link password":        {d.ISISSetAuthentication("Gi0-0-0-1", "md5", "k"), gi1 + "hello-password hmac-md5 clear k"},
		"a plain link password":  {d.ISISSetAuthentication("Gi0-0-0-1", "plain", "k"), gi1 + "hello-password text clear k"},
		"an LSP password, taken unsigned from FRR's lists": {d.ISISSetAreaAuthentication("level-2", "md5", "k"), isis + "lsp-password hmac-md5 clear k level 2 snp send-only"},
		"an LSP password off":                              {d.ISISRemoveAreaAuthentication("level-1"), "no " + isis + "lsp-password level 1"},
		"the overload bit":                                 {d.ISISSetOverloadBit(), isis + "set-overload-bit"},
		"a redistribution planned": {d.ISISRedistribute(capabilities.Redistribution{Source: "connected", Metric: &metric}, "level-2", false),
			"route-policy kubendt-lab\n  pass\nend-policy ; " + isis + "address-family ipv4 unicast redistribute connected level-2 metric 30 route-policy kubendt-lab"},
		"one that needs the router's AS":   {d.ISISRedistribute(capabilities.Redistribution{Source: "bgp"}, "level-2", true), isis + "address-family ipv6 unicast redistribute bgp <as> level-2"},
		"one the router has no source for": {d.ISISRedistribute(capabilities.Redistribution{Source: "kernel"}, "level-2", false), isis + "address-family ipv4 unicast redistribute kernel"},
		"a default route":                  {d.ISISOriginateDefault("level-2", false), isis + "address-family ipv4 unicast default-information originate"},
	} {
		if got := joined(c.rows); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	if d.DeclinesAction("isis_set_bfd") == "" || d.DeclinesAction("isis_set_metric") != "" {
		t.Error("BFD is the one thing declined")
	}
}

func TestXRdISISNeighboursAsItShowsThem(t *testing.T) {
	rows := xrdISISNeighborRows(sample(t, "show-isis-neighbors.txt"))
	if len(rows) != 2 {
		t.Fatalf("neighbours: %v", rows)
	}
	want := map[string]string{"neighbor": "f1-0", "interface": "Gi0-0-0-0", "level": "2", "state": "Up", "hold_time": "29s"}
	for k, v := range want {
		if rows[0][k] != v {
			t.Errorf("%s: got %q, want %q", k, rows[0][k], v)
		}
	}
	if rows[1]["neighbor"] != "x2-0" || rows[1]["interface"] != "Gi0-0-0-1" {
		t.Errorf("the second: %v", rows[1])
	}
}

func TestXRdISISReadsItsNode(t *testing.T) {
	d := NewXRDRouterDriver()
	for _, a := range []string{"isis_set_router", "isis_remove_router", "isis_set_metric", "isis_remove_metric", "isis_redistribute", "isis_remove_redistribute", "isis_originate_default", "isis_remove_originate_default"} {
		if !d.ReadsNode(types.ActionEntry{Type: a}) {
			t.Errorf("%s depends on what the router holds", a)
		}
	}
	for _, a := range []string{"isis_add_interface", "isis_passive_interface", "isis_set_timers", "isis_set_authentication", "isis_set_overload_bit"} {
		if d.ReadsNode(types.ActionEntry{Type: a}) {
			t.Errorf("%s is the same whatever the router holds", a)
		}
	}
}

// The router of running-config-routing.txt: IS-IS at level 2 with a metric
// of 40 on its first link, connected routes into both levels with a metric,
// BGP's into level 2, an IPv4 default route into level 1 and an IPv6 one
// into level 2.
func routed(t *testing.T) xrdConfig {
	t.Helper()
	return parseXRDConfig(sample(t, "running-config-routing.txt"))
}

func TestXRdISISAgainstTheNode(t *testing.T) {
	cfg := routed(t)
	const isis = "router isis kubendt "
	const v4 = isis + "address-family ipv4 unicast "
	const lab = "route-policy kubendt-lab\n  if destination in (10.244.1.0/24 le 32) then\n    drop\n  endif\n  pass\nend-policy ; "
	gi := func(n string) string { return isis + "interface GigabitEthernet0/0/0/" + n + " " }
	metric := 20
	for name, c := range map[string]struct {
		a    types.ActionEntry
		want string
	}{
		"a metric on both families of the link": {types.ActionEntry{Type: "isis_set_metric", Iface: "Gi0-0-0-1", Cost: 15},
			gi("1") + "address-family ipv4 unicast metric 15 ; " + gi("1") + "address-family ipv6 unicast metric 15"},
		"a metric off": {types.ActionEntry{Type: "isis_remove_metric", Iface: "Gi0-0-0-0"},
			"no " + gi("0") + "address-family ipv4 unicast metric ; no " + gi("0") + "address-family ipv6 unicast metric"},
		"a metric off an interface outside IS-IS": {types.ActionEntry{Type: "isis_remove_metric", Iface: "Gi0-0-0-2"}, ""},
		"one level of a redistribution out":       {types.ActionEntry{Type: "isis_remove_redistribute", Redistribute: "connected", Level: "level-1"}, lab + v4 + "redistribute connected level-2 metric 77 route-policy kubendt-lab"},
		"the other level too":                     {types.ActionEntry{Type: "isis_remove_redistribute", Redistribute: "bgp", Level: "level-2"}, "no " + v4 + "redistribute bgp 65001"},
		"a level more for what BGP knows":         {types.ActionEntry{Type: "isis_redistribute", Redistribute: "bgp", Level: "level-1", Metric: &metric}, v4 + "redistribute bgp 65001 level-1-2 metric 20"},
		"static routes, through the lab's policy": {types.ActionEntry{Type: "isis_redistribute", Redistribute: "static", Level: "level-2"}, lab + v4 + "redistribute static level-2 route-policy kubendt-lab"},
		"a default route into level 2 as well": {types.ActionEntry{Type: "isis_originate_default", Level: "level-2"},
			"route-policy kubendt-isis-default-ipv4\n  set level level-1-2\nend-policy ; " + v4 + "default-information originate route-policy kubendt-isis-default-ipv4"},
		"its one level out, the policy with it": {types.ActionEntry{Type: "isis_remove_originate_default", Level: "level-1"}, "no " + v4 + "default-information originate ; no route-policy kubendt-isis-default-ipv4"},
		"an IPv6 one into level 1 too, by a policy of its own": {types.ActionEntry{Type: "isis_originate_default", Level: "level-1", Family: "6"},
			"route-policy kubendt-isis-default-ipv6\n  set level level-1-2\nend-policy ; " + isis + "address-family ipv6 unicast default-information originate route-policy kubendt-isis-default-ipv6"},
		"the IPv6 one out, which names no policy": {types.ActionEntry{Type: "isis_remove_originate_default", Level: "level-2", Family: "6"}, "no " + isis + "address-family ipv6 unicast default-information originate"},
	} {
		if got := fromNode(t, cfg, c.a); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", name, got, c.want)
		}
	}
	// Stopped, the process takes the policy its default route named, and the
	// block of labels it was given.
	if got := fromNode(t, cfg, types.ActionEntry{Type: "isis_remove_router"}); got != "no router isis kubendt ; no route-policy kubendt-isis-default-ipv4" {
		t.Errorf("IS-IS stopped: %q", got)
	}
	blocked := parseXRDConfig(sample(t, "running-config-routing.txt") + "segment-routing\n global-block 17000 17999\n!\n")
	if got := fromNode(t, blocked, types.ActionEntry{Type: "isis_remove_router"}); !strings.Contains(got, "no router isis kubendt ; no segment-routing global-block ; ") {
		t.Errorf("IS-IS stopped with a block of its own: %q", got)
	}
	// BGP does not stop while IS-IS redistributes what it knows, under its AS.
	if _, err := xrdFromConfig(cfg, types.ActionEntry{Type: "bgp_remove_router"}); err == nil || !strings.Contains(err.Error(), "isis_remove_redistribute bgp first") {
		t.Errorf("BGP stopped under IS-IS's redistribution of it: %v", err)
	}
	// Another NET takes the place of the one held.
	got := fromNode(t, cfg, types.ActionEntry{Type: "isis_set_router", NET: "49.0002.0000.0000.0011.00"})
	if !strings.HasPrefix(got, "no "+isis+"net 49.0001.0000.0000.0011.00 ; "+isis+"net 49.0002.0000.0000.0011.00 ; ") || !strings.Contains(got, "no "+isis+"is-type") {
		t.Errorf("another NET: %q", got)
	}
	if got := fromNode(t, cfg, types.ActionEntry{Type: "isis_set_router", NET: "49.0001.0000.0000.0011.00", Level: "level-2"}); strings.Contains(got, "no "+isis+"net") {
		t.Errorf("the same NET: %q", got)
	}
	for name, c := range map[string]struct {
		a    types.ActionEntry
		word string
	}{
		"a metric on an interface outside IS-IS": {types.ActionEntry{Type: "isis_set_metric", Iface: "Gi0-0-0-2", Cost: 5}, "is not in IS-IS"},
		"kernel routes":                          {types.ActionEntry{Type: "isis_redistribute", Redistribute: "kernel"}, "no kernel routes"},
		"OSPF routes":                            {types.ActionEntry{Type: "isis_redistribute", Redistribute: "ospf"}, "runs no OSPF"},
	} {
		if _, err := xrdFromConfig(cfg, c.a); err == nil || !strings.Contains(err.Error(), c.word) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
