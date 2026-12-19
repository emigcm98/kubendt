package openwrt

import (
	"encoding/binary"
	"fmt"
	"net"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/executor"
)

// DHCP and DNS on OpenWrt are dnsmasq's, configured in /etc/config/dhcp. A
// pool is a dhcp section on the interface that holds the subnet, its static
// leases host sections, a given name domain sections. Who the DNS answers is
// the firewall's to say, since dnsmasq serves its pools only where it also
// listens for names: it listens everywhere and two rules let in the
// addresses and networks named. With no server set its port is 0.

var _ capabilities.DHCPServerCapable = (*OpenWrtRouterDriver)(nil)
var _ capabilities.DHCPInspector = (*OpenWrtRouterDriver)(nil)
var _ capabilities.DNSServerCapable = (*OpenWrtRouterDriver)(nil)

// uciDHCPLib is the shell the DHCP and DNS actions start with.
//
//	unpool P N  the pool's section away, with its static leases and its domain
//	asks        the servers upstream away, the names kept
//	hears PORT  wait for dnsmasq to listen on the UDP port
//	dapply      commit and start dnsmasq again, which reads dnsmasq.conf only
//	            then, and wait for it to answer names when it does
//
// A name the node knows is the node's alone: a domain of a pool or a given
// name is not asked upstream for what it lacks, an IPv6 address as a rule,
// which with nobody upstream is refused and fails the whole lookup of a host.
const uciDHCPLib = uciNap + `d='dhcp.@dnsmasq[0]'
unpool() { uci -q delete dhcp.$1; for h in $(uci -q show dhcp | sed -n "s/^dhcp\.\($1_h[0-9]*\)=host$/\1/p"); do uci delete dhcp.$h; done; sed -i "\#^domain=[^,]*,$2\$#d" /etc/dnsmasq.conf; }
asks() { for v in $(uci -q get $d.server); do case "$v" in /*) ;; *) uci del_list $d.server="$v" ;; esac; done; }
hears() { k=0; until netstat -lnu | grep -q ":$1 "; do k=$((k+1)); [ $k -gt 50 ] && return 1; nap; done; }
dapply() {
	kl=$(sed -n 's#^domain=\([^,]*\),.*#local=/\1/#p' /etc/dnsmasq.conf | sort -u); sed -i '\#^local=/#d' /etc/dnsmasq.conf; [ -z "$kl" ] || echo "$kl" >> /etc/dnsmasq.conf
	uci commit dhcp && /etc/init.d/dnsmasq restart >/dev/null 2>&1; [ "$(uci -q get $d.port)" = 0 ] || hears 53
}
`

const uciPoolPrefix = "kubendt_"

// uciPool is the section of a pool, named after its subnet.
func uciPool(subnet string) string {
	return uciPoolPrefix + strings.NewReplacer(".", "_", "/", "_").Replace(subnet)
}

// uciPoolSubnet reads the subnet back from a pool's section.
func uciPoolSubnet(section string) (string, bool) {
	parts := strings.Split(strings.TrimPrefix(section, uciPoolPrefix), "_")
	if !strings.HasPrefix(section, uciPoolPrefix) || len(parts) != 5 {
		return "", false
	}
	subnet := strings.Join(parts[:4], ".") + "/" + parts[4]
	if _, _, err := net.ParseCIDR(subnet); err != nil {
		return "", false
	}
	return subnet, true
}

// DHCPAddPool writes the pool whole on the interface whose first network is
// its subnet, the only one dnsmasq's init serves on an interface. OpenWrt
// counts a range from the network address. A pool that names no gateway or
// no resolver hands out none, where dnsmasq would name itself.
func (OpenWrtRouterDriver) DHCPAddPool(p capabilities.DHCPPool) [][]string {
	s := uciPool(p.Subnet)
	set := func(option, value string) string { return "uci set dhcp.$p." + option + "=" + value + "\n" }
	body := "n=" + p.Subnet + "; p=" + s + "\n" +
		`dev=$(ip -4 -o route show exact "$n" scope link | sed -n 's/.* dev \([^ ]*\).*/\1/p' | head -1)` + "\n" +
		`[ -n "$dev" ] || { echo "no interface of the node is on $n"; exit 1; }` + "\n" +
		`net=$(sec "$dev"); [ -n "$net" ] || { echo "$dev, which is on $n, is not in the node's configuration"; exit 1; }` + "\n" +
		`. /lib/functions/network.sh; network_get_subnet first "$net"; eval "$(ipcalc.sh "$first")"` + "\n" +
		`[ "$NETWORK/$PREFIX" = "$n" ] || { echo "$n is not the first network of $dev, which is $NETWORK/$PREFIX"; exit 1; }` + "\n" +
		`unpool $p $n; uci set dhcp.$p=dhcp` + "\n" +
		set("interface", "$net") + set("force", "1") + set("dhcpv4", "server")
	if p.RangeStart != "" {
		network, _, _ := net.ParseCIDR(p.Subnet)
		base := binary.BigEndian.Uint32(network.To4())
		start := binary.BigEndian.Uint32(net.ParseIP(p.RangeStart).To4())
		end := binary.BigEndian.Uint32(net.ParseIP(p.RangeEnd).To4())
		body += set("start", strconv.FormatUint(uint64(start-base), 10)) + set("limit", strconv.FormatUint(uint64(end-start+1), 10))
	} else {
		body += set("dynamicdhcp", "0")
	}
	if p.Lifetime > 0 {
		body += set("leasetime", strconv.Itoa(p.Lifetime))
	}
	router, resolvers := "3", "6"
	if p.Gateway != "" {
		router += "," + p.Gateway
	}
	if len(p.DNSServers) > 0 {
		resolvers += "," + strings.Join(p.DNSServers, ",")
	}
	body += "uci add_list dhcp.$p.dhcp_option=" + router + "; uci add_list dhcp.$p.dhcp_option=" + resolvers + "\n"
	if p.Domain != "" {
		// UCI has one domain for the whole server: a subnet's own is a line
		// of dnsmasq.conf, which also names its leases under it.
		body += `echo "domain=` + p.Domain + `,$n" >> /etc/dnsmasq.conf` + "\n"
	}
	for i, l := range p.Static {
		h := "dhcp.${p}_h" + strconv.Itoa(i)
		body += "uci set " + h + "=host; uci set " + h + ".name=" + l.Hostname + "; uci set " + h + ".mac=" + l.MAC + "; uci set " + h + ".ip=" + l.Address + "\n"
	}
	return [][]string{{"sh", "-c", uciLib + uciDHCPLib + body +
		`dapply; grep -q "^dhcp-range=set:$net," /var/etc/dnsmasq.conf.* 2>/dev/null && hears 67 || { echo "dnsmasq did not take the pool of $n on $dev"; exit 1; }`}}
}

func (OpenWrtRouterDriver) DHCPRemovePool(subnet string) [][]string {
	return [][]string{{"sh", "-c", uciDHCPLib + "unpool " + uciPool(subnet) + " " + subnet + "; dapply"}}
}

var uciDHCPLeases = []string{"sh", "-c", "uci -q show dhcp; echo; cat /tmp/dhcp.leases 2>/dev/null; date +%s"}

// DHCPLeases reads dnsmasq's lease file, with the node's clock after it.
func (OpenWrtRouterDriver) DHCPLeases(namespace, pod string) (capabilities.Rows, error) {
	out, err := executor.ExecAndGetNetns(namespace, pod, uciDHCPLeases)
	if err != nil {
		return nil, fmt.Errorf("the DHCP leases could not be read: %s", strings.TrimSpace(string(out)))
	}
	return uciDHCPLeaseRows(string(out))
}

// uciDHCPLeaseRows turns the lease file into rows, each under the pool its
// address is of. A lease of a pool that went stays in the file until it runs
// out and is no row.
func uciDHCPLeaseRows(out string) (capabilities.Rows, error) {
	text := strings.TrimSpace(out)
	cut := strings.LastIndex(text, "\n")
	now, err := strconv.ParseInt(strings.TrimSpace(text[cut+1:]), 10, 64)
	if cut < 0 || err != nil {
		return nil, fmt.Errorf("the DHCP leases could not be read: %s", text)
	}
	config, file, _ := strings.Cut(text[:cut], "\n\n")
	order, types, _ := uciSections(config)
	var pools []*net.IPNet
	for _, s := range order {
		if subnet, ok := uciPoolSubnet(s); ok && types[s] == "dhcp" {
			_, n, _ := net.ParseCIDR(subnet)
			pools = append(pools, n)
		}
	}
	rows := capabilities.Rows{}
	for _, line := range strings.Split(file, "\n") {
		f := strings.Fields(line)
		if len(f) < 4 {
			continue
		}
		until, err := strconv.ParseInt(f[0], 10, 64)
		ip := net.ParseIP(f[2]).To4()
		if err != nil || ip == nil {
			continue
		}
		for _, pool := range pools {
			if !pool.Contains(ip) {
				continue
			}
			state, left := "active", until-now
			if left <= 0 {
				state, left = "expired", 0
			}
			rows = append(rows, capabilities.DHCPLeaseRow(f[2], f[1], strings.TrimPrefix(f[3], "*"), pool.String(), state, strconv.FormatInt(left, 10)))
			break
		}
	}
	capabilities.SortDHCPLeases(rows)
	return rows, nil
}

const uciDNSRules = "for r in kubendt_dns_4 kubendt_dns_6 kubendt_dns_rest; do uci -q delete firewall.$r; done\n"

// uciDNSRule is a rule of the firewall for what reaches the DNS port from
// any interface, in a zone or not.
func uciDNSRule(section, name, target string, options ...string) string {
	r := "firewall." + section
	rule := "uci set " + r + "=rule; uci set " + r + ".name='" + name + "'; uci set " + r + ".src='*'; uci set " + r + ".dest_port=53; uci set " + r + ".target=" + target +
		"; uci add_list " + r + ".proto=tcp; uci add_list " + r + ".proto=udp"
	for _, o := range options {
		rule += "; uci " + strings.Replace(o, " ", " "+r+".", 1)
	}
	return rule + "\n"
}

// DNSSetServer writes the server whole. A family is let in when the server
// has an address of it and, with networks named, one of them is of it; the
// rest is refused, so dnsmasq's own answer to connected networks alone goes.
// The names upstream sends back may be of private networks, a lab's own,
// which OpenWrt takes for an attack by default.
func (OpenWrtRouterDriver) DNSSetServer(s capabilities.DNSServer) [][]string {
	body := "uci -q delete $d.port; asks; uci set $d.noresolv=1; uci set $d.rebind_protection=0; uci set $d.localservice=0\n"
	for _, u := range s.Upstream {
		body += "uci add_list $d.server=" + u + "\n"
	}
	body += uciDNSRules
	for _, f := range []struct {
		section, family string
		v6              bool
	}{{"kubendt_dns_4", "ipv4", false}, {"kubendt_dns_6", "ipv6", true}} {
		var options []string
		for _, a := range s.Addresses {
			if capabilities.IsIPv6(a) == f.v6 {
				options = append(options, "add_list dest_ip="+a)
			}
		}
		from := 0
		for _, n := range s.AllowFrom {
			if capabilities.IsIPv6(n) == f.v6 {
				options = append(options, "add_list src_ip="+n)
				from++
			}
		}
		if len(options) == from || len(s.AllowFrom) > 0 && from == 0 {
			continue
		}
		body += uciDNSRule(f.section, "DNS answers", "ACCEPT", append(options, "set family="+f.family)...)
	}
	body += uciDNSRule("kubendt_dns_rest", "DNS for nobody else", "REJECT")
	return [][]string{{"sh", "-c", uciDHCPLib + body +
		`uci commit firewall && /etc/init.d/firewall reload >/dev/null 2>&1; dapply || { echo "dnsmasq does not answer names"; exit 1; }`}}
}

func (OpenWrtRouterDriver) DNSRemoveServer() [][]string {
	return [][]string{{"sh", "-c", uciDHCPLib + "uci set $d.port=0; asks\n" + uciDNSRules +
		"uci commit firewall && /etc/init.d/firewall reload >/dev/null 2>&1; dapply"}}
}

// uciDNSName is the start of the sections of a given name, one for each of
// its addresses. A dot is one underscore and a hyphen two, so no two names
// share it.
func uciDNSName(name string) string {
	return "kubendt_n_" + strings.NewReplacer(".", "_", "-", "__").Replace(name) + "_"
}

func uciForgetName(name string) string {
	return "uci -q del_list $d.server=/" + name + "/\n" + `for s in $(uci -q show dhcp | sed -n "s/^dhcp\.\(` + uciDNSName(name) + `[0-9]*\)=domain$/\1/p"); do uci delete dhcp.$s; done` + "\n"
}

// DNSAddHost writes the name with all its addresses, the ones it had gone,
// and as a name nobody upstream is asked about.
func (OpenWrtRouterDriver) DNSAddHost(name string, addresses []string) [][]string {
	body := uciForgetName(name) + "uci add_list $d.server=/" + name + "/\n"
	for i, a := range addresses {
		s := "dhcp." + uciDNSName(name) + strconv.Itoa(i)
		body += "uci set " + s + "=domain; uci set " + s + ".name=" + name + "; uci set " + s + ".ip=" + a + "\n"
	}
	return [][]string{{"sh", "-c", uciDHCPLib + body + "dapply"}}
}

func (OpenWrtRouterDriver) DNSRemoveHost(name string) [][]string {
	return [][]string{{"sh", "-c", uciDHCPLib + uciForgetName(name) + "dapply"}}
}
