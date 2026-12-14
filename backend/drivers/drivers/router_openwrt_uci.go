package drivers

import (
	"net"
	"strconv"
	"strings"

	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
)

// What OpenWrt's own configuration holds of the node: the link interfaces
// with their addresses and the VLAN subinterfaces, as sections of
// /etc/config/network that netifd applies. A device belongs to one owner:
// netifd clears what it finds on a device it starts to use, addresses and a
// place in a bridge alike, so an interface is taken in with what the kernel
// holds on it before anything else names it. Bridges and loopbacks made with
// ip stay the kernel's, and what is set on them goes the Linux way.

var _ capabilities.SubinterfaceCapable = (*OpenWrtRouterDriver)(nil)
var _ drivers_meta.LinkAdopter = (*OpenWrtRouterDriver)(nil)
var _ drivers_meta.InterfaceReleaser = (*OpenWrtRouterDriver)(nil)

// uciLib is the shell every UCI action starts with.
//
//	sec DEV      the section of network that names the device, if any
//	named DEV    a free section name for it
//	held DEV F   the addresses of family F somebody set on it in the kernel
//	ofkernel DEV a bridge, a dummy or a macvlan made with ip, not netifd's
//	lists S L A  whether list L of section S holds A
//	adopt DEV    its section in $s, made if missing, with what the kernel holds
//	keep DEV     adopt, for a device that has a section or holds an address
//	apply        commit and reload, when something changed
//	shows DEV A  wait for the kernel to hold the address
const uciLib = `sec() { uci -q show network | sed -n "s/^network\.\([^.=]*\)\.device='$1'$/\1/p" | head -1; }
named() { sn=$(echo "$1" | tr -c 'a-zA-Z0-9\n' _); while [ -n "$(uci -q get network.$sn)" ]; do sn=${sn}_; done; echo "$sn"; }
held() { ip -$2 -o addr show dev "$1" scope global 2>/dev/null | awk '!/ dynamic / {print $4}'; }
ofkernel() { [ -d "/sys/class/net/$1/bridge" ] || ip -d link show dev "$1" 2>/dev/null | grep -q -E ' (dummy|macvlan) '; }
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
apply() { [ -z "$changed" ] || { uci commit network && /etc/init.d/network reload; }; }
shows() { n=0; until ip -o addr show dev "$1" 2>/dev/null | grep -q " $2 "; do n=$((n+1)); [ $n -gt 50 ] && return 1; sleep 0.1; done; }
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
		`adopt "$i"; lists $s $l "$a" || { uci add_list network.$s.$l="$a"; changed=1; }` + "\n" +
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
		`keep "$i"; s=$(sec "$i"); [ -n "$s" ] || exit 0` + "\n" +
		`! lists $s $l "$a" || { uci del_list network.$s.$l="$a"; changed=1; }; apply` + "\n" +
		`n=0; while ip -o addr show dev "$i" | grep -qF " $a "; do n=$((n+1)); [ $n -gt 50 ] && { echo "$a is still on $i"; exit 1; }; sleep 0.1; done`)
}

// AdoptLinks takes in the link interfaces that carry an address, with what
// the kernel holds on them: the address Meshnet set and the ones the link
// pass added. One with none is left to the kernel, which may have it as the
// port of a bridge.
func (OpenWrtRouterDriver) AdoptLinks(ifaces []string) [][]string {
	return uciScript("for i in " + strings.Join(ifaces, " ") + `; do [ -d "/sys/class/net/$i" ] || continue; ofkernel "$i" || keep "$i"; done; apply`)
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
		`apply; n=0; until [ -d "/sys/class/net/$i" ]; do n=$((n+1)); [ $n -gt 50 ] && { echo "$i was not made"; exit 1; }; sleep 0.1; done` + "\n" +
		`[ -z "$a" ] || shows "$i" "$a" || { echo "$a did not come up on $i"; exit 1; }`)
}

// RemoveVLANSubinterface deletes the section and netifd the device with it,
// or the device itself when it was made with ip. FRR lets go of it after.
func (d OpenWrtRouterDriver) RemoveVLANSubinterface(parent string, vlan int) [][]string {
	name := capabilities.SubinterfaceName(parent, vlan)
	return append(uciScript("i="+name+`; s=$(sec "$i"); [ -n "$s" ] || { ip link del "$i"; exit; }`+"\n"+
		`uci delete network.$s; changed=1; apply`+"\n"+
		`n=0; while [ -d "/sys/class/net/$i" ]; do n=$((n+1)); [ $n -gt 50 ] && { echo "$i is still there"; exit 1; }; sleep 0.1; done`),
		d.FRRRouterDriver.ReleaseInterface(name)...)
}

// ReleaseInterface is for an interface whose link went while the router
// runs: FRR lets go of it, and its section and those of its subinterfaces
// go, or a link of that name made later would take their addresses.
func (d OpenWrtRouterDriver) ReleaseInterface(iface string) [][]string {
	return append(d.FRRRouterDriver.ReleaseInterface(iface), uciScript(
		`for s in $(uci -q show network | sed -n "s/^network\.\([^.=]*\)\.device='`+iface+`\(\.[0-9]*\)\{0,1\}'$/\1/p"); do uci delete network.$s; changed=1; done; apply`)...)
}
