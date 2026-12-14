package drivers

import (
	"net"
	"strconv"
	"strings"

	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
)

// What OpenWrt's own configuration holds of the node: the link interfaces
// with their addresses, the VLAN subinterfaces and the bridges with their
// ports, as sections of /etc/config/network that netifd applies. A device
// belongs to one owner: netifd clears what it finds on a device it starts to
// use, addresses and a place in a bridge alike, so an interface is taken in
// with what the kernel holds on it before anything else names it. What was
// made with ip stays the kernel's, a loopback or a bridge made by hand, and
// so does the port of a bridge: what is set on those goes the Linux way.

var _ capabilities.SubinterfaceCapable = (*OpenWrtRouterDriver)(nil)
var _ capabilities.SwitchCapable = (*OpenWrtRouterDriver)(nil)
var _ drivers_meta.LinkAdopter = (*OpenWrtRouterDriver)(nil)
var _ drivers_meta.InterfaceReleaser = (*OpenWrtRouterDriver)(nil)

// uciLib is the shell every UCI action starts with.
//
//	sec DEV      the interface section of network that names the device, if any
//	bsec BR      the device section of a bridge of the configuration, if any
//	bof PORT     the device section of the bridge that lists the port, if any
//	named DEV    a free section name for it
//	held DEV F   the addresses of family F somebody set on it in the kernel
//	ofkernel DEV not netifd's to take: a dummy or a macvlan, a bridge the
//	             configuration does not have, the port of a bridge
//	iswg DEV     a WireGuard interface, whose section is named after it
//	wgup DEV     wait for it to be there and up: netifd makes the device,
//	             then sets it up, and a route through it wants it up
//	wgaddr DEV add|del A  its addresses, both families in one option: netifd
//	             misses an address added to a list of them
//	lists S L A  whether list L of section S holds A
//	adopt DEV    its section in $s, made if missing, with what the kernel holds
//	keep DEV     adopt, for a device that has a section or holds an address
//	join D PORT  the port into the bridge of device section D, out of its own
//	             section and of any other bridge
//	apply        commit and reload, when something changed
//	shows DEV A  wait for the kernel to hold the address
//	nap          a tenth of a second
const uciLib = uciNap + `sec() { uci -q show network | sed -n "s/^network\.\([^.=]*\)\.device='$1'$/\1/p" | head -1; }
bsec() { for ds in $(uci -q show network | sed -n "s/^network\.\([^.=]*\)\.name='$1'$/\1/p"); do [ "$(uci -q get network.$ds.type)" = bridge ] && { echo $ds; return; }; done; }
bof() { for ds in $(uci -q show network | sed -n "s/^network\.\([^.=]*\)=device$/\1/p"); do lists $ds ports "$1" && { echo $ds; return; }; done; }
named() { sn=$(echo "$1" | tr -c 'a-zA-Z0-9\n' _); while [ -n "$(uci -q get network.$sn)" ]; do sn=${sn}_; done; echo "$sn"; }
held() { ip -$2 -o addr show dev "$1" scope global 2>/dev/null | awk '!/ dynamic / {print $4}'; }
ofkernel() {
	[ -d "/sys/class/net/$1/brport" ] && return 0
	[ -d "/sys/class/net/$1/bridge" ] && [ -z "$(bsec "$1")" ] && return 0
	ip -d link show dev "$1" 2>/dev/null | grep -q -E ' (dummy|macvlan) '
}
iswg() { [ "$(uci -q get network.$1.proto)" = wireguard ]; }
wgup() { n=0; until wg show "$1" >/dev/null 2>&1 && [ $(( $(cat "/sys/class/net/$1/flags") & 1 )) = 1 ]; do n=$((n+1)); [ $n -gt 50 ] && return 1; nap; done; }
wgaddr() {
	wn=; for wa in $(uci -q get network.$1.addresses); do [ "$wa" = "$3" ] || wn="$wn $wa"; done
	[ "$2" = del ] || wn="$wn $3"; uci -q delete network.$1.addresses; [ -z "$wn" ] || uci set network.$1.addresses="${wn# }"
}
lists() { case " $(uci -q get network.$1.$2) " in *" $3 "*) return 0 ;; esac; return 1; }
adopt() {
	s=$(sec "$1")
	[ -n "$s" ] || { s=$(named "$1"); uci set network.$s=interface; uci set network.$s.device="$1"; uci set network.$s.proto=static; changed=1; }
	for kf in 4 6; do
		[ $kf = 4 ] && kl=ipaddr || kl=ip6addr
		for ka in $(held "$1" $kf); do lists $s $kl "$ka" || { uci add_list network.$s.$kl="$ka"; changed=1; }; done
	done
}
keep() { [ -n "$(sec "$1")" ] || [ -n "$(held "$1" 4)$(held "$1" 6)" ] || return 0; adopt "$1"; }
join() {
	lists $1 ports "$2" && return 0
	jo=$(bof "$2"); [ -z "$jo" ] || uci del_list network.$jo.ports="$2"
	js=$(sec "$2"); [ -z "$js" ] || uci delete network.$js
	uci add_list network.$1.ports="$2"; changed=1
}
apply() { [ -z "$changed" ] || { uci commit network && /etc/init.d/network reload; }; }
shows() { n=0; until ip -o addr show dev "$1" 2>/dev/null | grep -q " $2 "; do n=$((n+1)); [ $n -gt 50 ] && return 1; nap; done; }
`

// OpenWrt's sleep takes whole seconds, its script language waits less.
const uciNap = `nap() { ucode -l uloop -e 'uloop.init(); uloop.timer(100, () => uloop.end()); uloop.run();' 2>/dev/null || sleep 1; }
`

func uciScript(body string) [][]string {
	return [][]string{{"sh", "-c", uciLib + body}}
}

// uciAddress is an address as netifd and ip both write it, with its prefix
// length, and the list of an interface section that holds its family.
func uciAddress(cidr string) (addr, list string) {
	ip, n, err := net.ParseCIDR(cidr)
	bits := -1
	if err == nil {
		bits, _ = n.Mask.Size()
	} else if ip = net.ParseIP(cidr); ip == nil {
		return cidr, "ipaddr"
	}
	list = "ipaddr"
	if ip.To4() == nil {
		list = "ip6addr"
	}
	if bits < 0 {
		bits = 32
		if list == "ip6addr" {
			bits = 128
		}
	}
	return ip.String() + "/" + strconv.Itoa(bits), list
}

const uciNoInterface = `[ -d "/sys/class/net/$i" ] || { echo "$i is not an interface of the node"; exit 1; }` + "\n"

// SetIP adds the address to the interface's section, where the Linux router
// adds it to the kernel.
func (OpenWrtRouterDriver) SetIP(iface, cidr string) [][]string {
	addr, list := uciAddress(cidr)
	return uciScript("i=" + iface + "; a=" + addr + "; l=" + list + "\n" + uciNoInterface +
		`if ofkernel "$i"; then ip addr replace "$a" dev "$i"; exit; fi` + "\n" +
		`if iswg "$i"; then lists $i addresses "$a" || { wgaddr $i add "$a"; changed=1; }; else adopt "$i"; lists $s $l "$a" || { uci add_list network.$s.$l="$a"; changed=1; }; fi` + "\n" +
		`apply && shows "$i" "$a" || { echo "$a did not come up on $i"; exit 1; }`)
}

// ReplaceIP leaves the section with this address alone, the other family's
// gone too, as the kernel's flush does. Nothing changes when the interface
// carries it already, so a replay does not take the others away. On lo the
// loopback's own address stays.
func (OpenWrtRouterDriver) ReplaceIP(iface, cidr string) [][]string {
	addr, list := uciAddress(cidr)
	return uciScript("i=" + iface + "; a=" + addr + "; l=" + list + "\n" + uciNoInterface +
		`if ofkernel "$i"; then ip -o addr show dev "$i" | grep -q " $a " || { ip addr flush dev "$i"; ip addr add "$a" dev "$i"; }; exit; fi` + "\n" +
		`if iswg "$i"; then ip -o addr show dev "$i" | grep -q " $a " || { uci set network.$i.addresses="$a"; changed=1; }; apply && shows "$i" "$a" || { echo "$a did not come up on $i"; exit 1; }; exit; fi` + "\n" +
		`adopt "$i"` + "\n" +
		`ip -o addr show dev "$i" | grep -q " $a " || { uci -q delete network.$s.ipaddr; uci -q delete network.$s.ip6addr; [ "$i" != lo ] || uci add_list network.$s.ipaddr=127.0.0.1/8; uci add_list network.$s.$l="$a"; changed=1; }` + "\n" +
		`apply && shows "$i" "$a" || { echo "$a did not come up on $i"; exit 1; }`)
}

// RemoveIP takes the address out of the section. One that is not there is
// nothing to do, as on the Linux router.
func (OpenWrtRouterDriver) RemoveIP(iface, cidr string) [][]string {
	addr, list := uciAddress(cidr)
	return uciScript("i=" + iface + "; a=" + addr + "; l=" + list + "\n" +
		`[ -d "/sys/class/net/$i" ] || exit 0` + "\n" +
		`if ofkernel "$i"; then ! ip -o addr show dev "$i" | grep -qF " $a " || ip addr del "$a" dev "$i"; exit; fi` + "\n" +
		`if iswg "$i"; then ! lists $i addresses "$a" || { wgaddr $i del "$a"; changed=1; }; else keep "$i"; s=$(sec "$i"); [ -n "$s" ] || exit 0; ! lists $s $l "$a" || { uci del_list network.$s.$l="$a"; changed=1; }; fi; apply` + "\n" +
		`n=0; while ip -o addr show dev "$i" | grep -qF " $a "; do n=$((n+1)); [ $n -gt 50 ] && { echo "$a is still on $i"; exit 1; }; nap; done`)
}

// AdoptLinks takes in the link interfaces with what the kernel holds on
// them: the address Meshnet set and the ones the link pass added, or none.
// The port of a bridge is the bridge's, and is left where it is.
func (OpenWrtRouterDriver) AdoptLinks(ifaces []string) [][]string {
	return uciScript("for i in " + strings.Join(ifaces, " ") + `; do [ -d "/sys/class/net/$i" ] || continue; ofkernel "$i" || [ -n "$(bof "$i")" ] || adopt "$i"; done; apply`)
}

// AddVLANSubinterface is a section on the dotted name, which netifd makes
// the VLAN device for. The parent is taken in first, with its addresses.
func (d OpenWrtRouterDriver) AddVLANSubinterface(parent string, vlan int, cidr string) [][]string {
	name := capabilities.SubinterfaceName(parent, vlan)
	addr, list := "", "ipaddr"
	if cidr != "" {
		addr, list = uciAddress(cidr)
	}
	return uciScript("p=" + parent + "; i=" + name + "; v=" + strconv.Itoa(vlan) + "; a=" + addr + "; l=" + list + "\n" +
		`[ -d "/sys/class/net/$p" ] || { echo "$p is not an interface of the node"; exit 1; }` + "\n" +
		`if ofkernel "$p"; then ip link show "$i" >/dev/null 2>&1 || ip link add link "$p" name "$i" type vlan id $v || exit 1; ip link set "$i" up; [ -z "$a" ] || ip addr replace "$a" dev "$i"; exit; fi` + "\n" +
		`keep "$p"; s=$(sec "$i")` + "\n" +
		`[ -n "$s" ] || { s=$(named "$i"); uci set network.$s=interface; uci set network.$s.device="$i"; uci set network.$s.proto=static; changed=1; }` + "\n" +
		`[ -z "$a" ] || lists $s $l "$a" || { uci add_list network.$s.$l="$a"; changed=1; }` + "\n" +
		`apply; n=0; until [ -d "/sys/class/net/$i" ]; do n=$((n+1)); [ $n -gt 50 ] && { echo "$i was not made"; exit 1; }; nap; done` + "\n" +
		`[ -z "$a" ] || shows "$i" "$a" || { echo "$a did not come up on $i"; exit 1; }`)
}

// RemoveVLANSubinterface deletes the section and netifd the device with it,
// or the device itself when it was made with ip. FRR lets go of it after.
func (d OpenWrtRouterDriver) RemoveVLANSubinterface(parent string, vlan int) [][]string {
	name := capabilities.SubinterfaceName(parent, vlan)
	return append(uciScript("i="+name+`; s=$(sec "$i"); [ -n "$s" ] || { ip link del "$i"; exit; }`+"\n"+
		`uci delete network.$s; changed=1; apply`+"\n"+
		`n=0; while [ -d "/sys/class/net/$i" ]; do n=$((n+1)); [ $n -gt 50 ] && { echo "$i is still there"; exit 1; }; nap; done`),
		append(d.FRRRouterDriver.ReleaseInterface(name), uciForgetNAT(name)...)...)
}

// ReleaseInterface is for an interface whose link went while the router
// runs: FRR lets go of it, and its section and those of its subinterfaces
// go, or a link of that name made later would take their addresses.
func (d OpenWrtRouterDriver) ReleaseInterface(iface string) [][]string {
	rows := append(d.FRRRouterDriver.ReleaseInterface(iface), uciScript(
		`for s in $(uci -q show network | sed -n "s/^network\.\([^.=]*\)\.device='`+iface+`\(\.[0-9]*\)\{0,1\}'$/\1/p"); do uci delete network.$s; changed=1; done`+"\n"+
			`o=$(bof `+iface+`); [ -z "$o" ] || { uci del_list network.$o.ports=`+iface+`; changed=1; }; apply`)...)
	return append(rows, uciForgetNAT(iface)...)
}

// uciPorts refuses, before anything is written, a port that is not there or
// that carries addresses: a port's own are dead to the bridge, and netifd
// would take them off it. One already in the bridge is left alone.
const uciPorts = `for p in $ports; do [ -d "/sys/class/net/$p" ] || { echo "$p is not an interface of the node"; exit 1; }
	[ -e "/sys/class/net/$b/brif/$p" ] || [ -z "$(held "$p" 4)$(held "$p" 6)" ] || { echo "$p carries $(echo $(held "$p" 4) $(held "$p" 6)): remove them before it joins $b"; exit 1; }; done` + "\n"

const uciJoined = `joined() { [ -d "/sys/class/net/$b" ] || return 1; for jp in $ports; do [ -e "/sys/class/net/$b/brif/$jp" ] || return 1; done; }` + "\n" +
	`n=0; until joined; do n=$((n+1)); [ $n -gt 50 ] && { echo "$b did not come up with its ports"; exit 1; }; nap; done`

// SetupBridge is a bridge device of the configuration with an interface on
// it, static from the start so that an address later changes nothing else
// of it, and made even with no port as ip makes it. Sent again it gains the
// ports.
func (OpenWrtRouterDriver) SetupBridge(bridge string, ifaces []string) [][]string {
	return uciScript("b=" + bridge + `; ports="` + strings.Join(ifaces, " ") + `"; d=$(bsec "$b")` + "\n" +
		`[ -n "$d" ] || [ ! -e "/sys/class/net/$b" ] || { echo "$b is there already and is not a bridge of the node's configuration"; exit 1; }` + "\n" + uciPorts +
		`[ -n "$d" ] || { d=$(named "dev_$b"); uci set network.$d=device; uci set network.$d.name="$b"; uci set network.$d.type=bridge; uci set network.$d.bridge_empty=1` + "\n" +
		`	s=$(named "$b"); uci set network.$s=interface; uci set network.$s.device="$b"; uci set network.$s.proto=static; changed=1; }` + "\n" +
		`for p in $ports; do join $d "$p"; done; apply` + "\n" + uciJoined)
}

// TeardownBridge deletes the bridge with what stood on it, its own section
// and those of its subinterfaces, and gives each port a section of its own
// again, or netifd would leave it down. FRR lets go of the bridge after.
func (d OpenWrtRouterDriver) TeardownBridge(bridge string) [][]string {
	return append(uciScript("b="+bridge+`; d=$(bsec "$b"); [ -n "$d" ] || { ip link set "$b" down; ip link del "$b" type bridge; exit; }`+"\n"+
		`ports=$(uci -q get network.$d.ports)`+"\n"+
		`for s in $(uci -q show network | sed -n "s/^network\.\([^.=]*\)\.device='$b\(\.[0-9]*\)\{0,1\}'$/\1/p"); do uci delete network.$s; done`+"\n"+
		`uci delete network.$d; changed=1; for p in $ports; do [ ! -d "/sys/class/net/$p" ] || adopt "$p"; done; apply`+"\n"+
		`n=0; while [ -d "/sys/class/net/$b" ]; do n=$((n+1)); [ $n -gt 50 ] && { echo "$b is still there"; exit 1; }; nap; done`),
		append(d.FRRRouterDriver.ReleaseInterface(bridge), uciForgetNAT(bridge)...)...)
}

func (OpenWrtRouterDriver) AddInterfaceToBridge(iface, bridge string) [][]string {
	return uciScript("b=" + bridge + `; ports=` + iface + `; d=$(bsec "$b")` + "\n" +
		`[ -n "$d" ] || { [ -d "/sys/class/net/$b/bridge" ] || { echo "$b is not a bridge of the node"; exit 1; }; ip link set "$ports" master "$b"; exit; }` + "\n" + uciPorts +
		`join $d "$ports"; apply` + "\n" + uciJoined)
}

// RemoveInterfaceFromBridge takes the port out and gives it a section of
// its own, as an interface with no address.
func (OpenWrtRouterDriver) RemoveInterfaceFromBridge(iface, bridge string) [][]string {
	return uciScript("b=" + bridge + `; p=` + iface + `; d=$(bsec "$b"); [ -n "$d" ] || { ip link set "$p" nomaster; exit; }` + "\n" +
		`! lists $d ports "$p" || { uci del_list network.$d.ports="$p"; changed=1; [ ! -d "/sys/class/net/$p" ] || adopt "$p"; }; apply` + "\n" +
		`n=0; while [ -e "/sys/class/net/$b/brif/$p" ]; do n=$((n+1)); [ $n -gt 50 ] && { echo "$p is still in $b"; exit 1; }; nap; done`)
}
