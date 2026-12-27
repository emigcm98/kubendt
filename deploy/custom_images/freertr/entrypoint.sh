#!/bin/sh
# freeRtr forwards in its own process: each interface it has is a kernel
# interface read by a pcapInt helper, and the kernel holds no address on it.
# This hands the pod's interfaces to the router with the addresses they
# carry, writes its first configuration and starts it. A link's interface is
# named as the router names it, ethernet1 on, and eth0 is its ethernet0.
#
#   KUBENDT_LINK_MTU        the platform's link MTU, set on every data interface
#   KUBENDT_LINK_ADDRESSES  "ethernet1=a,b;ethernet2=c", addresses beyond the ones the pod's interfaces carry
#   FREERTR_HEAP            the JVM's heap, 512m by default
RUN=/rtr/run
HW=$RUN/rtr-hw.txt
SW=$RUN/rtr-sw.txt
LINK_MTU=${KUBENDT_LINK_MTU:-}
LINK_ADDRS=${KUBENDT_LINK_ADDRESSES:-}
OFFLOADS="tso off gso off gro off tx off rx off sg off"

log() { echo "[kubendt] $*"; }

data_ifaces() {
  ls /sys/class/net | sed -n 's/^ethernet\([1-9][0-9]*\)$/\1/p' | sort -n | sed 's/^/ethernet/'
}

# The backend says how many data interfaces the pod will have, in a file
# named after the pod. Meshnet adds them after the container starts, and the
# router binds the ones it finds when it does.
wait_for_ifaces() {
  counts=/etc/kubendt/iface-counts/$(hostname)
  i=0
  while [ ! -r "$counts" ] && [ $i -lt 30 ]; do sleep 1; i=$((i + 1)); done
  expected=$(tr -d '[:space:]' <"$counts" 2>/dev/null)
  case "$expected" in
    '' | *[!0-9]*) log "no interface count for this pod, waiting 5 s"; sleep 5; return ;;
  esac
  i=0
  while [ "$(data_ifaces | wc -l)" -lt "$expected" ] && [ $i -lt 60 ]; do sleep 1; i=$((i + 1)); done
  log "$(data_ifaces | wc -l) of $expected data interfaces after $i s"
  # The stock Meshnet names an interface before it gives it its address.
  sleep 1
}

# Global addresses of both families, the link-local ones are the router's to make.
kernel_addrs() { ip -o addr show dev "$1" scope global 2>/dev/null | awk '{print $4}'; }

extra_addrs() {
  echo "$LINK_ADDRS" | tr ';' '\n' | sed -n "s/^$1=//p" | tr ',' '\n'
}

# The mask of a prefix length as the router reads it: dotted for IPv4, in
# groups for IPv6. A secondary address takes no "/24".
mask() {
  awk -v v6="$1" -v n="$2" 'BEGIN {
    bits = v6 ? 16 : 8; groups = v6 ? 8 : 4
    for (i = 0; i < groups; i++) {
      k = n - i * bits; if (k > bits) k = bits; if (k < 0) k = 0
      out = out (i ? (v6 ? ":" : ".") : "") sprintf(v6 ? "%x" : "%d", 2 ^ bits - 2 ^ (bits - k))
    }
    print out
  }'
}

# A host uplink is a macvlan on the worker's NIC, whose MTU is the host network's.
is_uplink() { ip -d link show "$1" 2>/dev/null | grep -q ' macvlan '; }

# The router reads an interface through a veth pair, with the offloads off
# and two redirects, so the kernel finishes the partial checksums a neighbour
# leaves, which a raw reader would send on as they are.
wrap() {
  ethtool -K "$1" $OFFLOADS >/dev/null 2>&1
  tc qdisc del dev "$1" ingress 2>/dev/null
  ip link del "$1-tc" 2>/dev/null
  ip link add "$1-tc" type veth peer name "$1-rt"
  for d in "$1-tc" "$1-rt"; do
    ethtool -K "$d" $OFFLOADS >/dev/null 2>&1
    sysctl -q -w "net.ipv6.conf.$d.disable_ipv6=1" 2>/dev/null
    ip link set "$d" mtu 65535 promisc on up
  done
  ip link set "$1" promisc on up
}

# One interface of the router: $1 the pod's name for it, then its addresses.
# The first of each family is the interface's own and the rest hang from it.
iface() {
  name=$1
  shift
  n=${name##*[!0-9]}
  mac=$(cat "/sys/class/net/$name/address")
  ip addr flush dev "$name"
  sysctl -q -w "net.ipv6.conf.$name.disable_ipv6=1" 2>/dev/null
  wrap "$name"
  # Two local ports per interface, between the router and its reader.
  port=$((20001 + count * 10))
  count=$((count + 1))
  echo "proc ifc$n.sh /rtr/pcapInt.bin $name-rt $((port + 1)) 127.0.0.1 $port 127.0.0.1" >>"$HW"
  echo "int eth$n eth $mac 127.0.0.1 $port 127.0.0.1 $((port + 1))" >>"$HW"
  {
    echo "interface ethernet$n"
    [ -n "$IFACE_MTU" ] && echo " mtu $IFACE_MTU"
    echo " macaddr $mac"
    echo " vrf forwarding v1"
    have4=
    have6=
    for addr in "$@"; do
      case "$addr" in
        *:*) fam=ipv6 v6=1 kind=${have6:+secondary-network} have6=y ;;
        *) fam=ipv4 v6=0 kind=${have4:+secondary-network} have4=y ;;
      esac
      echo " $fam ${kind:-address} ${addr%/*} $(mask "$v6" "${addr#*/}")"
    done
    echo " no shutdown"
    echo " exit"
    echo "!"
  } >>"$SW"
}

mkdir -p "$RUN"
cd "$RUN" || exit 1
wait_for_ifaces
count=0

# The lab lives in the vrf v1, with loopback0 as the router's lo. The API and
# the CLI answer in a vrf with no interface, reached on the pod's loopback
# alone.
echo "hwid kubendt" >"$HW"
cat >"$SW" <<EOF
hostname $(hostname)
!
vrf definition mgmt
 exit
!
vrf definition v1
 rd 1:1
 exit
!
proxy-profile lab
 vrf v1
 exit
!
client proxy lab
!
interface loopback0
 vrf forwarding v1
 exit
!
server telnet cli
 vrf mgmt
 exit
!
server http api
 host * api exec config show
 vrf mgmt
 exit
!
EOF
echo "tcp2vrf 2323 mgmt 23 127.0.0.1" >>"$HW"
echo "tcp2vrf 8080 mgmt 80 127.0.0.1" >>"$HW"

# The pod's own address and gateway go to the router with eth0, so the node
# reaches the cluster as any pod does.
if [ -e /sys/class/net/eth0 ]; then
  gw4=$(ip -4 route show default dev eth0 | awk '{for (i = 1; i < NF; i++) if ($i == "via") {print $(i + 1); exit}}')
  gw6=$(ip -6 route show default dev eth0 | awk '{for (i = 1; i < NF; i++) if ($i == "via") {print $(i + 1); exit}}')
  IFACE_MTU=$(cat /sys/class/net/eth0/mtu)
  # shellcheck disable=SC2046
  iface eth0 $(kernel_addrs eth0)
  [ -n "$gw4" ] && echo "ipv4 route v1 0.0.0.0 0.0.0.0 $gw4 interface ethernet0" >>"$SW"
  [ -n "$gw6" ] && echo "ipv6 route v1 :: :: $gw6 interface ethernet0" >>"$SW"
fi

for name in $(data_ifaces); do
  IFACE_MTU=$LINK_MTU
  is_uplink "$name" && IFACE_MTU=
  # A VXLAN end born below the value refuses it, the backend's pass settles that.
  [ -n "$IFACE_MTU" ] && ip link set dev "$name" mtu "$IFACE_MTU" 2>/dev/null
  addrs=$(kernel_addrs "$name")
  for extra in $(extra_addrs "$name"); do
    echo "$addrs" | grep -qxF "$extra" || addrs="$addrs $extra"
  done
  # shellcheck disable=SC2086
  iface "$name" $addrs
done

/usr/local/bin/kubendt-rewire-tc
log "starting freeRtr with $(data_ifaces | wc -l) data interfaces"
exec java -Xmx"${FREERTR_HEAP:-512m}" -jar /rtr/rtr.jar router "$RUN/rtr-"
