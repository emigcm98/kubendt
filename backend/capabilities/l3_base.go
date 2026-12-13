package capabilities

import (
	"fmt"
	"net"
	"strings"
)

type L3Base struct{}

// replace rather than add, so a repeated set_ip (a replay, a declared
// address set again) does not fail with "File exists".
func (L3Base) SetIP(iface, cidr string) [][]string {
	return [][]string{{"ip", "addr", "replace", cidr, "dev", iface}}
}

// ReplaceIP leaves the interface alone when it already carries the address,
// so a replay does not flush and re-add what is there. On lo only the global
// addresses go, a plain flush would take 127.0.0.1 with them.
func (L3Base) ReplaceIP(iface, cidr string) [][]string {
	flush := "ip addr flush dev " + iface
	if iface == "lo" {
		flush += " scope global"
	}
	return [][]string{{"sh", "-c",
		`ip -o addr show dev ` + iface + ` | grep -q ' ` + cidr + ` ' || { ` + flush + `; ip addr add ` + cidr + ` dev ` + iface + `; }`}}
}

// Removing an address that is not there is nothing to do, not an error: a
// replay may run before the MTU pass has put a declared address back, and a
// failed replay would drop the operation from the history.
func (L3Base) RemoveIP(iface, cidr string) [][]string {
	return [][]string{{"sh", "-c",
		"! ip -o addr show dev " + iface + " | grep -qF ' " + cidr + " ' || ip addr del " + cidr + " dev " + iface}}
}

func (L3Base) SetDefaultRoute(gateway string) [][]string {
	if IsIPv6(gateway) {
		return [][]string{{"ip", "-6", "route", "replace", "default", "via", gateway}}
	}
	return [][]string{{"ip", "route", "replace", "default", "via", gateway}}
}

// linuxRemoveDefault deletes, each by its gateway, the default routes that
// sit where set_default_route puts one, at the family's own metric: the one
// it set or, with none, the pod's own through its cluster interface. A
// backup, a route to everything with a distance, has another metric and
// stays. Nothing there is nothing to do, not an error: the kernel drops the
// routes of an interface that goes down, and a remove that failed then would
// keep its row for link_up to bring the route back.
func linuxRemoveDefault(ip, main string) [][]string {
	return [][]string{{"sh", "-c", ip + " route show default | grep '^default ' | " + main + " | " +
		`while read -r _ line; do set -- $line; hop=; while [ $# -gt 1 ]; do case $1 in via|dev|metric) hop="$hop $1 $2";; esac; shift; done; ` +
		ip + ` route del default $hop || exit 1; done`}}
}

// An IPv4 route at the kernel's own metric shows none.
func (L3Base) RemoveDefaultRoute() [][]string {
	return linuxRemoveDefault("ip", "grep -v ' metric '")
}

// An IPv6 one shows it. A default route heard from a router stays too: it
// would be back with the next advertisement, and a replay at a restart would
// cut the node off until then. iproute2 marks those "proto ra", BusyBox only
// shows that they expire.
func (L3Base) RemoveDefaultRoute6() [][]string {
	return linuxRemoveDefault("ip -6", fmt.Sprintf("grep -E ' metric %d( |$)' | grep -v -e ' proto ra ' -e ' expires '", linuxMetric("::/0", 0)))
}

// A plain Linux node has no distance, so it goes in as the route's metric,
// which orders the routes to a prefix the same way. IPv6 routes start at
// 1024 where IPv4 ones start at 0, and the distance goes on top of that.
func linuxMetric(dstCIDR string, distance int) int {
	if IsIPv6(dstCIDR) {
		return 1024 + distance
	}
	return distance
}

// linuxRoute sets a route with replace, so a repeated action does not fail
// with "File exists" and a new next hop on the same metric wins, then
// deletes its twins on another metric, which a distance sent again with
// another value would leave. mine is the pattern its lines of `ip route
// show` match.
func linuxRoute(dstCIDR, route, mine string, distance int) [][]string {
	ip := "ip"
	if IsIPv6(dstCIDR) {
		ip = "ip -6"
	}
	metric := linuxMetric(dstCIDR, distance)
	set := ip + " route replace " + route
	if distance > 0 {
		set += fmt.Sprintf(" metric %d", metric)
	}
	return [][]string{{"sh", "-c", set + " && " + ip + " route show " + dstCIDR + ` | while read -r a rest; do ` +
		`case "$a $rest" in ` + mine + `) ;; *) continue;; esac; ` +
		`case "$rest" in *"metric "*) m=${rest##*metric }; m=${m%% *};; *) m=0;; esac; ` +
		fmt.Sprintf(`[ "$m" = %d ] || %s route del %s metric "$m"; done`, metric, ip, route)}}
}

// shownGateway is a gateway as `ip route show` prints it.
func shownGateway(via string) string {
	if ip := net.ParseIP(via); ip != nil {
		return ip.String()
	}
	return via
}

func (L3Base) AddStaticRoute(dstCIDR, via, dev string, distance int) [][]string {
	route := dstCIDR + " via " + via
	if dev != "" {
		route += " dev " + dev
	}
	shown := shownGateway(via)
	return linuxRoute(dstCIDR, route, `*" via `+shown+` "*|*" via `+shown+`"`, distance)
}

// A route that is not there is nothing to remove, as with the default one.
func (L3Base) RemoveStaticRoute(dstCIDR, via, dev string) [][]string {
	ip := "ip"
	if IsIPv6(dstCIDR) {
		ip = "ip -6"
	}
	route := dstCIDR + " via " + via
	if dev != "" {
		route += " dev " + dev
	}
	return [][]string{{"sh", "-c", ip + " route show " + dstCIDR + " | grep -qF ' via " + shownGateway(via) + " ' || exit 0; " + ip + " route del " + route}}
}

func (L3Base) AddBlackholeRoute(dstCIDR string, distance int) [][]string {
	return linuxRoute(dstCIDR, "blackhole "+dstCIDR, `"blackhole "*`, distance)
}

func (L3Base) RemoveBlackholeRoute(dstCIDR string) [][]string {
	ip := "ip"
	if IsIPv6(dstCIDR) {
		ip = "ip -6"
	}
	return [][]string{{"sh", "-c", ip + " route show " + dstCIDR + " | grep -q '^blackhole ' || exit 0; " + ip + " route del blackhole " + dstCIDR}}
}

// replace, so a replay does not fail on an entry already there, and
// permanent, so the kernel never ages it out or probes it.
func (L3Base) AddStaticNeighbor(iface, address, mac string) [][]string {
	return [][]string{{"ip", "neigh", "replace", address, "lladdr", mac, "dev", iface, "nud", "permanent"}}
}

// An entry that is not there is nothing to remove: the kernel drops them all
// when the interface goes down.
func (L3Base) RemoveStaticNeighbor(iface, address string) [][]string {
	return [][]string{{"sh", "-c", "ip neigh show " + address + " dev " + iface + " | grep -q PERMANENT || exit 0; ip neigh del " + address + " dev " + iface}}
}

func (L3Base) AddDNSNameserver(server string) [][]string {
	// Idempotent: only adds if missing (uses tee instead of sed -i)
	cmd := fmt.Sprintf(
		"grep -q '^nameserver %s$' /etc/resolv.conf || echo 'nameserver %s' | tee -a /etc/resolv.conf > /dev/null",
		server, server,
	)
	return [][]string{{"sh", "-c", cmd}}
}

// The rewrites below read resolv.conf whole into a variable before the
// redirect truncates it: a pipe into tee on the same file races and can
// leave it empty. No rename, the file is a bind mount of kubelet's.
func (L3Base) RemoveDNSNameserver(server string) [][]string {
	cmd := fmt.Sprintf(
		"c=$(grep -v '^nameserver %s$' /etc/resolv.conf); printf '%%s\\n' \"$c\" > /etc/resolv.conf",
		server,
	)
	return [][]string{{"sh", "-c", cmd}}
}

func (L3Base) AddDNSSearch(domain string) [][]string {
	// If search line does not exist, creates it; if it exists, adds domain if missing
	cmd := fmt.Sprintf(
		"if grep -q '^search ' /etc/resolv.conf; then "+
			"grep -q '^search .* %s' /etc/resolv.conf || "+
			"{ c=$(sed 's/^search .*/& %s/' /etc/resolv.conf); printf '%%s\\n' \"$c\" > /etc/resolv.conf; }; "+
			"else echo 'search %s' | tee -a /etc/resolv.conf > /dev/null; fi",
		domain, domain, domain,
	)
	return [][]string{{"sh", "-c", cmd}}
}

func (L3Base) RemoveDNSSearch(domain string) [][]string {
	// Removes domain from search line (keeping other domains)
	cmd := fmt.Sprintf(
		"c=$(sed 's/^search \\(.*\\) %s /search \\1 /' /etc/resolv.conf | sed 's/^search \\(.*\\) %s$/search \\1/' | sed 's/ *$//'); printf '%%s\\n' \"$c\" > /etc/resolv.conf",
		domain, domain,
	)
	return [][]string{{"sh", "-c", cmd}}
}

// resolvBackup is kubelet's resolv.conf, kept the first time set_dns
// replaces it so clear_dns can put it back.
const resolvBackup = "/etc/resolv.conf.kubendt"

func (L3Base) SetDNS(servers, search []string) [][]string {
	content := ""
	for _, s := range servers {
		content += "nameserver " + s + "\\n"
	}
	if len(search) > 0 {
		content += "search " + strings.Join(search, " ") + "\\n"
	}
	cmd := fmt.Sprintf("[ -f %s ] || cp /etc/resolv.conf %s; printf '%s' > /etc/resolv.conf", resolvBackup, resolvBackup, content)
	return [][]string{{"sh", "-c", cmd}}
}

func (L3Base) ClearDNS() [][]string {
	cmd := fmt.Sprintf("if [ -f %s ]; then cat %s > /etc/resolv.conf; fi", resolvBackup, resolvBackup)
	return [][]string{{"sh", "-c", cmd}}
}
