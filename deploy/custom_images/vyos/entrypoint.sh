#!/usr/bin/env bash
set -euo pipefail

IMAGE="${IMAGE:-/vyos.qcow2}"
BOOTCFG_TEMPLATE="${BOOTCFG_TEMPLATE:-/startup.cfg.tpl}"
RAM_MB="${RAM_MB:-1024}"
CPU_CORES="${CPU_CORES:-1}"
QEMU_BIN="${QEMU_BIN:-qemu-system-x86_64}"
NIC_MODEL="${NIC_MODEL:-virtio-net-pci}"

# ssh_qemu and vyos_api reach the guest by a virtio-serial port, outside its
# network, so the guest has no NIC of the platform's own.
SSH_PORT_SOCKET="${SSH_PORT_SOCKET:-/run/kubendt-ssh.sock}"
SSH_PRIVATE_KEY="${SSH_PRIVATE_KEY:-/ssh_key}"
SSH_PUBLIC_KEY="${SSH_PUBLIC_KEY:-/ssh_key.pub}"

# The platform's link MTU, handed over by the backend. Set on the pod's data
# interfaces, their taps and the guest's config at boot, so the backend's MTU
# pass finds nothing to commit. Empty leaves everything at the kernel's own.
LINK_MTU="${KUBENDT_LINK_MTU:-}"
LINK_ADDRS="${KUBENDT_LINK_ADDRESSES:-}"
API_KEY_FILE="${API_KEY_FILE:-/run/kubendt/api-key}"

# Base system config values
USERNAME="${USERNAME:-vyos}"
PASSWORD="${PASSWORD:-vyos}"
NAMESERVERS="${NAMESERVERS:-1.1.1.1,8.8.8.8}"
ENCRYPTED_PASSWORD=""
API_KEY=""

# StatefulSet guarantees that the pod's hostname equals the pod name
# (e.g. "router-0"). Use it as the canonical identifier rather than an
# explicit env var with a misleading "router" default, pods aren't
# named "router", they're "router-N".
POD_NAME="$(hostname)"

WORKDIR="${WORKDIR:-/run/vyos-seed}"
SEED_DIR="${SEED_DIR:-${WORKDIR}/seed}"
SEED_ISO="${SEED_ISO:-${WORKDIR}/seed.iso}"
FINAL_BOOTCFG="${FINAL_BOOTCFG:-${WORKDIR}/config.boot}"
DISK="${DISK:-${WORKDIR}/disk.qcow2}"
# QEMU's control socket and the list of wired interfaces, both for
# kubendt-hotplug, which adds and removes a NIC while the guest runs.
QMP_SOCKET="${QMP_SOCKET:-/run/kubendt-qmp.sock}"
REWIRE_PAIRS_FILE="${REWIRE_PAIRS_FILE:-/run/kubendt-rewire-pairs}"
GUEST_MARK="kubendt-guest-started"

write_ssh_private_key() {
  mkdir -p "$(dirname "${SSH_PRIVATE_KEY}")"

  # Fresh keypair per pod start; nothing secret baked into the image. The
  # public half rides the seed config.boot, so both ends stay in sync.
  rm -f "${SSH_PRIVATE_KEY}" "${SSH_PRIVATE_KEY}.pub"
  ssh-keygen -q -t ed25519 -N '' -C "kubendt-mgmt-${POD_NAME}" -f "${SSH_PRIVATE_KEY}"

  if [[ "${SSH_PRIVATE_KEY}.pub" != "${SSH_PUBLIC_KEY}" ]]; then
    mv "${SSH_PRIVATE_KEY}.pub" "${SSH_PUBLIC_KEY}"
  fi

  chmod 600 "${SSH_PRIVATE_KEY}"
  chmod 644 "${SSH_PUBLIC_KEY}"

  echo "[INFO] Generated per-pod management SSH keypair at ${SSH_PRIVATE_KEY}(.pub)"
}

write_api_key() {
  # Same idea as the SSH keypair: fresh secret per pod start, delivered to
  # the guest inside the seed config.boot, kept on the container filesystem
  # for the vyos_api wrapper.
  mkdir -p "$(dirname "${API_KEY_FILE}")"
  # head first, tr after: reading /dev/urandom through tr into a truncating
  # head would die of SIGPIPE under pipefail (exit 141).
  API_KEY="$(head -c 20 /dev/urandom | od -An -tx1 | tr -d ' \n')"
  printf '%s' "${API_KEY}" > "${API_KEY_FILE}"
  chmod 600 "${API_KEY_FILE}"

  echo "[INFO] Generated per-pod HTTP API key at ${API_KEY_FILE}"
}

cleanup() {
  set +e

  for dev in $(ip -o link show | awk -F': ' '{print $2}' | sed 's/@.*//' | grep -E '^tap[0-9]+$' || true); do
    tc qdisc del dev "$dev" ingress 2>/dev/null || true
    ip link del "$dev" 2>/dev/null || true
  done

  while IFS= read -r dev; do
    [[ -z "$dev" ]] && continue
    tc qdisc del dev "$dev" ingress 2>/dev/null || true
  done < <(get_data_ifaces || true)

  # eth0 is not a data iface but may carry the cluster-passthrough redirect.
  tc qdisc del dev eth0 ingress 2>/dev/null || true
}
trap cleanup EXIT

get_data_ifaces() {
  # The pod's link ends and nothing else: a link end of this node is named
  # eth<N>, and eth0 is the cluster's. A tunnel module loaded on the worker
  # puts devices of the kernel's own in every pod (gre0, tunl0, sit0), which
  # are no NIC of the guest's.
  ip -o link show \
    | awk -F': ' '{print $2}' \
    | sed 's/@.*//' \
    | { grep -E '^eth[1-9][0-9]*$' || true; } \
    | sort -V
}

get_iface_mac() {
  local iface="$1"
  cat "/sys/class/net/${iface}/address"
}

get_iface_ipv4() {
  local iface="$1"
  ip -4 -o addr show dev "$iface" | awk '{print $4}' | head -n1
}

# Every global address of both families, one per line. Link-local ones stay
# with the pod, the guest makes its own.
get_iface_addrs() {
  local iface="$1"
  ip -o addr show dev "$iface" scope global 2>/dev/null | awk '{print $4}'
}

# Extra addresses the backend asks for on an interface, from
# KUBENDT_LINK_ADDRESSES ("eth1=a,b;eth2=c"), one per line.
extra_iface_addrs() {
  local iface="$1" entry
  local -a entries
  [[ -z "${LINK_ADDRS}" ]] && return 0
  IFS=';' read -ra entries <<< "${LINK_ADDRS}"
  for entry in "${entries[@]}"; do
    [[ "${entry%%=*}" == "${iface}" ]] || continue
    tr ',' '\n' <<< "${entry#*=}"
  done
}

remove_iface_addr() {
  local iface="$1"
  local addr="$2"

  [[ -z "${addr}" ]] && return 0

  echo "[INFO] Removing ${addr} from pod ${iface}"
  ip addr del "${addr}" dev "${iface}" 2>/dev/null || true
}

wire_iface_to_tap() {
  local eth_if="$1"
  local tap_if="$2"

  ip tuntap add dev "$tap_if" mode tap
  ip link set "$tap_if" up
  ip link set "$eth_if" up || true

  ip link set "$eth_if" promisc on || true
  ip link set "$tap_if" promisc on || true

  tc qdisc add dev "$eth_if" ingress 2>/dev/null || true
  tc filter add dev "$eth_if" parent ffff: protocol all u32 \
    match u8 0 0 action mirred egress redirect dev "$tap_if" 2>/dev/null || true

  tc qdisc add dev "$tap_if" ingress 2>/dev/null || true
  tc filter add dev "$tap_if" parent ffff: protocol all u32 \
    match u8 0 0 action mirred egress redirect dev "$eth_if" 2>/dev/null || true
}

qemu_pci_addr_for_iface() {
  local idx="$1"
  printf '0x%x' "$((idx + 5))"
}

generate_nameservers_block() {
  local output_file="$1"
  : > "${output_file}"

  local ns
  IFS=',' read -ra ns_array <<< "${NAMESERVERS}"
  for ns in "${ns_array[@]}"; do
    ns="$(echo "${ns}" | xargs)"
    [[ -n "${ns}" ]] && echo "    name-server \"${ns}\"" >> "${output_file}"
  done
}

# ── eth0 (primary CNI / cluster) passthrough ────────────────────────────────
# eth0 is passed through to the guest like the data NICs (tap0 + tc), so VyOS
# owns the cluster IP: reachable from other pods and able to SNAT twin
# traffic, like the native-container routers. See README-vyos.md → "Cluster
# Passthrough (eth0)".
ETH0_MAC=""
ETH0_IPV4=""
ETH0_GW=""

capture_eth0() {
  [[ -d /sys/class/net/eth0 ]] || {
    echo "[WARN] Pod has no eth0; skipping cluster passthrough"
    return 0
  }

  ETH0_MAC="$(get_iface_mac eth0)"
  ETH0_IPV4="$(get_iface_ipv4 eth0)"
  # Capture the gateway before removing the address (that purges its routes).
  ETH0_GW="$(ip -4 route show default dev eth0 2>/dev/null | awk '{for (i=1; i<NF; i++) if ($i == "via") {print $(i+1); exit}}')"

  if [[ -z "${ETH0_IPV4}" ]]; then
    echo "[WARN] Pod eth0 has no IPv4; skipping cluster passthrough"
    ETH0_MAC=""
    return 0
  fi

  echo "[INFO] Cluster passthrough: eth0 ${ETH0_IPV4} (gw ${ETH0_GW:-<none>}) MAC ${ETH0_MAC} will move to the guest"
}

generate_eth0_block() {
  local output_file="$1"
  : > "${output_file}"

  [[ -z "${ETH0_MAC}" ]] && return 0

  {
    echo "    ethernet eth0 {"
    echo "        address \"${ETH0_IPV4}\""
    echo "        description \"KubeNDT cluster (primary CNI)\""
    echo "        hw-id \"${ETH0_MAC}\""
    echo "        offload {"
    echo "            gro"
    echo "            gso"
    echo "            sg"
    echo "            tso"
    echo "        }"
    echo "    }"
  } >> "${output_file}"
}

# A host uplink is a macvlan on the worker's NIC: the platform leaves its MTU
# to the host network, so the link MTU is only written on Meshnet's links.
is_uplink_iface() {
  ip -d link show "$1" 2>/dev/null | grep -q " macvlan "
}

generate_interfaces_block() {
  local output_file="$1"
  : > "${output_file}"

  local eth_if guest_mac iface_mtu addr
  local -a pod_addrs guest_addrs

  while IFS= read -r eth_if; do
    [[ -z "${eth_if}" ]] && continue
    guest_mac="$(get_iface_mac "${eth_if}")"
    # The guest gets what the pod's interface carries (Meshnet's address, any
    # family) plus what the backend adds through the environment.
    mapfile -t pod_addrs < <(get_iface_addrs "${eth_if}")
    guest_addrs=("${pod_addrs[@]}")
    while IFS= read -r addr; do
      [[ -z "${addr}" ]] && continue
      if [[ " ${guest_addrs[*]} " != *" ${addr} "* ]]; then
        guest_addrs+=("${addr}")
      fi
    done < <(extra_iface_addrs "${eth_if}")
    iface_mtu="${LINK_MTU}"
    if is_uplink_iface "${eth_if}"; then
      iface_mtu=""
    fi

    {
      echo "    ethernet ${eth_if} {"
      for addr in "${guest_addrs[@]}"; do
        echo "        address \"${addr}\""
      done
      echo "        description \"KubeNDT ${eth_if}\""
      # hw-id is what VyOS turns into the NIC's name at boot and then drops,
      # mac is what stays in the config for the backend to read.
      echo "        hw-id \"${guest_mac}\""
      echo "        mac \"${guest_mac}\""
      if [[ -n "${iface_mtu}" ]]; then
        echo "        mtu \"${iface_mtu}\""
      fi
      echo "        offload {"
      echo "            gro"
      echo "            gso"
      echo "            sg"
      echo "            tso"
      echo "        }"
      echo "    }"
    } >> "${output_file}"

    for addr in "${pod_addrs[@]}"; do
      remove_iface_addr "${eth_if}" "${addr}"
    done
  done < <(get_data_ifaces)
}

# The guest routes by the pod's own gateway, as any other pod would. A pod
# with no eth0 passthrough has none, and its guest gets no default route.
generate_default_route_block() {
  local output_file="$1"
  : > "${output_file}"

  [[ -z "${ETH0_GW}" ]] && return 0

  {
    echo "protocols {"
    echo "    static {"
    echo "        route 0.0.0.0/0 {"
    echo "            next-hop ${ETH0_GW} {"
    echo "            }"
    echo "        }"
    echo "    }"
    echo "}"
  } >> "${output_file}"
}

generate_boot_config() {
  local interfaces_tmp="$1"
  local nameservers_tmp="$2"
  local eth0_tmp="$3"
  local route_tmp="$4"

  if [[ ! -f "${BOOTCFG_TEMPLATE}" ]]; then
    echo "[ERROR] Missing template: ${BOOTCFG_TEMPLATE}" >&2
    exit 1
  fi

  if [[ ! -f "${SSH_PUBLIC_KEY}" ]]; then
    echo "[ERROR] Missing SSH public key: ${SSH_PUBLIC_KEY}" >&2
    exit 1
  fi

  mkdir -p "$(dirname "${FINAL_BOOTCFG}")"

  local hostname_short

  hostname_short="$(hostname -s)"

  sed \
    -e "/^[[:space:]]*__ETH0_BLOCK__[[:space:]]*$/r ${eth0_tmp}" \
    -e '/^[[:space:]]*__ETH0_BLOCK__[[:space:]]*$/d' \
    -e "/^[[:space:]]*__INTERFACES_BLOCK__[[:space:]]*$/r ${interfaces_tmp}" \
    -e '/^[[:space:]]*__INTERFACES_BLOCK__[[:space:]]*$/d' \
    -e "/^[[:space:]]*__NAMESERVERS_BLOCK__[[:space:]]*$/r ${nameservers_tmp}" \
    -e '/^[[:space:]]*__NAMESERVERS_BLOCK__[[:space:]]*$/d' \
    -e "/^[[:space:]]*__DEFAULT_ROUTE_BLOCK__[[:space:]]*$/r ${route_tmp}" \
    -e '/^[[:space:]]*__DEFAULT_ROUTE_BLOCK__[[:space:]]*$/d' \
    -e "s|__HOSTNAME__|${hostname_short//|/\\|}|g" \
    -e "s|__USER__|${USERNAME//|/\\|}|g" \
    -e "s|__ENCRYPTED_PASSWORD__|${ENCRYPTED_PASSWORD//|/\\|}|g" \
    -e "s|__API_KEY__|${API_KEY//|/\\|}|g" \
    "${BOOTCFG_TEMPLATE}" \
    > "${FINAL_BOOTCFG}"

  echo "[INFO] Generated VyOS config.boot at ${FINAL_BOOTCFG}"
}

generate_seed_iso() {
  mkdir -p "${SEED_DIR}"
  rm -f "${SEED_ISO}"
  cp "${FINAL_BOOTCFG}" "${SEED_DIR}/config.boot"
  # The key of the guest's sshd on the management port, apart from the config.
  cp "${SSH_PUBLIC_KEY}" "${SEED_DIR}/authorized_keys"

  (
    cd "${SEED_DIR}"
    genisoimage \
      -output "${SEED_ISO}" \
      -volid cidata \
      -joliet \
      -rock \
      config.boot authorized_keys >/dev/null 2>&1
  )

  echo "[INFO] Generated seed ISO at ${SEED_ISO}"
}

create_ssh_qemu_wrapper() {
  # ssh into the guest over its virtio-serial port, where an sshd of its own
  # waits (kubendt-sshd-port): no firewall, route or ssh setting of the guest
  # can cut it. One master connection carries every call. It goes up under a
  # lock, the port takes one client, and a call never attaches by itself.
  # --attach only brings the connection up, for vyos_api.
  cat > /usr/local/bin/ssh_qemu <<EOF
#!/usr/bin/env bash
O=(-i "${SSH_PRIVATE_KEY}" -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o LogLevel=ERROR -o BatchMode=yes -o ConnectTimeout=5 -o ServerAliveInterval=3 -o ServerAliveCountMax=3 -o ControlPath=/run/ssh_qemu.ctl)
T="${USERNAME}@guest"
if ! ssh "\${O[@]}" -O check "\$T" 2>/dev/null; then
  flock -w 6 -o /run/ssh_qemu.lock bash -c 'T="\$1"; shift; ssh "\$@" -O check "\$T" 2>/dev/null || ssh "\$@" -o ProxyCommand=kubendt-port-connect -o ControlMaster=yes -o ControlPersist=300 -fN "\$T" </dev/null >/dev/null 2>/run/ssh_qemu.err' _ "\$T" "\${O[@]}" || {
    tail -n 1 /run/ssh_qemu.err >&2
    exit 255
  }
fi
[ "\${1:-}" = "--attach" ] && exit 0
exec ssh "\${O[@]}" -o ProxyCommand=false -o ControlMaster=no "\$T" "\$@"
EOF

  chmod +x /usr/local/bin/ssh_qemu
  echo "[INFO] Created helper command: /usr/local/bin/ssh_qemu"
}

create_vyos_api_wrapper() {
  # vyos_api <endpoint> [json-data]: POST to the guest's HTTP API, print the raw
  # body. The request is made inside the guest, on the socket the API daemon
  # listens on, so it needs no way in through the guest's network. curl fails
  # on HTTP >= 400 keeping the error JSON visible, so failed commits surface
  # as failed execs. --max-time stays under the 30s exec deadline.
  cat > /usr/local/bin/vyos_api <<EOF
#!/usr/bin/env bash
ep="\$1"; shift || true
data="\${1:-{\}}"
# The backend sends a request again only when nothing got to the API, so a
# guest that is not there is told apart before anything is sent, and said as
# curl says nobody listening. A connection lost under the request is not.
if ! ssh_qemu --attach 2>/dev/null; then
  echo "curl: (7) the guest does not answer on its port" >&2
  exit 7
fi
printf '%s' "\${data}" | ssh_qemu curl -sS --fail-with-body --max-time 25 --unix-socket /run/api.sock \\
  -F "'data=<-'" -F "key=\$(cat ${API_KEY_FILE})" "\$(printf '%q' "http://localhost/\${ep}")"
rc=\$?
# The API daemon gone with no answer at all, which the nginx that used to sit
# in front said as a 502, and the backend sends again for. An answer cut half
# way is not that.
case "\$rc" in
  52)
    echo "the guest's API daemon went away with the request unanswered (502 Bad Gateway)" >&2
    exit 22
    ;;
  255)
    echo "vyos_api: the way to the guest was lost with the request sent, it may have been applied" >&2
    ;;
esac
exit "\$rc"
EOF

  chmod +x /usr/local/bin/vyos_api
  echo "[INFO] Created helper command: /usr/local/bin/vyos_api"
}

# A container that starts again in the same pod finds the pod's addresses
# gone, they went into the first guest's config, and would boot a router with
# no links that still answers Ready. The mark lives in the pod's network
# namespace, so only a new pod starts clean.
if [[ "$(cat /sys/class/net/lo/ifalias 2>/dev/null)" == "${GUEST_MARK}" ]]; then
  echo "[ERROR] This pod already started a guest once and gave it the pod's addresses, so a second start would boot a router with no links." >&2
  echo "[ERROR] Recreate the pod: Restart in KubeNDT, or kubectl delete pod ${POD_NAME}." >&2
  exit 1
fi

write_ssh_private_key
write_api_key
create_ssh_qemu_wrapper
create_vyos_api_wrapper

# The guest writes to a thin overlay of the image's disk, which stays shared
# and read-only: opening the image's own file for writing made every pod copy
# it whole. cache=unsafe: the overlay is ephemeral (discarded on pod restart),
# so skip host fsyncs for faster boot and commits.
mkdir -p "${WORKDIR}"
rm -f "${DISK}"
qemu-img create -q -f qcow2 -b "${IMAGE}" -F qcow2 "${DISK}"

QEMU_ARGS=(
  -enable-kvm
  -m "${RAM_MB}"
  -smp "${CPU_CORES}"
  -cpu host
  -drive "file=${DISK},if=virtio,format=qcow2,cache=unsafe"
  -nographic
  -serial mon:stdio
  -nic none
  -qmp "unix:${QMP_SOCKET},server=on,wait=off"
  -device "virtio-serial-pci,id=kubendt-serial,bus=pci.0,addr=0x1f"
  -chardev "socket,id=kubendt-ssh,path=${SSH_PORT_SOCKET},server=on,wait=off"
  -device "virtserialport,chardev=kubendt-ssh,name=org.kubendt.ssh.0"
)

# Determine the number of dataplane interfaces this pod is expected to have.
# kubendt writes per-pod expected counts into the kubendt-internal-iface-counts
# ConfigMap, mounted read-only at /etc/kubendt/iface-counts/. If the file for
# THIS pod is present we wait deterministically until that many data ifaces
# are visible; otherwise we fall back to the legacy fixed sleep so the image
# stays usable in environments that don't (yet) ship the ConfigMap.
#
# The kubelet projection of a ConfigMap volume is refreshed asynchronously,
# so for brand-new pods created during a scale-up the per-pod key may not
# materialize on disk the instant the entrypoint starts. We poll briefly
# for the file before deciding it's truly absent.
IFACE_COUNTS_FILE="/etc/kubendt/iface-counts/${POD_NAME}"
IFACE_FILE_WAIT_MAX="${IFACE_FILE_WAIT_MAX:-30}"
waited_file=0
while [[ ! -r "${IFACE_COUNTS_FILE}" ]] && (( waited_file < IFACE_FILE_WAIT_MAX )); do
  sleep 1
  waited_file=$((waited_file + 1))
done

if [[ -r "${IFACE_COUNTS_FILE}" ]]; then
  if (( waited_file > 0 )); then
    echo "[INFO] ${IFACE_COUNTS_FILE} appeared after ${waited_file}s (kubelet projection sync)"
  fi
  EXPECTED_IFACES="$(cat "${IFACE_COUNTS_FILE}" 2>/dev/null | tr -d '[:space:]')"
  if [[ "${EXPECTED_IFACES}" =~ ^[0-9]+$ ]]; then
    echo "[INFO] Expected dataplane interface count for ${POD_NAME}: ${EXPECTED_IFACES} (from ConfigMap)"
    IFACE_WAIT_MAX="${IFACE_WAIT_MAX:-60}"
    waited=0
    while (( waited < IFACE_WAIT_MAX )); do
      cur_count=$(get_data_ifaces | wc -l)
      if (( cur_count >= EXPECTED_IFACES )); then
        echo "[INFO] Dataplane interfaces ready: ${cur_count} present (>= ${EXPECTED_IFACES} expected) after ${waited}s"
        break
      fi
      sleep 1
      waited=$((waited + 1))
    done
    if (( waited >= IFACE_WAIT_MAX )); then
      cur_count=$(get_data_ifaces | wc -l)
      echo "[WARN] Timed out after ${IFACE_WAIT_MAX}s waiting for ${EXPECTED_IFACES} ifaces (have ${cur_count}). Continuing anyway."
    fi
  else
    echo "[WARN] ${IFACE_COUNTS_FILE} contents not a number (${EXPECTED_IFACES@Q}), falling back to fixed 5s settle sleep"
    sleep 5
  fi
else
  echo "[WARN] ${IFACE_COUNTS_FILE} did not appear within ${IFACE_FILE_WAIT_MAX}s; falling back to fixed 5s settle sleep"
  sleep 5
fi

DATA_IFACES=()
while IFS= read -r line; do
  [[ -n "${line}" ]] && DATA_IFACES+=("${line}")
done < <(get_data_ifaces)

capture_eth0

echo "[INFO] Found dataplane interfaces: ${DATA_IFACES[*]:-<none>}"
echo "[INFO] ssh_qemu and vyos_api reach the guest by its virtio-serial port (${SSH_PORT_SOCKET})"
echo "[INFO] VyOS user: ${USERNAME}"
echo "[INFO] Nameservers: ${NAMESERVERS}"

mkdir -p "${WORKDIR}"
rm -rf "${SEED_DIR}"
mkdir -p "${SEED_DIR}"

INTERFACES_TMP="$(mktemp)"
NAMESERVERS_TMP="$(mktemp)"
ETH0_TMP="$(mktemp)"
ROUTE_TMP="$(mktemp)"

ENCRYPTED_PASSWORD="$(mkpasswd -m sha-512 -R 656000 -S iQooHUXD1YCIzFZw "${PASSWORD}")"

# From here the pod's addresses move into the guest's config.
ip link set dev lo alias "${GUEST_MARK}"

generate_eth0_block "${ETH0_TMP}"
generate_interfaces_block "${INTERFACES_TMP}"
generate_nameservers_block "${NAMESERVERS_TMP}"
generate_default_route_block "${ROUTE_TMP}"
generate_boot_config "${INTERFACES_TMP}" "${NAMESERVERS_TMP}" "${ETH0_TMP}" "${ROUTE_TMP}"

rm -f "${INTERFACES_TMP}" "${NAMESERVERS_TMP}" "${ETH0_TMP}" "${ROUTE_TMP}"

# Hand the cluster IP over to the guest. The container keeps only loopback,
# which is all that kubectl exec needs.
if [[ -n "${ETH0_MAC}" ]]; then
  ip route del default dev eth0 2>/dev/null || true
  remove_iface_addr eth0 "${ETH0_IPV4}"
fi

echo "[INFO] Generated interface bindings:"
grep -A10 -B0 '^    ethernet ' "${FINAL_BOOTCFG}" || true

generate_seed_iso

QEMU_ARGS+=(
  -drive "file=${SEED_ISO},format=raw,media=cdrom,readonly=on"
)

REWIRE_PAIRS=""

# PCI layout, fixed so a NIC always sits at the same slot. VyOS binds each
# name to a slot from the hw-id lines of the config, which kubendt-seed puts
# on the disk before the guest names anything:
#   0x05        eth0 passthrough
#   0x06..0x1e  data NICs, which caps them at 25
#   0x1f        the controller of the management port
if [[ -n "${ETH0_MAC}" ]]; then
  echo "[INFO] Wiring eth0 <-> tap0 (cluster passthrough)"
  echo "[INFO] eth0 MAC: ${ETH0_MAC}"
  echo "[INFO] eth0 PCI addr: 0x5"

  wire_iface_to_tap "eth0" "tap0"

  REWIRE_PAIRS="eth0:tap0 "

  QEMU_ARGS+=(
    -netdev "tap,id=net-eth0,ifname=tap0,script=no,downscript=no"
    -device "${NIC_MODEL},netdev=net-eth0,id=nic-eth0,mac=${ETH0_MAC},bus=pci.0,addr=0x5"
  )
fi

tap_idx=0
for eth_if in "${DATA_IFACES[@]}"; do
  tap_idx=$((tap_idx + 1))
  # Tap name uses the same numeric suffix as the eth it bridges, so that
  # `tc filter show dev tap923` is self-explanatory and the eth↔tap mapping
  # is obvious in logs (eth2↔tap2, eth923↔tap923). tap_idx stays sequential
  # for the PCI slot.
  # Assumes ^eth\d+$, true for every QEMU driver today (VyOS). If a future
  # QEMU driver allows arbitrary names this needs a fallback.
  tap_if="tap${eth_if#eth}"
  guest_mac="$(get_iface_mac "${eth_if}")"
  pci_addr="$(qemu_pci_addr_for_iface "${tap_idx}")"

  echo "[INFO] Wiring ${eth_if} <-> ${tap_if}"
  echo "[INFO] ${eth_if} MAC: ${guest_mac}"
  echo "[INFO] ${eth_if} PCI addr: ${pci_addr}"

  wire_iface_to_tap "${eth_if}" "${tap_if}"

  if [[ -n "${LINK_MTU}" ]] && ! is_uplink_iface "${eth_if}"; then
    # A VXLAN end born below the value refuses it; the backend's pass settles that.
    ip link set dev "${eth_if}" mtu "${LINK_MTU}" 2>/dev/null \
      || echo "[WARN] ${eth_if} refused mtu ${LINK_MTU}, the backend's MTU pass will settle it"
    ip link set dev "${tap_if}" mtu "${LINK_MTU}" 2>/dev/null || true
  fi

  REWIRE_PAIRS="${REWIRE_PAIRS}${eth_if}:${tap_if} "

  # The NIC and its backend are named after the interface, as kubendt-hotplug
  # names the ones it adds, so one the guest booted with can be removed too.
  QEMU_ARGS+=(
    -netdev "tap,id=net-${eth_if},ifname=${tap_if},script=no,downscript=no"
    -device "${NIC_MODEL},netdev=net-${eth_if},id=nic-${eth_if},mac=${guest_mac},bus=pci.0,addr=${pci_addr}"
  )
done

# Drop a tiny helper the backend can invoke after a peer restart to refresh
# our pod-side TC redirects. Idempotent: deletes any stale qdiscs/filters
# on each eth/tap and re-installs the L2-passthrough mirred pair against
# whatever the current ifindex is.
#
# Necessary because meshnet can occasionally recreate the peer end of a
# veth/vxlan device with a new ifindex (e.g. on a worker node change for
# the peer pod). When that happens, our pre-existing TC rules keep
# pointing at the dead ifindex and silently drop traffic. Re-running this
# script reattaches them against the live ifindex without restarting QEMU.
# The pairs live in a file, kubendt-hotplug keeps it current as NICs come
# and go.
rm -f "${QMP_SOCKET}"
: > "${REWIRE_PAIRS_FILE}"
for pair in ${REWIRE_PAIRS}; do
  echo "${pair}" >> "${REWIRE_PAIRS_FILE}"
done
cat > /usr/local/bin/kubendt-rewire-tc <<EOF
#!/bin/sh
set -e
PAIRS="\$(cat ${REWIRE_PAIRS_FILE})"
for pair in \$PAIRS; do
    eth=\${pair%:*}
    tap=\${pair#*:}
    [ -d /sys/class/net/\$eth ] || continue
    [ -d /sys/class/net/\$tap ] || continue
    tc qdisc del dev \$eth ingress 2>/dev/null || true
    tc qdisc del dev \$tap ingress 2>/dev/null || true
    tc qdisc add dev \$eth ingress
    tc qdisc add dev \$tap ingress
    tc filter add dev \$eth parent ffff: protocol all u32 \\
        match u8 0 0 action mirred egress redirect dev \$tap
    tc filter add dev \$tap parent ffff: protocol all u32 \\
        match u8 0 0 action mirred egress redirect dev \$eth
    echo "kubendt-rewire-tc: \$eth <-> \$tap re-wired"
done
EOF
chmod +x /usr/local/bin/kubendt-rewire-tc
echo "[INFO] Generated /usr/local/bin/kubendt-rewire-tc with pairs: ${REWIRE_PAIRS}"

echo "[INFO] Seed ISO attached to QEMU as CD-ROM: ${SEED_ISO}"

if [[ -r "${FINAL_BOOTCFG}" ]]; then
  echo "[INFO] Generated config present at ${FINAL_BOOTCFG}"
else
  echo "[ERROR] Failed to generate ${FINAL_BOOTCFG}"
  exit 1
fi

echo "[INFO] Launching QEMU..."
exec "${QEMU_BIN}" "${QEMU_ARGS[@]}"