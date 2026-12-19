package openwrt

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/executor"
)

// WireGuard on OpenWrt is netifd's: an interface section with the protocol
// and a section for each peer, in /etc/config/network. netifd reads the
// peers when it brings the interface up and makes the device anew to do it,
// which would cut every tunnel for one peer more, so a peer is written to
// the configuration and set on the running interface too.

var _ capabilities.WireGuardCapable = (*OpenWrtRouterDriver)(nil)
var _ capabilities.WireGuardInspector = (*OpenWrtRouterDriver)(nil)

const uciNoWireGuard = `command -v wg >/dev/null || { echo "this image has no WireGuard tools, wireguard-tools in OpenWrt's packages"; exit 1; }` + "\n"

// WGAddInterface keeps the key the interface has when none is given, so a
// second send does not change it. The tunnel's packets carry 80 bytes more
// than what they hold, so its MTU is the smallest of the node's links less
// that, where WireGuard would take 1420 for links of 1500.
func (OpenWrtRouterDriver) WGAddInterface(w capabilities.WGInterface) [][]string {
	key := `k=$(uci -q get network.$i.private_key); [ -n "$k" ] || k=$(wg genkey)`
	if w.PrivateKey != "" {
		key = "k='" + w.PrivateKey + "'"
	}
	port := "uci -q delete network.$i.listen_port"
	if w.ListenPort > 0 {
		port = "uci set network.$i.listen_port=" + strconv.Itoa(w.ListenPort)
	}
	addr, shown := "", ""
	if w.CIDR != "" {
		a, _ := uciAddress(w.CIDR)
		addr = `lists $i addresses "` + a + `" || wgaddr $i add "` + a + `"` + "\n"
		shown = ` && shows "$i" "` + a + `"`
	}
	return uciScript("i=" + w.Iface + "\n" + uciNoWireGuard +
		`p=$(uci -q get network.$i.proto)` + "\n" +
		`[ -z "$(uci -q get network.$i)" ] || [ "$p" = wireguard ] || { echo "$i is in the node's configuration already, and is not a WireGuard interface"; exit 1; }` + "\n" +
		`[ ! -d "/sys/class/net/$i" ] || [ "$p" = wireguard ] || { echo "$i is there already, and is not the configuration's"; exit 1; }` + "\n" +
		key + "\n" +
		`m=$(cat /sys/class/net/eth*/mtu | sort -n | head -1)` + "\n" +
		`uci set network.$i=interface; uci set network.$i.proto=wireguard; uci set network.$i.private_key="$k"; uci set network.$i.mtu=$((m - 80)); ` + port + "\n" +
		addr +
		`uci commit network && /etc/init.d/network reload` + "\n" +
		`wgup "$i"` + shown + ` || { echo "$i did not come up: $(ip link add dev kubendtwg type wireguard 2>&1 && ip link del dev kubendtwg)"; exit 1; }` + "\n" +
		`echo "$i: public key $(wg show "$i" public-key)"`)
}

// WGRemoveInterface takes the interface with its peers, and what FRR and
// the firewall held of it.
func (d OpenWrtRouterDriver) WGRemoveInterface(iface string) [][]string {
	return append(uciScript("i="+iface+"\n"+
		`[ "$(uci -q get network.$i.proto)" = wireguard ] || exit 0`+"\n"+
		`for s in $(uci -q show network | sed -n "s/^network\.\([^.=]*\)=wireguard_$i$/\1/p"); do uci delete network.$s; done; uci delete network.$i`+"\n"+
		`uci commit network && /etc/init.d/network reload`+"\n"+
		`n=0; while [ -d "/sys/class/net/$i" ]; do n=$((n+1)); [ $n -gt 50 ] && { echo "$i is still there"; exit 1; }; nap; done`),
		append(d.FRRRouterDriver.ReleaseInterface(iface), uciForgetNAT(iface)...)...)
}

// uciWGPeer is the section of a peer, named after its interface and its key.
func uciWGPeer(iface, publicKey string) string {
	sum := sha256.Sum256([]byte(publicKey))
	return "kubendt_" + iface + "_" + hex.EncodeToString(sum[:4])
}

const uciWGInterface = `[ "$(uci -q get network.$i.proto)" = wireguard ] || { echo "$i is not a WireGuard interface of the node, wg_add_interface makes one"; exit 1; }` + "\n" +
	`wgup "$i" || { echo "$i is not up"; exit 1; }` + "\n"

// uciWGUnroute takes the routes of the networks a peer had and has no more.
const uciWGUnroute = `for o in $old; do case " $new " in *" $o "*) ;; *) ip route del "$o" dev "$i" 2>/dev/null ;; esac; done` + "\n"

// WGAddPeer writes the peer whole, in the configuration and on the running
// interface, with a route for each of its networks unless it says not.
func (OpenWrtRouterDriver) WGAddPeer(p capabilities.WGPeer) [][]string {
	set := func(option, value string) string { return "uci set network.$s." + option + "=" + value + "\n" }
	body := "i=" + p.Iface + "; s=" + uciWGPeer(p.Iface, p.PublicKey) + "; k='" + p.PublicKey + "'; new='" + strings.Join(p.AllowedIPs, " ") + "'\n" + uciNoWireGuard + uciWGInterface +
		`old=$(uci -q get network.$s.allowed_ips); [ "$(uci -q get network.$s.route_allowed_ips)" = 1 ] || old=` + "\n" +
		`uci -q delete network.$s; uci set network.$s=wireguard_$i` + "\n" + set("public_key", `"$k"`)
	live := `wg set "$i" peer "$k" allowed-ips ` + strings.Join(p.AllowedIPs, ",")
	if p.Name != "" {
		body += set("description", p.Name)
	}
	for _, n := range p.AllowedIPs {
		body += "uci add_list network.$s.allowed_ips=" + n + "\n"
	}
	route := "0"
	if !p.NoRoute {
		route = "1"
	}
	body += set("route_allowed_ips", route)
	if p.EndpointHost != "" {
		body += set("endpoint_host", p.EndpointHost) + set("endpoint_port", strconv.Itoa(p.EndpointPort))
		endpoint := p.EndpointHost + ":" + strconv.Itoa(p.EndpointPort)
		if capabilities.IsIPv6(p.EndpointHost) {
			endpoint = "[" + p.EndpointHost + "]:" + strconv.Itoa(p.EndpointPort)
		}
		live += " endpoint " + endpoint
	}
	body += set("persistent_keepalive", strconv.Itoa(p.Keepalive))
	live += " persistent-keepalive " + strconv.Itoa(p.Keepalive)
	if p.PresharedKey != "" {
		body += set("preshared_key", "'"+p.PresharedKey+"'")
		live = "echo '" + p.PresharedKey + "' | " + live + " preshared-key /dev/stdin"
	} else {
		live += " preshared-key /dev/null"
	}
	body += "uci commit network\n" + live + ` || { echo "$i did not take the peer"; exit 1; }` + "\n" + uciWGUnroute
	if !p.NoRoute {
		body += `for n in $new; do ip route replace "$n" dev "$i" || { echo "no route to $n through $i"; exit 1; }; done` + "\n"
	}
	return uciScript(body + `wg show "$i" peers | grep -qF "$k" || { echo "$i does not list the peer"; exit 1; }`)
}

// WGRemovePeer is nothing to do when the interface does not know the peer.
func (OpenWrtRouterDriver) WGRemovePeer(iface, publicKey string) [][]string {
	return uciScript("i=" + iface + "; s=" + uciWGPeer(iface, publicKey) + "; k='" + publicKey + "'; new=\n" +
		`[ "$(uci -q get network.$i.proto)" = wireguard ] || exit 0` + "\n" +
		`old=$(uci -q get network.$s.allowed_ips); [ "$(uci -q get network.$s.route_allowed_ips)" = 1 ] || old=` + "\n" +
		`uci -q delete network.$s && uci commit network; wg set "$i" peer "$k" remove 2>/dev/null` + "\n" + uciWGUnroute + "true")
}

var uciWGShow = []string{"sh", "-c", "wg show all dump 2>/dev/null; echo ---; date +%s; uci -q show network"}

// uciWGRows reads the running interfaces, the node's clock and the names
// the configuration gives the peers.
func uciWGRows(namespace, pod string) (interfaces, peers capabilities.Rows, err error) {
	out, err := executor.ExecAndGetNetns(namespace, pod, uciWGShow)
	if err != nil {
		return nil, nil, fmt.Errorf("the WireGuard interfaces could not be read: %s", strings.TrimSpace(string(out)))
	}
	interfaces, peers = uciWGParse(string(out))
	return interfaces, peers, nil
}

func uciWGParse(out string) (interfaces, peers capabilities.Rows) {
	dump, rest, _ := strings.Cut(out, "---\n")
	clock, config, _ := strings.Cut(rest, "\n")
	now, _ := strconv.ParseInt(strings.TrimSpace(clock), 10, 64)
	names := map[string]string{}
	order, _, options := uciSections(config)
	for _, s := range order {
		if key := first(options[s]["public_key"]); key != "" {
			names[key] = first(options[s]["description"])
		}
	}
	return capabilities.WGRows(dump, now, names)
}

func (OpenWrtRouterDriver) WGInterfaces(namespace, pod string) (capabilities.Rows, error) {
	interfaces, _, err := uciWGRows(namespace, pod)
	return interfaces, err
}

func (OpenWrtRouterDriver) WGPeers(namespace, pod string) (capabilities.Rows, error) {
	_, peers, err := uciWGRows(namespace, pod)
	return peers, err
}
