package capabilities

import (
	"fmt"
	"strings"

	"kubendt/actions"
	"kubendt/types"
)

// DHCPClientCapable is a node that asks a DHCP server for the address of an
// interface and takes what comes with it: the gateway becomes its default
// route and the resolvers its own. The client stays and renews the lease.
type DHCPClientCapable interface {
	DHCPClientEnable(iface, hostname string) [][]string
	DHCPClientDisable(iface string) [][]string
}

func init() {
	actions.Register[DHCPClientCapable](
		actions.Capability{ID: "DHCPClientCapable", Family: actions.FamilyInterfaces, Label: "DHCP client", Description: "A node that takes the address of an interface from a DHCP server, with the gateway and the resolvers the server names, and renews it while it runs."},
		actions.Action[DHCPClientCapable]{Type: "dhcp_client_enable", Label: "Enable", Params: actions.P(actions.Iface, actions.Hostname.Optional()), State: "dhcp_client", Key: keyIface,
			Run: func(c DHCPClientCapable, a types.ActionEntry) ([][]string, error) {
				if a.Hostname != "" && !hostLabelRe.MatchString(a.Hostname) {
					return nil, fmt.Errorf("%s: hostname is the name the node asks with, letters, digits and hyphens, got %q", a.Type, a.Hostname)
				}
				return c.DHCPClientEnable(a.Iface, strings.ToLower(a.Hostname)), nil
			}},
		actions.Action[DHCPClientCapable]{Type: "dhcp_client_disable", Label: "Disable", Params: actions.P(actions.Iface), State: "dhcp_client", Key: keyIface, Clears: true,
			Run: func(c DHCPClientCapable, a types.ActionEntry) ([][]string, error) {
				return c.DHCPClientDisable(a.Iface), nil
			}},
	)
}

// DHCPClientBase is the client of a Linux node, BusyBox's udhcpc, which runs
// in the toolbox when the image has none. Its files are named after it, which
// is also what sends every command of the client to the same container.
type DHCPClientBase struct{}

const dhcpClientFiles = "/tmp/kubendt-udhcpc"

// dhcpClientScript is what udhcpc runs at each event of a lease. A lease
// brings the address, the default route, in the place of the pod's own,
// which is kept for when the client stops, and the resolver, written into
// the file as set_dns does since the kubelet's mount cannot be replaced. A
// renewal leaves a resolver somebody set since the lease, a VPN's for one.
const dhcpClientScript = `#!/bin/sh
f=` + dhcpClientFiles + `-$interface
case "$1" in
deconfig)
	ip link set "$interface" up
	ip -4 addr flush dev "$interface"
	rm -f $f.lease
	;;
bound|renew)
	for a in $(ip -4 -o addr show dev "$interface" | awk '{print $4}'); do
		[ "$a" = "$ip/$mask" ] || ip -4 addr del "$a" dev "$interface"
	done
	ip -4 addr replace "$ip/$mask" dev "$interface"
	gw=${router%% *}
	if [ -n "$gw" ]; then
		[ -f $f.route ] || ip -4 route show default | grep -v " dev $interface" > $f.route
		ip -4 route replace default via "$gw" dev "$interface"
	fi
	if [ -n "$dns" ]; then
		[ -f ` + resolvBackup + ` ] || cp /etc/resolv.conf ` + resolvBackup + `
		{ for s in $dns; do echo "nameserver $s"; done; [ -z "$domain" ] || echo "search $domain"; } > $f.dns.new
		if [ "$1" = bound ] || [ ! -f $f.dns ] || cmp -s $f.dns /etc/resolv.conf; then cat $f.dns.new > /etc/resolv.conf; fi
		mv $f.dns.new $f.dns
	fi
	printf 'address=%s\ngateway=%s\ndns=%s\ndomain=%s\nserver=%s\nlease=%s\n' "$ip/$mask" "$gw" "$(echo $dns | tr ' ' ,)" "$domain" "$serverid" "$lease" > $f.lease
	;;
esac
`

// dhcpClientStop ends the client of $i, which gives its address back as it
// goes, and waits for it.
const dhcpClientStop = `if [ -f $f.pid ]; then p=$(cat $f.pid); kill "$p" 2>/dev/null; n=0; while kill -0 "$p" 2>/dev/null && [ $n -lt 25 ]; do sleep 0.2; n=$((n+1)); done; fi; rm -f $f.pid $f.lease; `

// DHCPClientEnable starts a client on the interface, in the place of one that
// was there. It waits for a first answer and says what it got; with none the
// client stays and keeps asking, so a server that comes up later is heard.
func (DHCPClientBase) DHCPClientEnable(iface, hostname string) [][]string {
	return [][]string{{"sh", "-c", "i=" + iface + "; h=" + hostname + "; f=" + dhcpClientFiles + "-$i; s=" + dhcpClientFiles + ".sh\n" +
		`ip link show "$i" >/dev/null 2>&1 || { echo "$i is not an interface of the node"; exit 1; }` + "\n" +
		"cat > $s <<'KUBENDT'\n" + dhcpClientScript + "KUBENDT\n" +
		"chmod +x $s; " + dhcpClientStop + "\n" +
		`udhcpc -i "$i" -s $s -p $f.pid -x "hostname:${h:-$(hostname)}" -t 4 -T 2 -A 10 -b -R >/dev/null 2>&1 || { echo "the DHCP client did not start on $i"; exit 1; }` + "\n" +
		`if [ -f $f.lease ]; then echo "$i: $(sed -n 's/^address=//p' $f.lease) from $(sed -n 's/^server=//p' $f.lease)"; else echo "$i: no answer yet, still asking"; fi`}}
}

// dhcpClientUndo takes back what the lease of $i brought: the address, the
// default route, with the pod's own put back, and the resolver while it is
// still the one the lease wrote.
const dhcpClientUndo = `ip -4 addr flush dev "$i" 2>/dev/null; ` +
	`if [ -f $f.route ]; then while read -r line; do [ -z "$line" ] || ip -4 route replace $line; done < $f.route; fi; ` +
	`if [ -f $f.dns ] && cmp -s $f.dns /etc/resolv.conf && [ -f ` + resolvBackup + ` ]; then cat ` + resolvBackup + ` > /etc/resolv.conf; fi; ` +
	`rm -f $f.route $f.dns`

// DHCPClientDisable stops the client and takes back what its lease brought.
func (DHCPClientBase) DHCPClientDisable(iface string) [][]string {
	return [][]string{{"sh", "-c", "i=" + iface + "; f=" + dhcpClientFiles + "-$i; " + dhcpClientStop + dhcpClientUndo}}
}

// ReleaseInterface is for an interface that went with its client on it, by
// its link or by an action: the client would stay asking on nothing, and
// the node without the default route and the resolver it had before.
func (DHCPClientBase) ReleaseInterface(iface string) [][]string {
	return [][]string{{"sh", "-c", "i=" + iface + "; f=" + dhcpClientFiles + "-$i; [ -f $f.pid ] || exit 0; " + dhcpClientStop + dhcpClientUndo}}
}

// dhcpClientRead prints a line per client: its interface, whether it runs,
// and what its lease brought.
var dhcpClientRead = []string{"sh", "-c", `for p in ` + dhcpClientFiles + `-*.pid; do [ -f "$p" ] || continue; f=${p%.pid}; i=${f#` + dhcpClientFiles + `-}; ` +
	`kill -0 "$(cat $p)" 2>/dev/null || continue; ` +
	`v() { sed -n "s/^$1=//p" $f.lease 2>/dev/null; }; ` +
	`echo "$i|$(v address)|$(v gateway)|$(v dns)|$(v domain)|$(v server)|$(v lease)"; done`}

// DHCPClient lists the interfaces under a client, bound with what the lease
// brought or still asking.
func (DHCPClientBase) DHCPClient(namespace, pod string) (Rows, error) {
	out, err := netnsReader(namespace, pod)(dhcpClientRead)
	if err != nil {
		return nil, err
	}
	return parseDHCPClient(string(out)), nil
}

func parseDHCPClient(out string) Rows {
	rows := Rows{}
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "|")
		if len(f) != 7 {
			continue
		}
		state := "bound"
		if f[1] == "" {
			state = "asking"
		}
		rows = append(rows, map[string]string{"interface": f[0], "state": state, "address": f[1], "gateway": f[2], "dns": strings.ReplaceAll(f[3], ",", ", "), "domain": f[4], "server": f[5], "lease": f[6]})
	}
	return rows
}
