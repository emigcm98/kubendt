#!/bin/sh
# Puts a link's interface back behind the bridge the router reads it through.
# The stock Meshnet makes a pod's interface anew when the neighbour restarts:
# the new one is in no bridge and carries the link's address, which is the
# router's. The backend runs this after such a restart.
OFFLOADS="tso off gso off gro off tx off rx off sg off"
for b in /sys/class/net/xb-*; do
  [ -e "$b" ] || continue
  n=${b##*-}
  e=Gi0-0-0-$n
  [ -e "/sys/class/net/$e" ] || continue
  [ -e "/sys/class/net/$e/brport" ] && continue
  ip addr flush dev "$e" scope global
  # The router answers on the link's MAC, so the pod's interface takes another.
  ip link set dev "$e" address "02:$(od -An -tx1 -N5 /dev/urandom | tr -s ' ' ':' | sed 's/^://;s/:$//')"
  ethtool -K "$e" $OFFLOADS >/dev/null 2>&1
  sysctl -q -w "net.ipv6.conf.$e.disable_ipv6=1" 2>/dev/null
  ip link set dev "$e" master "xb-$n"
  echo 0 >"/sys/class/net/$e/brport/learning"
  ip link set dev "$e" up
  echo "kubendt-rewire-tc: $e back behind xb-$n"
done
