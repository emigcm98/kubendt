#!/bin/sh
# The entrypoint of a Cisco XRd router as a KubeNDT node. XRd forwards for
# itself and reads nothing from the pod, so this hands the pod's interfaces
# to the router with what they carry and then becomes Cisco's own init.
#
#   /etc/kubendt/iface-counts/<pod>  how many link interfaces the pod will have
#   KUBENDT_LINK_MTU                 the platform's link MTU
#   KUBENDT_LINK_ADDRESSES           "Gi0-0-0-1=a,b;Gi0-0-0-2=c", addresses beyond the ones the interfaces carry
#   USERNAME, PASSWORD               the router's login, kubendt and kubendt when not given

links() { ls -d /sys/class/net/Gi0-0-0-* 2>/dev/null; }

# A host uplink is a macvlan on the worker's NIC.
is_uplink() { ip -d link show "$1" 2>/dev/null | grep -q ' macvlan '; }

# The router reads raw frames, and a pod's kernel leaves on its veth what a
# NIC would do: the TCP and UDP checksums, and segments merged into one
# frame. Cisco's chksum flag finishes a checksum of plain IP alone, not one
# under a label, and splits nothing. So the router reads each link through
# a veth pair behind a bridge, with the offloads off: the kernel sends a
# frame on whole, which is how it leaves a pod for another worker.
#   Gi0-0-0-N (the pod's) and xk-N in the bridge xb-N, xr-N the router's.
OFFLOADS="tso off gso off gro off tx off rx off sg off"
wrap() {
  e=$1
  n=$2
  mac=$(cat "/sys/class/net/$e/address")
  ip link add "xk-$n" type veth peer name "xr-$n"
  ip link add "xb-$n" type bridge
  # A bridge keeps a frame for the MAC of one of its ports, and the router
  # answers on the link's: the pod's interface takes another.
  ip link set dev "$e" address "02:$(od -An -tx1 -N5 /dev/urandom | tr -s ' ' ':' | sed 's/^://;s/:$//')"
  ip link set dev "xr-$n" address "$mac"
  for d in "$e" "xk-$n" "xr-$n" "xb-$n"; do
    ethtool -K "$d" $OFFLOADS >/dev/null 2>&1
    sysctl -q -w "net.ipv6.conf.$d.disable_ipv6=1" 2>/dev/null
  done
  ip link set dev "xk-$n" mtu 65535
  ip link set dev "xr-$n" mtu 65535
  # A wire and no more: nothing learned or snooped, the frames of the
  # link's own protocols let through, no packet filter of the worker's.
  b=/sys/class/net/xb-$n/bridge
  echo 0 >"$b/multicast_snooping"
  echo 65528 >"$b/group_fwd_mask"
  for f in nf_call_iptables nf_call_ip6tables nf_call_arptables; do
    [ -e "$b/$f" ] && echo 0 >"$b/$f"
  done
  for d in "$e" "xk-$n"; do
    ip link set dev "$d" master "xb-$n"
    echo 0 >"/sys/class/net/$d/brport/learning"
  done
  for d in "xb-$n" "xk-$n" "xr-$n" "$e"; do ip link set dev "$d" up; done
}

kernel_addrs() { ip -o addr show dev "$1" scope global | awk '{print $4}'; }

# The lines that give a router interface these addresses, the first IPv4 one
# its own and the next ones secondary to it.
address_lines() {
  own=
  for a in "$@"; do
    case "$a" in
      *:*) echo " ipv6 address $a" ;;
      *)
        echo " ipv4 address $a${own:+ secondary}"
        own=y
        ;;
    esac
  done
}

gateway() { ip "$1" route show default dev eth0 | awk '{for (i = 1; i < NF; i++) if ($i == "via") {print $(i + 1); exit}}'; }

# XRd takes its interfaces when it starts and never again, so every one the
# platform will give the pod is waited for first.
counts=/etc/kubendt/iface-counts/$(hostname)
want=
i=0
while [ $i -lt 30 ]; do
  [ -s "$counts" ] && want=$(cat "$counts") && break
  sleep 1
  i=$((i + 1))
done
case "$want" in
  '' | *[!0-9]*)
    want=0
    sleep 5
    ;;
esac
i=0
while [ "$(links | wc -l)" -lt "$want" ] && [ $i -lt 120 ]; do
  sleep 0.5
  i=$((i + 1))
done

# The router's first configuration. It holds passwords.
umask 077
cfg=/etc/kubendt-first-boot.cfg
echo "hostname $(hostname)" >$cfg

# Two logins: the one a person uses, and one of the platform's own with a
# password made here, so that changing the first never locks KubeNDT out.
# SSH and gNMI are on, and gNMI is what the platform configures through.
user=${USERNAME:-kubendt}
platform_pass=$(od -An -tx1 -N16 /dev/urandom | tr -d ' \n')
printf '%s\n%s\n' kubendt-platform "$platform_pass" >/etc/kubendt-login
# The person's user also gets a key made here, which kubendt-cli enters
# with. The router takes RSA keys alone.
echo "$user" >/etc/kubendt-user
[ -f /etc/kubendt-ssh-key ] || ssh-keygen -q -t rsa -N "" -C kubendt -f /etc/kubendt-ssh-key
{
  for login in "$user ${PASSWORD:-kubendt}" "kubendt-platform $platform_pass"; do
    echo "username ${login%% *}"
    echo " group root-lr"
    echo " group cisco-support"
    echo " secret 0 ${login#* }"
    echo "!"
  done
  echo "ssh server v2"
  # A lab opens several sessions at once, and the router's default lets one
  # in a second.
  echo "ssh server rate-limit 600"
  echo "grpc"
  echo " port 57400"
  echo " no-tls"
  echo "!"
} >>$cfg

# The pod's own interface becomes the router's management one, with the
# pod's address and its way to the cluster, as any pod has them.
kept=
mgmt=
if [ -e /sys/class/net/eth0 ]; then
  gw4=$(gateway -4)
  gw6=$(gateway -6)
  m=$(cat /sys/class/net/eth0/mtu)
  kept="eth0:$m"
  mgmt="linux:eth0,xr_name=Mg0/RP0/CPU0/0,chksum"
  {
    echo "interface MgmtEth0/RP0/CPU0/0"
    echo " mtu $((m + 14))"
    # shellcheck disable=SC2046
    address_lines $(kernel_addrs eth0)
    echo " no shutdown"
    echo "!"
    [ -n "$gw4" ] && echo "router static address-family ipv4 unicast 0.0.0.0/0 MgmtEth0/RP0/CPU0/0 $gw4"
    [ -n "$gw6" ] && echo "router static address-family ipv6 unicast ::/0 MgmtEth0/RP0/CPU0/0 $gw6"
  } >>$cfg
  ip addr flush dev eth0 scope global
fi

# For each link: the addresses the pod's interface carries, the link's MTU
# and its line up. XRd reads no address from the pod and starts every
# interface shut down.
xr=
for d in $(links); do
  e=${d##*/}
  n=${e##*-}
  {
    echo "interface GigabitEthernet0/0/0/$n"
    # The router's MTU counts the Ethernet header, 14 bytes, and a link's does
    # not. A host uplink keeps the host network's, the router's own default.
    if [ -n "$KUBENDT_LINK_MTU" ] && ! is_uplink "$e"; then
      echo " mtu $((KUBENDT_LINK_MTU + 14))"
    fi
    # shellcheck disable=SC2046
    address_lines $(kernel_addrs "$e") \
      $(echo "$KUBENDT_LINK_ADDRESSES" | tr ';' '\n' | sed -n "s/^$e=//p" | tr ',' ' ')
    echo " no shutdown"
    echo "!"
  } >>$cfg
  ip addr flush dev "$e" scope global
  # A host uplink goes to the router as it is: a macvlan takes only the
  # frames for its own MAC, and the router raises its MTU as it takes it.
  if is_uplink "$e"; then
    kept="$kept $e:$(cat "$d/mtu")"
    xr="$xr${xr:+;}linux:$e,xr_name=Gi0/0/0/$n,chksum"
  else
    wrap "$e" "$n"
    xr="$xr${xr:+;}linux:xr-$n,xr_name=Gi0/0/0/$n,chksum"
  fi
done

# The router raises to 9000 the interfaces it takes itself, the pod's own
# and a host uplink. The platform set their MTU and reads it back, so each
# returns to its own.
(
  # init hangs up the pod's terminal as it takes it, which would end this.
  trap '' HUP
  i=0
  while [ -n "$kept" ] && [ $i -lt 600 ]; do
    left=
    for p in $kept; do
      e=${p%%:*}
      m=${p##*:}
      if [ "$(cat "/sys/class/net/$e/mtu" 2>/dev/null)" = "$m" ]; then
        left="$left $p"
      else
        ip link set dev "$e" mtu "$m" 2>/dev/null
      fi
    done
    kept=$left
    sleep 0.5
    i=$((i + 1))
  done
) &

# The user's key goes in once the router answers: given in the first
# configuration, the router keeps the line and does not use the key.
(
  trap '' HUP
  i=0
  until /usr/local/bin/kubendt-apply check; do
    i=$((i + 1))
    [ $i -gt 300 ] && exit
    sleep 1
  done
  echo "ssh server username $user keystring $(cut -d' ' -f1,2 /etc/kubendt-ssh-key.pub)" | /usr/local/bin/kubendt-apply
) >/dev/null 2>&1 &

export XR_INTERFACES="$xr" XR_FIRST_BOOT_CONFIG=$cfg
[ -n "$mgmt" ] && export XR_MGMT_INTERFACES="$mgmt"
exec /usr/sbin/init
