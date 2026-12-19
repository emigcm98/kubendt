package openwrt

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"kubendt/actions"
	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
)

// NAT on OpenWrt is its firewall's: an interface that masquerades or takes a
// port forward is in a zone of /etc/config/firewall, and a port forward is a
// redirect from that zone. A zone made for it lets everything through, as an
// interface outside every zone is left by the image's defaults, and goes
// when nothing uses it any more. The pod's own interface has its zone from
// the image, which masquerades like any other.

var _ capabilities.NATCapable = (*OpenWrtRouterDriver)(nil)
var _ capabilities.NATRuleInspector = (*OpenWrtRouterDriver)(nil)
var _ drivers_meta.SNATInterfaceInspector = (*OpenWrtRouterDriver)(nil)

// uciFirewallLib is the shell every action on the firewall starts with.
//
//	zone DEV    the zone section that lists the device, if any
//	zname DEV   a name for its zone, which takes eleven characters at most
//	zoned DEV   its zone in $z and its name in $zn, made if it has none
//	unzone DEV  its zone away, when made for it and nothing is left in it
//	fapply      commit and reload the firewall, when something changed, drop
//	            the empty chains a reload leaves of a zone that went, and
//	            forget the connections: one that began before a translation
//	            was there keeps going without it for as long as it lives,
//	            which a tunnel's keepalives make forever
const uciFirewallLib = `zone() { for zs in $(uci -X -q show firewall | sed -n "s/^firewall\.\([^.=]*\)=zone$/\1/p"); do case " $(uci -q get firewall.$zs.device) " in *" $1 "*) echo $zs; return ;; esac; done; }
zname() { zn=$(echo "$1" | tr -c 'a-zA-Z0-9\n' _); [ ${#zn} -le 11 ] || zn=k$(printf %s "$1" | md5sum | cut -c1-8); echo $zn; }
zoned() {
	z=$(zone "$1")
	[ -n "$z" ] || { z=kubendt_$(echo "$1" | tr -c 'a-zA-Z0-9\n' _); uci set firewall.$z=zone; uci set firewall.$z.name=$(zname "$1"); uci add_list firewall.$z.device="$1"
		uci set firewall.$z.input=ACCEPT; uci set firewall.$z.output=ACCEPT; uci set firewall.$z.forward=ACCEPT; fchanged=1; }
	zn=$(uci -q get firewall.$z.name)
}
unzone() {
	z=$(zone "$1"); case "$z" in kubendt_*) ;; *) return 0 ;; esac
	[ "$(uci -q get firewall.$z.masq)" = 1 ] || [ "$(uci -q get firewall.$z.masq6)" = 1 ] && return 0
	uci -X -q show firewall | grep -q "\.src='$(uci -q get firewall.$z.name)'$" && return 0
	gone=$(uci -q get firewall.$z.name); uci delete firewall.$z; fchanged=1
}
fapply() {
	[ -z "$fchanged" ] || { uci commit firewall && /etc/init.d/firewall reload >/dev/null 2>&1; } || return 1
	[ -z "$fchanged" ] || conntrack -F >/dev/null 2>&1
	for g in $gone; do for ch in $(nft list chains inet 2>/dev/null | sed -n "s/^[[:space:]]*chain \([a-z_]*_$g\) {$/\1/p"); do nft delete chain inet fw4 $ch 2>/dev/null; done; done; return 0
}
`

func uciFirewall(body string) [][]string {
	return [][]string{{"sh", "-c", uciFirewallLib + body}}
}

func uciMasq(v6 bool) (option, family string) {
	if v6 {
		return "masq6", "ipv6"
	}
	return "masq", "ipv4"
}

// EnableSNAT sets the zone of the interface to masquerade what leaves by it,
// one family at a time, and checks the firewall took it.
func (OpenWrtRouterDriver) EnableSNAT(iface string, v6 bool) [][]string {
	option, family := uciMasq(v6)
	return uciFirewall("i=" + iface + "; o=" + option + "\n" + uciNoInterface +
		`zoned "$i"; [ "$(uci -q get firewall.$z.$o)" = 1 ] || { uci set firewall.$z.$o=1; fchanged=1; }; fapply` + "\n" +
		`nft list chain inet fw4 srcnat_$zn 2>/dev/null | grep -q "nfproto ` + family + ` masquerade" || { echo "the firewall did not take the masquerade on $i"; exit 1; }`)
}

// DisableSNAT is nothing to do when the interface does not masquerade.
func (OpenWrtRouterDriver) DisableSNAT(iface string, v6 bool) [][]string {
	option, _ := uciMasq(v6)
	return uciFirewall("i=" + iface + "; o=" + option + "\n" +
		`z=$(zone "$i"); [ -n "$z" ] || exit 0` + "\n" +
		`[ -z "$(uci -q get firewall.$z.$o)" ] || { uci delete firewall.$z.$o; fchanged=1; }; unzone "$i"; fapply`)
}

// uciRedirect is the section of a port forward, one for an interface, a
// protocol, a port and a family, as the history keys it.
func uciRedirect(iface string, externalPort int, protocol string, v6 bool) string {
	family := "4"
	if v6 {
		family = "6"
	}
	name := "kubendt_dnat_" + iface + "_" + protocol + "_" + strconv.Itoa(externalPort) + "_" + family
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' {
			return r
		}
		return '_'
	}, name)
}

// uciNATIn masquerades, on their way in, the connections a port forward on the
// pod's own interface took, so the server behind answers through the router
// and not through its own pod interface. A rule of nftables the firewall
// includes, there while a forward on that interface is.
const uciNATIn = `natin() {
	f=/etc/kubendt-nat-in.nft; s=firewall.kubendt_nat_in; zi=$(uci -q get firewall.$(zone ` + actions.ProtectedInterface + `).name)
	if [ -n "$zi" ] && uci -X -q show firewall | grep -q "\.src='$zi'$"; then
		[ -n "$(uci -q get $s)" ] && return 0
		echo 'iifname "` + actions.ProtectedInterface + `" ct status dnat masquerade comment "kubendt-forwarded-in"' > $f
		uci set $s=include; uci set $s.type=nftables; uci set $s.path=$f; uci set $s.position=chain-prepend; uci set $s.chain=srcnat; fchanged=1
	else
		[ -z "$(uci -q get $s)" ] || { uci delete $s; rm -f $f; fchanged=1; }
	fi
}
`

// EnableDNAT is a redirect from the zone of the interface. Sent again with
// another destination it is rewritten, where the Linux router adds a rule.
func (OpenWrtRouterDriver) EnableDNAT(iface string, externalPort int, internalIP string, internalPort int, protocol string, v6 bool) [][]string {
	family := "ipv4"
	if v6 {
		family = "ipv6"
	}
	if ip := net.ParseIP(internalIP); ip != nil {
		internalIP = ip.String()
	}
	port, to := strconv.Itoa(externalPort), strconv.Itoa(internalPort)
	return uciFirewall(uciNATIn + "i=" + iface + "; r=" + uciRedirect(iface, externalPort, protocol, v6) + "\n" + uciNoInterface +
		`zoned "$i"; want="DNAT $zn ` + family + " " + protocol + " " + port + " " + internalIP + " " + to + `"` + "\n" +
		`have="$(uci -q get firewall.$r.target) $(uci -q get firewall.$r.src) $(uci -q get firewall.$r.family) $(uci -q get firewall.$r.proto) $(uci -q get firewall.$r.src_dport) $(uci -q get firewall.$r.dest_ip) $(uci -q get firewall.$r.dest_port)"` + "\n" +
		`[ "$have" = "$want" ] || { uci set firewall.$r=redirect; uci set firewall.$r.name="$i ` + protocol + " " + port + `"; uci set firewall.$r.target=DNAT; uci set firewall.$r.src=$zn; uci set firewall.$r.family=` + family + "\n" +
		`	uci set firewall.$r.proto=` + protocol + `; uci set firewall.$r.src_dport=` + port + `; uci set firewall.$r.dest_ip=` + internalIP + `; uci set firewall.$r.dest_port=` + to + `; uci set firewall.$r.reflection=0; fchanged=1; }` + "\n" +
		`natin; fapply; nft list chain inet fw4 dstnat_$zn 2>/dev/null | grep -q "nfproto ` + family + " " + protocol + " dport " + port + ` .*dnat" || { echo "the firewall did not take the port forward on $i"; exit 1; }`)
}

func (OpenWrtRouterDriver) DisableDNAT(iface string, externalPort int, _ string, _ int, protocol string, v6 bool) [][]string {
	return uciFirewall(uciNATIn + "i=" + iface + "; r=" + uciRedirect(iface, externalPort, protocol, v6) + "\n" +
		`[ -z "$(uci -q get firewall.$r)" ] || { uci delete firewall.$r; fchanged=1; }; unzone "$i"; natin; fapply`)
}

// uciForgetNAT takes what the firewall holds of a device that went and of
// the subinterfaces that went with it: the zones made for them and their
// redirects. Left there they would be on a link of that name made later.
func uciForgetNAT(dev string) [][]string {
	return uciFirewall("i=" + dev + `; for z in $(uci -X -q show firewall | sed -n "s/^firewall\.\(kubendt_[^.=]*\)=zone$/\1/p"); do` + "\n" +
		`	case " $(uci -q get firewall.$z.device) " in *" $i "*|*" $i."*) ;; *) continue ;; esac; zn=$(uci -q get firewall.$z.name)` + "\n" +
		`	for r in $(uci -X -q show firewall | sed -n "s/^firewall\.\([^.=]*\)\.src='$zn'$/\1/p"); do uci delete firewall.$r; done; uci delete firewall.$z; gone="$gone $zn"; fchanged=1` + "\n" +
		`done; fapply`)
}

var uciShowFirewall = []string{"uci", "-X", "-q", "show", "firewall"}

// uciSections reads `uci show` into its sections, each with its type and its
// options, a list's values in order.
func uciSections(out string) (order []string, types map[string]string, options map[string]map[string][]string) {
	types, options = map[string]string{}, map[string]map[string][]string{}
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		parts := strings.Split(key, ".")
		if !ok || len(parts) < 2 {
			continue
		}
		section := parts[1]
		if len(parts) == 2 {
			order = append(order, section)
			types[section] = value
			options[section] = map[string][]string{}
			continue
		}
		if options[section] == nil {
			continue
		}
		var values []string
		for _, v := range strings.Split(value, "' '") {
			values = append(values, strings.Trim(v, "'"))
		}
		options[section][parts[2]] = values
	}
	return order, types, options
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

// NATRules lists what the firewall's configuration translates: an interface
// that masquerades, by family, and the port forwards.
func (OpenWrtRouterDriver) NATRules(namespace, pod string) (capabilities.Rows, error) {
	out, err := executor.ExecAndGetNetns(namespace, pod, uciShowFirewall)
	if err != nil {
		return nil, err
	}
	return uciNATRules(string(out)), nil
}

func uciNATRules(out string) capabilities.Rows {
	order, types, options := uciSections(out)
	devices := map[string]string{}
	rows := capabilities.Rows{}
	for _, s := range order {
		if types[s] != "zone" {
			continue
		}
		o := options[s]
		devs := strings.Join(o["device"], ", ")
		devices[first(o["name"])] = devs
		for _, f := range []struct{ option, family string }{{"masq", "4"}, {"masq6", "6"}} {
			if first(o[f.option]) == "1" {
				rows = append(rows, map[string]string{"family": f.family, "chain": "source", "rule": "out " + devs + ", masquerade"})
			}
		}
	}
	for _, s := range order {
		o := options[s]
		if types[s] != "redirect" || first(o["target"]) != "DNAT" {
			continue
		}
		family := "4"
		if first(o["family"]) == "ipv6" {
			family = "6"
		}
		rows = append(rows, map[string]string{"family": family, "chain": "destination",
			"rule": fmt.Sprintf("in %s, %s port %s, to %s", devices[first(o["src"])], first(o["proto"]), first(o["src_dport"]), net.JoinHostPort(first(o["dest_ip"]), first(o["dest_port"])))})
	}
	return rows
}

// GetSNATInterfaces is every interface of a zone that masquerades IPv4, for
// the namespace's summary.
func (OpenWrtRouterDriver) GetSNATInterfaces(namespace, pod string) ([]string, error) {
	out, err := executor.ExecAndGetNetns(namespace, pod, uciShowFirewall)
	if err != nil {
		return nil, err
	}
	return uciSNATInterfaces(string(out)), nil
}

func uciSNATInterfaces(out string) []string {
	order, types, options := uciSections(out)
	var devs []string
	for _, s := range order {
		if types[s] == "zone" && first(options[s]["masq"]) == "1" {
			devs = append(devs, options[s]["device"]...)
		}
	}
	return devs
}
