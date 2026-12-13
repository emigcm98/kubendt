package capabilities

import (
	"reflect"
	"strings"
	"testing"
)

func TestL3BaseCommands(t *testing.T) {
	var l3 L3Base

	cases := []struct {
		name string
		got  [][]string
		want [][]string
	}{
		{
			"SetIP",
			l3.SetIP("eth0", "10.0.0.1/24"),
			[][]string{{"ip", "addr", "replace", "10.0.0.1/24", "dev", "eth0"}},
		},
		{
			"ReplaceIP",
			l3.ReplaceIP("eth0", "10.0.0.1/24"),
			[][]string{
				{"sh", "-c", `ip -o addr show dev eth0 | grep -q ' 10.0.0.1/24 ' || { ip addr flush dev eth0; ip addr add 10.0.0.1/24 dev eth0; }`},
			},
		},
		{
			"ReplaceIP on lo keeps 127.0.0.1",
			l3.ReplaceIP("lo", "10.255.0.1/32"),
			[][]string{
				{"sh", "-c", `ip -o addr show dev lo | grep -q ' 10.255.0.1/32 ' || { ip addr flush dev lo scope global; ip addr add 10.255.0.1/32 dev lo; }`},
			},
		},
		{
			"RemoveIP",
			l3.RemoveIP("eth0", "10.0.0.1/24"),
			[][]string{{"sh", "-c", "! ip -o addr show dev eth0 | grep -qF ' 10.0.0.1/24 ' || ip addr del 10.0.0.1/24 dev eth0"}},
		},
		{
			"SetDefaultRoute",
			l3.SetDefaultRoute("10.0.0.254"),
			[][]string{{"ip", "route", "replace", "default", "via", "10.0.0.254"}},
		},
		{
			"RemoveDefaultRoute",
			l3.RemoveDefaultRoute(),
			[][]string{{"sh", "-c", "ip route show | grep -q '^default ' || exit 0; ip route del default"}},
		},
		{
			"SetDefaultRoute IPv6",
			l3.SetDefaultRoute("fd00:1::2"),
			[][]string{{"ip", "-6", "route", "replace", "default", "via", "fd00:1::2"}},
		},
		{
			"RemoveDefaultRoute6",
			l3.RemoveDefaultRoute6(),
			[][]string{{"sh", "-c", "ip -6 route show default | grep '^default ' | grep -v -e ' proto ra ' -e ' expires ' | " +
				`while read -r _ line; do set -- $line; hop=; while [ $# -gt 1 ]; do case $1 in via|dev) hop="$hop $1 $2";; esac; shift; done; ip -6 route del default $hop || exit 1; done`}},
		},
		{
			"AddStaticRoute without dev",
			l3.AddStaticRoute("192.168.1.0/24", "10.0.0.254", "", 0),
			[][]string{{"sh", "-c", `ip route replace 192.168.1.0/24 via 10.0.0.254 && ip route show 192.168.1.0/24 | while read -r a rest; do ` +
				`case "$a $rest" in *" via 10.0.0.254 "*|*" via 10.0.0.254") ;; *) continue;; esac; ` +
				`case "$rest" in *"metric "*) m=${rest##*metric }; m=${m%% *};; *) m=0;; esac; ` +
				`[ "$m" = 0 ] || ip route del 192.168.1.0/24 via 10.0.0.254 metric "$m"; done`}},
		},
		{
			"RemoveStaticRoute IPv6 with dev, the gateway as the kernel prints it",
			l3.RemoveStaticRoute("fd00:99::/64", "FD00:1::2", "eth1"),
			[][]string{{"sh", "-c", "ip -6 route show fd00:99::/64 | grep -qF ' via fd00:1::2 ' || exit 0; ip -6 route del fd00:99::/64 via FD00:1::2 dev eth1"}},
		},
		{
			"RemoveBlackholeRoute",
			l3.RemoveBlackholeRoute("10.9.0.0/16"),
			[][]string{{"sh", "-c", "ip route show 10.9.0.0/16 | grep -q '^blackhole ' || exit 0; ip route del blackhole 10.9.0.0/16"}},
		},
		{
			"RemoveBlackholeRoute IPv6",
			l3.RemoveBlackholeRoute("fd00:9::/48"),
			[][]string{{"sh", "-c", "ip -6 route show fd00:9::/48 | grep -q '^blackhole ' || exit 0; ip -6 route del blackhole fd00:9::/48"}},
		},
		{
			"RemoveStaticRoute without dev",
			l3.RemoveStaticRoute("192.168.1.0/24", "10.0.0.254", ""),
			[][]string{{"sh", "-c", "ip route show 192.168.1.0/24 | grep -qF ' via 10.0.0.254 ' || exit 0; ip route del 192.168.1.0/24 via 10.0.0.254"}},
		},
		{
			"AddStaticNeighbor",
			l3.AddStaticNeighbor("eth1", "10.0.1.254", "08:00:00:00:00:fe"),
			[][]string{{"ip", "neigh", "replace", "10.0.1.254", "lladdr", "08:00:00:00:00:fe", "dev", "eth1", "nud", "permanent"}},
		},
		{
			"RemoveStaticNeighbor",
			l3.RemoveStaticNeighbor("eth1", "10.0.1.254"),
			[][]string{{"sh", "-c", "ip neigh show 10.0.1.254 dev eth1 | grep -q PERMANENT || exit 0; ip neigh del 10.0.1.254 dev eth1"}},
		},
	}

	for _, c := range cases {
		if !reflect.DeepEqual(c.got, c.want) {
			t.Errorf("%s:\n got  %v\n want %v", c.name, c.got, c.want)
		}
	}
}

// A distance is the route's metric, on top of the 1024 an IPv6 route starts
// at, and the twins on another metric are the ones deleted.
func TestL3BaseRouteDistance(t *testing.T) {
	l3 := L3Base{}
	cases := []struct {
		name  string
		got   [][]string
		parts []string
	}{
		{"with dev and a distance", l3.AddStaticRoute("192.168.1.0/24", "10.0.0.254", "eth1", 200), []string{
			"ip route replace 192.168.1.0/24 via 10.0.0.254 dev eth1 metric 200 && ip route show 192.168.1.0/24 | ",
			`[ "$m" = 200 ] || ip route del 192.168.1.0/24 via 10.0.0.254 dev eth1 metric "$m"`}},
		{"IPv6, no distance", l3.AddStaticRoute("fd00:99::/64", "FD00:1::2", "", 0), []string{
			"ip -6 route replace fd00:99::/64 via FD00:1::2 && ip -6 route show fd00:99::/64 | ",
			`*" via fd00:1::2 "*|*" via fd00:1::2")`,
			`[ "$m" = 1024 ] || ip -6 route del fd00:99::/64 via FD00:1::2 metric "$m"`}},
		{"IPv6 with a distance", l3.AddStaticRoute("fd00:99::/64", "fd00:1::2", "", 200), []string{
			"ip -6 route replace fd00:99::/64 via fd00:1::2 metric 1224 && ", `[ "$m" = 1224 ] || `}},
		{"blackhole", l3.AddBlackholeRoute("10.9.0.0/16", 250), []string{
			"ip route replace blackhole 10.9.0.0/16 metric 250 && ip route show 10.9.0.0/16 | ",
			`case "$a $rest" in "blackhole "*) ;;`,
			`[ "$m" = 250 ] || ip route del blackhole 10.9.0.0/16 metric "$m"`}},
		{"IPv6 blackhole", l3.AddBlackholeRoute("fd00:9::/48", 0), []string{
			"ip -6 route replace blackhole fd00:9::/48 && ", `[ "$m" = 1024 ] || ip -6 route del blackhole fd00:9::/48 metric "$m"`}},
	}
	for _, c := range cases {
		if len(c.got) != 1 || len(c.got[0]) != 3 || c.got[0][0] != "sh" {
			t.Errorf("%s: want one sh -c, got %q", c.name, c.got)
			continue
		}
		for _, part := range c.parts {
			if !strings.Contains(c.got[0][2], part) {
				t.Errorf("%s: %q lacks %q", c.name, c.got[0][2], part)
			}
		}
	}
}
