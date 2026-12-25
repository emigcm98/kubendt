#!/bin/sh
# Ready once the router's configuration answers with its first one in it,
# its name after the pod and every interface the pod gave it, and its gNMI
# service takes the platform's login.
out=$(/pkg/bin/xr_cli "show running-config" 2>/dev/null) || exit 1
echo "$out" | grep -qx "hostname $(hostname)" || exit 1
n=$(ls -d /sys/class/net/Gi0-0-0-* 2>/dev/null | wc -l)
[ "$(echo "$out" | grep -c "^interface GigabitEthernet")" -ge "$n" ] || exit 1
exec /usr/local/bin/kubendt-apply check
