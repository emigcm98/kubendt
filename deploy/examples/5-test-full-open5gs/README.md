# 5-test-full-open5gs

Full Open5GS 5G Core deployment with a simulated RAN and three UEs using UERANSIM, validating end-to-end 5G connectivity with KubeNDT:

- All 5GC control-plane network functions (AMF, SMF, NRF, SCP, AUSF, UDM, UDR, PCF)
- User Plane Function (UPF) with TUN interfaces for UE traffic
- MongoDB as the subscriber data store (UDSF node), with a `readiness` command that makes the node Ready only when `mongod` answers, so the subscriber import of step 11 never runs too early
- Open5GS Web UI for subscriber management
- UERANSIM gNB (`gnb-0`) connected to the host's external network (labeled "External Network" in the topology), N2/N3 traffic reaches AMF and UPF through the routed core network
- Three UERANSIM UEs (`ue-0` to `ue-2`), each a subscriber of its own, sharing the air with the gNB through a wireless segment (`air-0`, a bridge drawn as the air, its four links of kind `radio`); each establishes a 5G PDU session and routes all traffic through `uesimtun0`
- Multi-segment routed network with internet access via SNAT

## Table of Contents

- [Prerequisites](#prerequisites)
- [Topology Overview](#topology-overview)
- [IP Addressing Summary](#ip-addressing-summary)
- [Files In This Folder](#files-in-this-folder)
- [Notable Characteristics](#notable-characteristics)
- [Step-By-Step (UI)](#step-by-step-ui)
- [Troubleshooting](#troubleshooting)

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 22 |
| Memory | Up to about 900 MiB |
| CPU | Up to about 1.5 cores |
| Images | All public, pulled when it deploys |
| Licences | None |
| Cluster | `/dev/net/tun` on the workers, a worker interface on an external network for the gNB and the edge router, KubeNDT Meshnet for its link kinds, and internet from the pods for step 10 |

## Topology Overview

![Topology](../../../doc/images/tests/5-test-full-open5gs.png)

Nodes deployed:

| Node | Driver | Image | Replicas | Role |
| --- | --- | --- | --- | --- |
| `amf` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Access and Mobility Management Function |
| `smf` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Session Management Function |
| `nrf` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Network Repository Function |
| `scp` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Service Communication Proxy |
| `ausf` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Authentication Server Function |
| `udm` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Unified Data Management |
| `udr` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Unified Data Repository |
| `pcf` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Policy Control Function |
| `udsf` | `HostDriver` | `mongo:8.0` | 1 | MongoDB (subscriber data store) |
| `upf` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | User Plane Function |
| `webui` | `HostDriver` | `ghcr.io/herlesupreeth/docker_open5gs:master` | 1 | Open5GS Web UI |
| `gnb` | `HostDriver` | `gradiant/ueransim:3.3.0` | 1 | UERANSIM gNB, N2/N3 on the host external network, its radio side on `air-0` |
| `ue` | `HostDriver` | `gradiant/ueransim:3.3.0` | 3 | UERANSIM UEs, each registers with its own IMSI (the pod's ordinal added to `MSISDN`) and establishes a PDU session |
| `air` | `LinuxSwitchDriver` | `alpine:3.24.2` | 1 | The wireless segment: one bridge joining the gNB's radio side and the three UEs |
| `switch` | `LinuxSwitchDriver` | `alpine:3.24.2` | 4 | Linux bridges: `switch-0` control plane, `switch-1` N4 (SMF–UPF), `switch-2` UPF uplink, `switch-3` WebUI |
| `edge-router` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | 1 | Edge router with the external uplink and the WebUI DNAT |
| `inet-router` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | 1 | Internet gateway (SNAT) |

Each node names its driver, which gives its type, and each host the icon the graph draws it with (`icon`, one of `GET /network/node-icons`).

The links to `air` are of kind `radio`, which draws them as radio and gives them no speed of their own. It needs KubeNDT Meshnet with link kinds (`supported` in `GET /network/link-kinds`); on another Meshnet drop the `kind` fields of the topology file.

Network segments:

| Segment | Subnet | Purpose |
| --- | --- | --- |
| Control plane | `10.5.0.0/24` | All 5GC NFs + MongoDB, gateway `edge-router-0 eth2` (`.1`) |
| N4 / UPF control | `10.5.1.0/24` | SMF–UPF N4 interface, `switch-1`, gateway `edge-router-0 eth3` (`.1`) |
| UPF uplink | `10.5.2.0/24` | UPF `eth2` (`.10`) toward `inet-router-0 eth1` (`.1`), UE data path |
| WebUI | `10.5.3.0/24` | `webui-0` (`.10`), gateway `edge-router-0 eth4` (`.1`) |
| Router interconnect | `10.5.254.0/30` | `edge-router-0 eth5` (`.1`) ↔ `inet-router-0 eth2` (`.2`) |
| External uplink | `10.208.x.x/16` | `edge-router-0 eth1` and `gnb-0 eth1`, **host external network** (the physical underlay the K8s nodes are connected to; labeled "External Network" in the topology, subnet and gateway are environment-specific) |
| Radio | `10.6.0.0/24` | `gnb-0 eth2` (`.1`) and `ue-0` to `ue-2` (`.2` to `.4`) on `air-0`, UERANSIM's simulated radio |
| UE internet pool | `192.168.10.0/24` | Allocated by UPF via `ogstun` TUN interface |

## IP Addressing Summary

| Node | Interface | IP |
| --- | --- | --- |
| `amf-0` | `eth1` | `10.5.0.10/24` |
| `smf-0` | `eth1` | `10.5.0.11/24` |
| `nrf-0` | `eth1` | `10.5.0.12/24` |
| `scp-0` | `eth1` | `10.5.0.13/24` |
| `ausf-0` | `eth1` | `10.5.0.14/24` |
| `udm-0` | `eth1` | `10.5.0.15/24` |
| `udr-0` | `eth1` | `10.5.0.16/24` |
| `pcf-0` | `eth1` | `10.5.0.17/24` |
| `udsf-0` (MongoDB) | `eth1` | `10.5.0.18/24` |
| `upf-0` | `eth1` (N4) | `10.5.1.10/24` |
| `upf-0` | `eth2` (uplink) | `10.5.2.10/24` |
| `webui-0` | `eth1` | `10.5.3.10/24` |
| `gnb-0` | `eth1` (host external network / N2-N3) | `10.208.11.103/16` (lab-specific) |
| `gnb-0` | `eth2` (radio) | `10.6.0.1/24` |
| `ue-0` | `eth1` (radio) | `10.6.0.2/24` |
| `ue-1` | `eth1` (radio) | `10.6.0.3/24` |
| `ue-2` | `eth1` (radio) | `10.6.0.4/24` |
| `edge-router-0` | `eth1` (external) | lab-specific (`10.208.x.x/16`) |
| `edge-router-0` | `eth2` | `10.5.0.1/24` |
| `edge-router-0` | `eth3` | `10.5.1.1/24` |
| `edge-router-0` | `eth4` | `10.5.3.1/24` |
| `edge-router-0` | `eth5` | `10.5.254.1/30` |
| `inet-router-0` | `eth1` | `10.5.2.1/24` |
| `inet-router-0` | `eth2` | `10.5.254.2/30` |

## Files In This Folder

- `topology-network-test-big.json`: network inventory and links
- `network_conf.json`: post-deploy actions (IP assignment, default routes, SNAT, DNAT, static routes)
- `subscriber_conf.json`: registers the three UE subscribers (IMSI, key, OPC, slice/APN) in MongoDB via a `custom` action against `udsf-0`. Applied after `network_conf.json` and before the UE attaches; persisted in the operation history so it is replayed automatically if MongoDB restarts (see [Register a subscriber](#11-register-a-subscriber-in-the-webui)).
- `open5gs_files.zip`: archive with all configuration and init scripts that must be uploaded to the Namespace File Manager before importing the topology

### Contents of `open5gs_files.zip`

Every NF's `commands` wait for the address of `eth1` before running the init script: the daemons bind to that address, and Meshnet may wire the link a few seconds after the container starts, which showed as NFs exiting with code 255 and restarting once.

When extracted (or imported via the File Manager zip upload), the following structure is created:

```
open5gs_init.sh          ← common init script, mounted into every NF node
ip_utils.py              ← IP helper used by SMF and UPF init scripts
amf/
  amf.yaml
  amf_init.sh
smf/
  smf.yaml
  smf_init.sh
nrf/
  nrf.yaml
  nrf_init.sh
scp/
  scp.yaml
  scp_init.sh
ausf/
  ausf.yaml
  ausf_init.sh
udm/
  udm.yaml
  udm_init.sh
  curve25519-1.key
  secp256r1-2.key
udr/
  udr.yaml
  udr_init.sh
pcf/
  pcf.yaml
  pcf_init.sh
upf/
  upf.yaml
  upf_init.sh
  tun_if.py
webui/
  webui_init.sh
gnb/
  gnb.yaml              ← gNB config template (envsubst variables)
  gnb_init.sh           ← waits for host external network IP on eth1, then starts nr-gnb
ue/
  ue.yaml               ← UE config template (envsubst variables)
  ue_init.sh            ← waits for gNB, starts nr-ue with retry loop
```

Each NF node mounts its own `<nf>.yaml` and `<nf>_init.sh` from the corresponding subfolder, plus `open5gs_init.sh` (and `ip_utils.py` where needed) from the root. All paths referenced in `topology-network-test-big.json` are relative to the namespace file root, so the structure above must be preserved exactly.

## Notable Characteristics

- All 5GC network functions use the `ghcr.io/herlesupreeth/docker_open5gs:master` image. That repository publishes no version tags, so the exact digest a run used is worth recording when results matter (`kubectl get pods -o jsonpath='{.items[*].status.containerStatuses[*].imageID}'`). Each NF is configured via environment variables (IPs, MCC/MNC, etc.) and its own YAML config file, both provided at deploy time.
- `udsf-0` runs MongoDB and acts as the data store for UDR and PCF. It is named `udsf` to fit the topology naming convention but it is a plain MongoDB instance.
- `udm-0` consumes two keys (`udm/curve25519-1.key`, `udm/secp256r1-2.key`) used by Open5GS to decrypt the SUCI sent by the UE during 5G registration. The topology JSON declares these two mounts with `"sensitive": true`, so they are materialised as `Secret`s instead of `ConfigMap`s. Other Open5GS files stay as ConfigMaps.
- `upf-0` requires the `/dev/net/tun` device to create TUN interfaces (`ogstun` for internet APN, `ogstun2` for IMS APN). The node spec includes a device mount for this.
- `inet-router-0` provides internet access for UE data traffic: it has SNAT enabled on `eth0` (the K8s network interface) and static routes pointing UE subnets toward `upf-0`. UE packets exit via `inet-router-0`'s default K8s route.
- `edge-router-0` and `gnb-0` each have one interface connected to the **host's external network** (labeled "External Network" in the topology). This is the physical underlay network that the Kubernetes worker nodes are connected to, the reference lab uses addresses in the `10.208.0.0/16` range. In your environment the subnet and gateway will differ. The two `replace_ip` entries, the gateway of `gnb-0` and the `10.208.0.0/16` route of `inet-router-0` in `network_conf.json` must be updated accordingly.
- `edge-router-0` additionally exposes the WebUI externally via a DNAT rule: external TCP `9999` is forwarded to `webui-0` (`10.5.3.10:9999`), on the uplink `eth1` and on the pod's own `eth0`, the second for the router's port opened on the workers.
- The topology declares that port on `edge-router` (`"expose": [{ "port": 9999 }]`), so the deploy opens it on the workers. A declared port is opened on every replica of its node, which is why the two routers are nodes of their own and not two replicas of one.
- The Open5GS WebUI runs on `webui-0` port `9999`. After deployment it is reachable through a worker by the port the topology declares on `edge-router` (step 9), at `http://<edge-router-0-external-ip>:9999` from the physical network, or directly at `http://10.5.3.10:9999` from any node on the `10.5.3.0/24` segment.
- Default MCC/MNC is `999/30`, TAC `1`. These values are set as environment variables in the topology file and can be adjusted before importing.
- FRR routers run `quay.io/frrouting/frr:10.7.1` with no startup command: the `FRRRouterDriver` enables the routing daemons and creates the files vtysh expects before the image's own init (`watchfrr` under `tini`) starts FRR, and `iptables`, which the NAT actions need and the image does not ship, runs from the pod's toolbox. A router is Ready only when zebra and the enabled daemons answer on their vty socket.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `open5gs` or any name you prefer).

### 2. Upload files to the Namespace File Manager

Go to the **Namespace File Manager** for the namespace.

Use the **Import** button and select `open5gs_files.zip`. This will extract the entire directory tree into the namespace file storage, preserving the folder structure described in [Files In This Folder](#files-in-this-folder).

Verify that the root-level files (`open5gs_init.sh`, `ip_utils.py`) and all NF subfolders (`amf/`, `smf/`, `upf/`, etc.) appear in the file list.

> These files must exist **before** importing the topology. They are mounted into nodes at creation time. If any file is missing, the affected node will fail to start.

The UDM keys (`udm/curve25519-1.key`, `udm/secp256r1-2.key`) are declared with `"sensitive": true` in the topology JSON, so on import they are automatically backed by Kubernetes `Secret` resources. After deploy you can verify with:

```bash
kubectl get secret    -n <namespace> kubendt-secret-file-udm-curve25519-1-key
kubectl get secret    -n <namespace> kubendt-secret-file-udm-secp256r1-2-key
kubectl get configmap -n <namespace> kubendt-file-udm-curve25519-1-key
```

The Secret commands should return `Opaque` Secrets; the ConfigMap should return `NotFound`.

### 3. Import topology

- Click **Import topology**.
- Select `topology-network-test-big.json`.
- Wait until all nodes reach `Running` state. NF nodes run multi-step init scripts that take longer than typical containers, allow 30–60 seconds after the pod shows `Running` for the process inside to complete.
- Optionally arrange and save the layout with **Save layout**.

The topology asks for a port of `edge-router` opened on the workers, which by default only an admin of the platform may do (`KUBENDT_EXPOSE_PORTS`). Any other account gets the import refused with `EXPOSE_REFUSED`: delete the `expose` block of `edge-router` and import again, the other two ways to the WebUI of step 9 work without it.

### 4. Edit `network_conf.json` for your environment

Three entries contain lab-specific IPs that must be adjusted before applying:

- `edge-router-0`: `replace_ip` on `eth1` → set the correct IP for `edge-router-0` on the host external network (default: `10.208.11.101/16`).
- `gnb-0`: `replace_ip` on `eth1` → set the correct IP for `gnb-0` on the host external network (default: `10.208.11.103/16`). The `set_default_route` gateway (`10.208.11.101`) must point to `edge-router-0`'s external IP, this is the path N2/N3 traffic uses to reach AMF and UPF.
- `inet-router-0`: `add_static_route` to `10.208.0.0/16` via `10.5.254.1` → set `dst_cidr` to your external subnet. It is the route `upf-0` answers `gnb-0` by.

`edge-router-0`'s own default route points to `inet-router-0` (`10.5.254.2`), which translates outbound traffic on its Kubernetes interface, so it does not depend on your physical gateway.

### 5. Apply network configuration

- Click **Load network conf** and select `network_conf.json`.
- Confirm all actions succeed. This applies:
  - Linux bridges on the four switches and on `air-0`
  - External IP on `edge-router-0 eth1`, DNAT TCP 9999 → `webui-0` on `eth1` and `eth0`, default route via `inet-router-0` (`10.5.254.2`)
  - SNAT on `inet-router-0 eth0`, static routes for 5GC subnets and `192.168.10.0/24`
  - Default routes on all NF nodes toward `edge-router-0`
  - Default route on `upf-0` toward `inet-router-0`, plus static routes back to the control-plane and WebUI subnets
  - Default route on `webui-0` toward `edge-router-0`

### 6. Validate control-plane reachability

Open a shell on `amf-0` and ping other NFs on the control-plane switch:

```bash
ping -c 3 10.5.0.12   # NRF
ping -c 3 10.5.0.18   # MongoDB
```

Open a shell on `smf-0` and ping UPF:

```bash
ping -c 3 10.5.1.10   # UPF N4 interface
```

### 7. Validate UPF TUN interfaces

Open a shell on `upf-0` and check that the TUN interfaces were created by the init script:

```bash
ip link show ogstun
ip link show ogstun2
```

Both should be in `UP` state with an address from `192.168.10.0/24` and `192.168.20.0/24` respectively.

### 8. Validate NF registration via NRF

Open a shell on `nrf-0` and query the NRF REST API to check which NFs have registered:

```bash
curl -s --http2-prior-knowledge http://10.5.0.12:7777/nnrf-nfm/v1/nf-instances | python3 -m json.tool
```

Expected: one `nf-instances/<id>` link per registered NF (AMF, SMF, SCP, AUSF, UDM, UDR, PCF). The UPF has no SBI and does not register. The SBI speaks HTTP/2 without TLS, so plain `curl` gets an empty reply and `--http2-prior-knowledge` is required.

Alternatively, open the WebUI (step 9) which shows all registered NFs in the dashboard.

### 9. Access the Open5GS Web UI

The WebUI is reachable in three ways:

**Through a worker**, by the port the topology declares on `edge-router` and the deploy opened on the cluster's nodes: open the panel of `edge-router-0`, tab **State**, and look under **Exposed ports**. The row of `9999/tcp` shows the worker's address and the port the cluster picked, a link that opens the WebUI. The DNAT on the router's `eth0` forwards it to `webui-0`. The port has no login of KubeNDT's in front of it, and **close** on its row takes it away.

**From the physical network** (via DNAT on `edge-router-0`'s uplink):

```
http://<edge-router-0-external-ip>:9999
```

**From inside the lab** (directly from `webui-0`'s subnet):

```
http://10.5.3.10:9999
```

Default credentials: `admin` / `1423`. Log in and verify the dashboard shows the core as operational. You can also add subscriber entries here (IMSI, key, OPC) in preparation for attaching a UE.

### 10. Validate internet path (requires internet access from the cluster network)

From a shell on any NF node, test that the default route through `edge-router-0` and back via `inet-router-0` reaches the internet:

```bash
ping -c 3 8.8.8.8
```

Expected: replies routed via `edge-router-0 → inet-router-0 (SNAT) → internet`.

## RAN and UE, UERANSIM

### 11. Register a subscriber in the WebUI

Before the UEs attach, their IMSIs must be registered in MongoDB. There are two ways to do this:

#### Option A, Automatic via KubeNDT (recommended)

Click **Load network conf** and select `subscriber_conf.json` from this folder.

This uses the `custom` action type to run a `mongosh` command directly in the `udsf-0` (MongoDB) pod. The operation is persisted in history so it is re-applied automatically if the pod restarts.

Each UE adds its ordinal to `MSISDN`, so the three are `999300000000001`, `999300000000002` and `999300000000003`. If you changed `MCC`, `MNC` or `MSISDN` in the topology file, or the UEs' replicas, update the IMSIs in `subscriber_conf.json` accordingly: `IMSI = MCC + MNC + MSISDN + ordinal`.

| Field               | Value                                                       |
| ------------------- | ----------------------------------------------------------- |
| IMSI                | `999300000000001`, `999300000000002` and `999300000000003`  |
| Subscriber Key (Ki) | `465B5CE8B199B49FAA5F0A2EE238A6BC`                          |
| OPc                 | `E8ED289DEBA952E4283B54E88E6183CA`                          |
| APN / DNN           | `internet`                                                  |
| SST                 | `1` (no SD)                                                 |

#### Option B, Manual via Web UI

Open the WebUI as in [step 9](#9-access-the-open5gs-web-ui) and log in with `admin` / `1423`.

Create a new subscriber with the same values shown in the table above.

If you changed `MCC`, `MNC` or `MSISDN` in the topology file, update the IMSI accordingly: `IMSI = MCC + MNC + MSISDN`.

### 12. gNB and UE startup sequence

After `network_conf.json` is applied:

1. `gnb-0` waits for its external network IP to appear on `eth1` (set by the `replace_ip` action in `network_conf.json`), then starts `nr-gnb`. It establishes the NGAP connection to AMF (`10.5.0.10:38412`) and the GTP-U path to UPF.
2. Each UE waits for `gnb-0` (`10.6.0.1`) to respond to ping across `air-0`, then starts `nr-ue`. It performs 5G NAS registration and establishes a PDU session for APN `internet`.
3. Once its PDU session is up, `uesimtun0` appears on the UE with an IP from `192.168.10.0/24`. The init script immediately replaces the default route to use the tunnel.

If the UE cannot register (e.g. subscriber not yet in MongoDB, or gNB not yet connected to AMF), `nr-ue` is killed and restarted automatically every 30s.

To monitor startup:

```bash
kubectl logs -f gnb-0 -n <namespace>
kubectl logs -f ue-0 -n <namespace>
```

Expected final lines in `gnb-0` logs:

```
[sctp] [info] SCTP connection established
[ngap] [info] NG Setup procedure is successful
```

Expected final lines in `ue-0` logs:

```
[ue] PDU session established (uesimtun0 is up)
[ue] Default route -> uesimtun0
```

### 13. Validate 5G end-to-end connectivity

Open a shell on `ue-0`:

```bash
kubectl exec -it ue-0 -n <namespace> -- bash
```

**Check the tunnel interface and routing:**

```bash
ip addr show uesimtun0          # should have an IP from 192.168.10.0/24
ip route                        # default route should point to uesimtun0
```

**Ping by IP (tests GTP-U path through UPF and SNAT on inet-router-0):**

```bash
ping -c 3 8.8.8.8
```

**Ping by name (tests DNS resolution through the tunnel):**

```bash
ping -c 3 google.com
```

**HTTP connectivity:**

```bash
curl -s --max-time 5 https://httpbin.org/ip
```

The returned IP should be the external IP of `inet-router-0` (or your NAT gateway), not the UE's `192.168.10.x` address.

**Confirm traffic exits via the tunnel (not eth0):**

```bash
ping -c 1 -I uesimtun0 8.8.8.8   # explicit interface, must succeed
ping -c 1 -I eth0 8.8.8.8        # the pod's own interface, fails once the default route is on uesimtun0
```

## Troubleshooting

- **Import refused with `EXPOSE_REFUSED`**: the account may not open ports on the workers. Import as an admin, or without the `expose` block of `edge-router`.
- **NF node crash-loops or stays in `Init`**: the most common cause is a missing file in the Namespace File Manager. Verify all folders and files from the zip were imported correctly. Check the node logs (KubeNDT shell or `kubectl logs`) for the exact missing path.
- **UPF fails to create TUN interfaces**: `upf-0` requires the `/dev/net/tun` device. Verify the Kubernetes node has TUN capabilities and that the device mount appears in the pod spec. The init script logs will show a permission error if the device is unavailable.
- **NFs not registering with NRF**: check that `nrf-0` is `Running` and reachable at `10.5.0.12` from the other NF nodes. If the NRF came up after other NFs, those NFs may need to be restarted to retry registration.
- **WebUI not accessible externally**: verify the DNAT rules in the panel of `edge-router-0`, tab **State**, **NAT rules**. Through the uplink, also confirm `edge-router-0` has the correct external IP on `eth1`.
- **SMF cannot reach UPF over N4**: verify `upf-0 eth1` (`10.5.1.10`) is reachable from `smf-0` (`ping 10.5.1.10` from `smf-0`). The N4 link goes through `switch-1`.
- **UE data traffic does not reach internet after attach**: verify `inet-router-0` has static routes for `192.168.10.0/24` via `10.5.2.10` and that SNAT is active on `inet-router-0 eth0`. Also confirm `upf-0` has a default route via `10.5.2.1`.
- **gNB cannot connect to AMF (`NG Setup` never completes)**: verify that `gnb-0 eth1` has its external network IP assigned (`ip addr show eth1` on the pod), that the default route points to `edge-router-0` (e.g. `10.208.11.101`), and that `amf-0` is reachable from `gnb-0` (`ping 10.5.0.10`). AMF must be `Running` and its NGAP port `38412` must be open.
- **UE stuck at `PLMN selection failure` or `PLMN_NOT_ALLOWED`**: the subscriber IMSI is not registered in MongoDB, or the PLMN (MCC/MNC) in the UE config does not match the AMF. Verify the subscriber exists in the WebUI and that `MCC=999`, `MNC=30` match across AMF, gNB, and UE configs.
- **`uesimtun0` never appears on `ue-0`**: the PDU session failed. Check `ue-0` logs for NAS errors. Common causes: SMF cannot reach UPF over N4 (`ping 10.5.1.10` from `smf-0`), or UPF TUN interfaces are not up (`ip link show ogstun` on `upf-0`).
- **DNS resolution fails on `ue-0` after tunnel is up**: verify the default route is set to `uesimtun0` (`ip route` on `ue-0`). If the route is still via `eth0`, the init script may not have run yet, check the logs. You can also manually run `ip route replace default dev uesimtun0` from the pod shell.

> Last reviewed: 27 Dec 2026
