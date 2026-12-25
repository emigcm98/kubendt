#!/bin/sh
# The entrypoint of a Cisco XRd router as a KubeNDT node. XRd forwards for
# itself and reads nothing from the pod, so this hands the pod's interfaces
# to the router with what they carry and then becomes Cisco's own init.
#
#   /etc/kubendt/iface-counts/<pod>  how many link interfaces the pod will have
#   KUBENDT_LINK_MTU                 the platform's link MTU
#   KUBENDT_LINK_ADDRESSES           "Gi0-0-0-1=a,b;Gi0-0-0-2=c", addresses beyond the ones the interfaces carry

links() { ls -d /sys/class/net/Gi0-0-0-* 2>/dev/null; }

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

# The router's first configuration: its name, and for each interface the
# addresses the pod's carries, the link's MTU and its line up. XRd reads no
# address from the pod and starts every interface shut down.
cfg=/etc/kubendt-first-boot.cfg
echo "hostname $(hostname)" >$cfg
xr=
kept=
for d in $(links); do
  e=${d##*/}
  n=${e##*-}
  kept="$kept $e:$(cat "$d/mtu")"
  # chksum: the router finishes the checksums a pod's veth leaves undone,
  # without which TCP does not cross it.
  xr="$xr${xr:+;}linux:$e,xr_name=Gi0/0/0/$n,chksum"
  {
    echo "interface GigabitEthernet0/0/0/$n"
    # The router's MTU counts the Ethernet header, 14 bytes, and a link's does
    # not. A host uplink keeps the host network's, the router's own default.
    if [ -n "$KUBENDT_LINK_MTU" ] && ! ip -d link show "$e" | grep -q ' macvlan '; then
      echo " mtu $((KUBENDT_LINK_MTU + 14))"
    fi
    own=
    for a in $(ip -o addr show dev "$e" scope global | awk '{print $4}') \
      $(echo "$KUBENDT_LINK_ADDRESSES" | tr ';' '\n' | sed -n "s/^$e=//p" | tr ',' ' '); do
      case "$a" in
        *:*) echo " ipv6 address $a" ;;
        *)
          echo " ipv4 address $a${own:+ secondary}"
          own=y
          ;;
      esac
    done
    echo " no shutdown"
    echo "!"
  } >>$cfg
  ip addr flush dev "$e" scope global
done

# The router raises the pod's interfaces to 9000 as it takes each. The
# platform set their MTU and reads it back, so each returns to its own.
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

export XR_INTERFACES="$xr" XR_FIRST_BOOT_CONFIG=$cfg
exec /usr/sbin/init
