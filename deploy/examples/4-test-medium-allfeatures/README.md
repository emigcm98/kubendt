# 4-test-medium-allfeatures

Medium-scale scenario that exercises the most common KubeNDT features together in a single deployment:

- OSPF dynamic routing across three FRR routers
- iperf3 bandwidth testing (internal path and external via DNAT)
- BIND9 DNS server with a custom zone (`kubendt.local`)
- DNS configuration injected into user nodes
- Two nginx web servers (public DMZ and internal service network)
- Mounted config files on DNS server and web server nodes
- A stateful firewall on the edge router, with the DMZ on a leg of its own, and another in front of the services

## Table of Contents

- [Prerequisites](#prerequisites)
- [Topology Overview](#topology-overview)
- [DNS Zone (`kubendt.local`)](#dns-zone-kubendtlocal)
- [Files In This Folder](#files-in-this-folder)
- [Notable Characteristics](#notable-characteristics)
- [Step-By-Step (UI)](#step-by-step-ui)
- [Apply Traffic Shaping (TC)](#13-apply-traffic-shaping-tc-and-observe-bandwidth-drop)
- [Firewall](#14-firewall)
- [Troubleshooting](#troubleshooting)

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 18 |
| Memory | Up to about 250 MiB |
| CPU | Under half a core |
| Images | All public, pulled when it deploys |
| Licences | None |
| Cluster | A worker interface on an external network for the checks from outside, and internet from the pods for step 12 |

## Topology Overview

![Topology](../../../doc/images/tests/4-test-medium-allfeatures.png)

Nodes deployed:

| Node | Driver | Image | Replicas | Role |
| --- | --- | --- | --- | --- |
| `edge-router` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | 1 | Edge router: OSPF (originates the default route), SNAT on `eth0`, external uplink with DNAT on `eth1`, the DMZ on `eth3`, the firewall between them |
| `svc-router` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | 1 | Services router, OSPF, a firewall in front of the services |
| `room-router` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | 1 | User rooms router, OSPF |
| `core-sw` | `OpenVSwitchDriver` | `ghcr.io/emigcm98/kubendt-ovs:3.7.1` | 1 | Core switch, Open vSwitch |
| `dist-sw` | `OpenVSwitchDriver` | `ghcr.io/emigcm98/kubendt-ovs:3.7.1` | 1 | Distribution switch, Open vSwitch |
| `dmz-sw` | `LinuxSwitchDriver` | `alpine:3.24.2` | 1 | DMZ switch (Linux bridge) |
| `svc-sw` | `LinuxSwitchDriver` | `alpine:3.24.2` | 1 | Services switch (Linux bridge) |
| `room-sw` | `LinuxSwitchDriver` | `alpine:3.24.2` | 2 | Room switches (Linux bridge), one per room |
| `iperf-server` | `HostDriver` | `networkstatic/iperf3:latest` | 2 | iperf3 servers: `iperf-server-0` in the DMZ, `iperf-server-1` in the services network |
| `web-public` | `HostDriver` | `nginx:1.31.6-alpine` | 1 | Public web server in the DMZ |
| `web-internal` | `HostDriver` | `nginx:1.31.6-alpine` | 1 | Internal web server in the services network |
| `dns-server` | `HostDriver` | `internetsystemsconsortium/bind9:9.20` | 1 | BIND9 authoritative DNS for `kubendt.local` |
| `user` | `HostDriver` | `alpine:3.24.2` | 4 | End-user hosts, two per room |

Each node names its driver, which gives its type, and each host the icon the graph draws it with (`icon`, one of `GET /network/node-icons`).

Network segments:

| Segment | Subnet | Purpose |
| --- | --- | --- |
| OSPF backbone | `10.0.255.0/24` | `edge-router-0 eth2` `.254`, `svc-router-0 eth1` `.253`, `room-router-0 eth1` `.252` |
| DMZ | `10.0.254.0/24` | `edge-router-0 eth3` `.254`, `web-public-0 eth1` `.20`, `iperf-server-0 eth1` `.10` |
| Services network | `192.168.10.0/24` | `svc-router-0 eth2` `.1`, `iperf-server-1 eth1` `.10`, `dns-server-0 eth1` `.15`, `web-internal-0 eth1` `.20` |
| Room A | `192.168.0.0/24` | `room-router-0 eth2` `.1`, `user-0` `.10`, `user-1` `.11` |
| Room B | `192.168.1.0/24` | `room-router-0 eth3` `.1`, `user-2` `.10`, `user-3` `.11` |
| External uplink | `10.208.x.x/16` | `edge-router-0 eth1` (lab-specific) |

## DNS Zone (`kubendt.local`)

`dns-server-0` runs BIND9 with an authoritative zone for `kubendt.local`. Configured records:

| Hostname                     | A record        |
| ---------------------------- | --------------- |
| `ns1.kubendt.local`          | `192.168.10.15` |
| `dns-server.kubendt.local`   | `192.168.10.15` |
| `web-internal.kubendt.local` | `192.168.10.20` |
| `iperf-svc-1.kubendt.local`  | `192.168.10.10` |
| `web-public.kubendt.local`   | `10.0.254.20`   |
| `iperf-dmz-0.kubendt.local`  | `10.0.254.10`   |
| `svc-router.kubendt.local`   | `192.168.10.1`  |
| `room-router0.kubendt.local` | `192.168.0.1`   |
| `room-router1.kubendt.local` | `192.168.1.1`   |

All `user-*` nodes get the lab resolver with `set_dns` (nameserver `192.168.10.15`, search `kubendt.local`), which replaces the cluster DNS kubelet wrote. Appending the nameserver instead would resolve the lab zone on musl images only, which ask every server at once; on glibc the cluster DNS answers first with NXDOMAIN and that is final. Short names like `web-internal` resolve directly.

## Files In This Folder

- `topology-network-test-allfeatures.json`: network inventory and links
- `network_conf.json`: post-deploy actions (IP assignment, default routes, SNAT, DNAT, OSPF, DNS config for user nodes)
- `network_conf_firewall.json`: the firewall rules of `edge-router-0` and `svc-router-0`, then their policies (step 14)
- `files/`: ready-to-use content for all files that must exist in the Namespace File Manager before importing the topology

The `files/` directory has this structure:

```
files/
  dns/
    named.conf
    named.conf.options
    named.conf.local
    db.kubendt.local
  web_internal/
    index_internal.html
  web_public/
    index_public.html
```

These files are mounted into the corresponding nodes at deploy time:

| Namespace path | Mounted into | Purpose |
| --- | --- | --- |
| `web_public/index_public.html` | `web-public-0:/usr/share/nginx/html/index.html` | Public web page content |
| `web_internal/index_internal.html` | `web-internal-0:/usr/share/nginx/html/index.html` | Internal web page content |
| `dns/named.conf` | `dns-server-0:/etc/bind/named.conf` | BIND9 main config |
| `dns/named.conf.options` | `dns-server-0:/etc/bind/named.conf.options` | BIND9 options |
| `dns/named.conf.local` | `dns-server-0:/etc/bind/named.conf.local` | Zone declarations |
| `dns/db.kubendt.local` | `dns-server-0:/etc/bind/db.kubendt.local` | Zone data file |

> These files must exist in the Namespace File Manager **before** importing the topology. A file that is missing is not mounted: the deploy warns `mount_file_missing` and the node starts without it.

## Notable Characteristics

- Three FRR routers (`edge-router-0`, `svc-router-0`, `room-router-0`) form a full OSPF area 0 mesh over the `10.0.255.0/24` backbone. `edge-router-0` originates a default route (`ospf_originate_default`) so all nodes reach the internet via it.
- `edge-router-0 eth1` is the **external uplink**, labeled **"External Network"** in the topology. This interface connects the pod directly to the **host's external network**, the physical underlay that the Kubernetes worker nodes are connected to. The reference lab uses the `10.208.0.0/16` range; the IP assigned to it in `network_conf.json` must be adapted to your environment.
- `edge-router-0` has SNAT on `eth0`, the pod's Kubernetes interface, so every node reaches the internet through the cluster network, and two DNAT rules on the external uplink `eth1`:
  - TCP/UDP `5201` → `iperf-server-0` (`10.0.254.10:5201`) for external iperf3 tests.
  - TCP `80` → `web-public-0` (`10.0.254.20:80`) for external web access.
- The same web is forwarded on `eth0` too, TCP `80`, for the router's port opened on the workers in [step 11](#11-validate-external-web-access-via-dnat): a way in that needs no physical network.
- The DMZ hangs from `edge-router-0` alone, on `eth3` and a subnet of its own, so everything between the DMZ and the rest of the lab crosses the edge, where the firewall of step 14 decides. The edge announces the DMZ by OSPF with the interface passive, so no hello reaches the servers.
- The room, DMZ and services switches declare `LinuxSwitchDriver` and are Linux bridges, set up by `setup_bridge`. `core-sw-0` and `dist-sw-0` run the Open vSwitch image, whose entrypoint starts its daemons, and declare `OpenVSwitchDriver`, so the same `setup_bridge` goes through `ovs-vsctl` there.
- `iperf-server-*` nodes auto-start `iperf3 -s -p 5201` on boot. No manual server startup needed.
- DNS is fully functional after applying `network_conf.json`: `user-*` nodes can resolve `web-internal` and `web-public` by short name.
- The `dist-sw` to `room-router` backbone link declares `"delay": "10ms"` and `"bandwidth": "50mbit"` in the topology JSON. The platform applies them on both ends right after wiring the link and replays them after a restart, so every path from the rooms to the services network pays 20 ms of RTT and is capped at 50 Mbit/s. The link panel shows them as **Declared**, or on KubeNDT Meshnet as the shaping of each end, in its Interfaces tab. The same shaping can be applied later by hand, see [step 13](#13-apply-traffic-shaping-tc-and-observe-bandwidth-drop).
- FRR routers run `quay.io/frrouting/frr:10.7.1` with no startup command: the `FRRRouterDriver` enables the routing daemons and creates the files vtysh expects before the image's own init (`watchfrr` under `tini`) starts FRR, and `iptables`, which the NAT actions need and the image does not ship, runs from the pod's toolbox. A router is Ready only when zebra and the enabled daemons answer on their vty socket.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `allfeatures` or any name you prefer).

### 2. Upload files to the Namespace File Manager

Go to the **Namespace File Manager** and create the six files listed in the [Files In This Folder](#files-in-this-folder) section, replicating the folder structure.

The easiest approach is to create each file by hand:

- Click **New folder** to create `dns/`, `web_internal/`, and `web_public/`.
- Inside each folder, click **New file** and paste the content from the corresponding file in the `files/` directory of this example.

Alternatively, if the File Manager supports zip import, you can zip the `files/` directory and upload it directly.

> Files must exist **before** importing the topology because they are mounted at node creation time. A file that is missing is not mounted: the deploy warns `mount_file_missing` and the node starts without it.

### 3. Import topology

- Click **Import topology**.
- Select `topology-network-test-allfeatures.json`.
- Wait until all nodes reach `Running` state. The `dns-server-0` and `iperf-server-*` nodes may take a moment due to their startup commands.
- Optionally arrange and save the layout with **Save layout**.

### 4. Edit `network_conf.json` for your environment

- The `replace_ip` action for `edge-router-0 eth1` contains a lab-specific IP (`10.208.11.100/16`). Update it to match your physical network.
- `edge-router-0` keeps the default route of its pod (through the cluster network), so there is no upstream gateway to adapt.

### 5. Apply network configuration

- Click **Load network conf** and select `network_conf.json`.
- Confirm all actions succeed. This applies:
  - External IP and DNAT on `edge-router-0 eth1`, SNAT and the web's DNAT on its `eth0`
  - OSPF on all three routers
  - Default routes on `iperf-server-*`, `web-*`, `dns-server-0`, `user-*` nodes
  - DNS resolver (`192.168.10.15`) and search domain (`kubendt.local`) on `user-*` nodes

### 6. Validate OSPF

Open a shell on `edge-router-0` (use the **Shell** action) and run:

```bash
vtysh -c "show ip ospf neighbor"
```

Expected: `svc-router-0` and `room-router-0` both in `Full` state.

Check that the OSPF-learned routes cover all subnets:

```bash
vtysh -c "show ip route"
```

Expected OSPF (`O`) entries for `192.168.0.0/24`, `192.168.1.0/24`, `192.168.10.0/24`.

### 7. Validate web servers

**Internal web server**, from any `user-*` node:

```bash
wget -qO- http://web-internal
```

or with full hostname:

```bash
wget -qO- http://web-internal.kubendt.local
```

Expected: the HTML content from `web_internal/index_internal.html`.

**Public web server**, from any `user-*` node:

```bash
wget -qO- http://web-public.kubendt.local
```

Expected: the HTML content from `web_public/index_public.html`.

### 8. Validate DNS resolution

From any `user-*` node:

```bash
nslookup web-internal
nslookup iperf-svc-1
nslookup web-public
```

All should resolve without specifying the full domain, thanks to the `kubendt.local` search domain.

### 9. Validate iperf3, internal test

`iperf-server-1` is in the services network (`192.168.10.10`) and is reachable from `user-*` nodes via OSPF.

From any `user-*` node, install iperf3 and run:

```bash
apk add iperf3
iperf3 -c iperf-svc-1.kubendt.local -p 5201 -t 5
```

Expected: successful bandwidth test output. Using DNS keeps the command readable.

### 10. Validate iperf3, external DNAT test

`edge-router-0` forwards external TCP/UDP port `5201` to `iperf-server-0` (`10.0.254.10:5201`).

From a machine on the **physical network** (outside the cluster):

```bash
iperf3 -c <edge-router-0-external-ip> -p 5201 -t 5
```

Expected: successful test, traffic forwarded through the DNAT rule on `edge-router-0 eth1`.

To verify the DNAT rules are active, open the panel of `edge-router-0`, tab **State**, section **NAT rules**: the three port forwards on `eth1`, the one on `eth0` with the masquerade of what it sends in, and the masquerade on `eth0`. The router's shell opens FRR's container, which has no `iptables`; the rules live in the pod's network namespace and KubeNDT writes them from its toolbox.

### 11. Validate external web access via DNAT

The public web is published twice on `edge-router-0`, and both ways end at the same page, `web_public/index_public.html`.

**Through a worker**, with the router's port opened on the cluster's nodes:

- Open the panel of `edge-router-0`, tab **State**. Under **Exposed ports**, type `80` and press **Expose**.
- The row shows the worker's address and the port the cluster picked. Open it in the browser, or `curl http://<worker-ip>:<port>`.

The connection reaches the router's `eth0` on port 80 and the DNAT rule on `eth0` forwards it to `10.0.254.20:80`. A port opened this way has no login, so by default only an admin of the platform may open one (`KUBENDT_EXPOSE_PORTS`), and **close** on its row takes it away. Examples 5 and 12 declare theirs in the topology instead, and the deploy opens it.

**Through the physical network** (optional, needs the external uplink), from a machine on it:

```bash
curl http://<edge-router-0-external-ip>
```

Forwarded by the DNAT rule on `eth1`, TCP 80 → `10.0.254.20:80`. The worker that runs `edge-router-0` gets no answer: the uplink is a macvlan on that worker's interface, and a macvlan does not talk to its own parent. Any other machine that reaches the address does.

### 12. Validate internet access (requires internet access from the cluster network)

From any `user-*` node:

```bash
ping -c 3 8.8.8.8
```

Expected: successful replies, translated by `edge-router-0` on `eth0` toward the cluster network. The external uplink is not on this path.

### 13. Apply traffic shaping (TC) and observe bandwidth drop

Traffic shaping is applied from the UI on any node; `tc` runs from the pod's toolbox where the image lacks it, as on these alpine hosts. On a cluster running KubeNDT Meshnet the shaping of a link end goes into its Topology instead and the daemon applies it, so no toolbox is needed and `tc` in the pod does not show it; the panel reads it back all the same.

The `dist-sw` to `room-router` link is already shaped from the topology JSON (10 ms, 50 Mbit/s). What follows adds shaping by hand on a user's own interface; both end up as persisted operations and survive a restart alike.

#### How to apply TC

1. Right-click the link between a `user-*` node and its room switch and choose **Traffic control on user-…:eth1**. The node's shaping panel opens with `eth1` selected. You can also right-click the node and choose **Traffic control**, then pick the interface in the panel, or open it from the node's **Pod Info Panel → Links** tab with **Traffic control**.
2. Pick **tbf** and fill in the parameters:
   | Field   | Value    | Meaning                                    |
   | ------- | -------- | ------------------------------------------ |
   | Rate    | `1mbit`  | Maximum bandwidth: 1 Mbit/s                |
   | Burst   | `32kbit` | Token bucket burst size                    |
   | Latency | `50ms`   | Maximum latency before packets are dropped |
3. Click **Apply**. The backend runs `tc qdisc replace dev eth1 root handle 7100: tbf rate 1mbit burst 32kbit latency 50ms`, which changes a tbf already there in place. A value outside the accepted range is rejected with the range in the error instead of being dropped.
4. To remove it later, open the panel again and click **Remove**.

> The same flow works on any node. Pick the interface for the segment you want to rate-limit.

#### Verify the bandwidth drop with iperf3

Before applying TC, the internal iperf3 test (step 9) reports up to the 50 Mbit/s the `dist-sw` to `room-router` link declares. After applying the 1 mbit TBF rule on `user-0 eth1`, re-run the test from the **Shell** of `user-0`:

```bash
iperf3 -c iperf-svc-1.kubendt.local -p 5201 -t 10
```

Expected output (abridged):

```
[ ID] Interval           Transfer     Bitrate
[  5]   0.00-10.00  sec  1.19 MBytes   999 Kbits/sec                  sender
[  5]   0.00-10.00  sec  1.18 MBytes   990 Kbits/sec                  receiver
```

The bitrate is now capped at ≈ 1 Mbit/s instead of the unconstrained value.

To restore full bandwidth, open the traffic control panel again and click **Remove**, then re-run iperf3 to confirm the rate returns to normal.

#### Equivalent `network_conf.json` action

If you prefer scripted configuration rather than the UI, the same rule can be expressed as an action in a `network_conf.json` file and applied with **Load network conf**:

```json
{
  "targets": [
    {
      "pod": "user-0",
      "actions": [
        {
          "type": "add_qdisc",
          "iface": "eth1",
          "tcparams": {
            "qdisc": "tbf",
            "rate": "1mbit",
            "burst": "32kbit",
            "latency": "50ms"
          }
        }
      ]
    }
  ]
}
```

To remove it via script, replace `"type": "add_qdisc"` with `"type": "del_qdisc"` (the `tcparams` field is not needed for deletion).

Delay, loss and bandwidth can also go together in one `netem`, which is what the panel does. The rate is netem's link rate emulation:

```json
{
  "type": "add_qdisc",
  "iface": "eth1",
  "tcparams": {
    "qdisc": "netem",
    "delay": "50ms",
    "jitter": "10ms",
    "distribution": "normal",
    "loss": "1%",
    "rate": "10mbit"
  }
}
```

`gemodel` replaces `loss` with a bursty Gilbert-Elliott model (`p`, `r`, `1-h`, `1-k`), `slot` releases packets in bursts (`min_delay`, `max_delay`, `packets`, `bytes`), and `reorder` and `corrupt` are available too. See the Swagger description of `tcparams` for the units and ranges.

With `htb`, the link rate is split into classes. Each class has a guaranteed `rate`, a `ceil` it may borrow up to, a `prio` (lower is served first), the `match` rules that send traffic to it and a leaf queue: `pfifo` with a `limit`, `fq_codel`, `sfq`, or `netem` with a `shaping`. Exactly one class is the `default` for the rest. This keeps pings responsive while a bulk transfer fills the link, the usual QoS exercise:

```json
{
  "type": "add_qdisc",
  "iface": "eth1",
  "tcparams": {
    "qdisc": "htb",
    "rate": "10mbit",
    "classes": [
      {
        "name": "icmp",
        "rate": "1mbit",
        "prio": 0,
        "match": [{ "proto": "icmp" }]
      },
      {
        "name": "web",
        "rate": "4mbit",
        "prio": 1,
        "match": [{ "proto": "tcp", "dstPort": 80 }],
        "queue": "fq_codel"
      },
      {
        "name": "rest",
        "rate": "5mbit",
        "prio": 2,
        "default": true,
        "queue": "pfifo",
        "limit": 100
      }
    ]
  }
}
```

Matches also take `src`, `dst` (IP or CIDR), `srcPort`, `dscp` and `vlan`. The panel builds the same tree: pick **htb classes** when adding shaping, set the link rate and add classes with their matches and queues.

To shape a whole link, name one end in a `links` section and the backend finds the other in the topology. `symmetric` puts the same shaping on both interfaces (delay is one-way, so the RTT doubles it), `reverse` puts a different one on the peer, and `remove` clears both. The panel has the same option, and the link's context menu opens it for both ends. On a cluster running KubeNDT Meshnet that takes link kinds, an entry may also change the link's `kind` (`"kind": "serial"`, `""` to take it away), the speed of its cable, which stays under whatever shaping the link carries.

```json
{
  "targets": [],
  "links": [
    {
      "node": "user-0",
      "localIntf": "eth1",
      "shaping": { "qdisc": "netem", "delay": "25ms", "rate": "10mbit" },
      "symmetric": true
    }
  ]
}
```

### 14. Firewall

Until now every node reaches every other. This step closes the lab as a real site would: the edge lets the inside out and into the DMZ, lets the outside reach only what it publishes, and lets the DMZ start nothing; the services router lets the users reach only the services they use.

Before loading it, note what is open: from `web-public-0`, `wget -qO- -T 5 http://192.168.10.20/` gets the internal page and `ping -c 2 192.168.0.10` reaches `user-0`; from `user-0`, `nc -z -w 3 192.168.10.20 22` fails at once, refused by `web-internal-0`, which has nothing on that port.

- Load `network_conf_firewall.json`. It sends each router's rules first and its policies last, so nothing the lab needs is cut in between.
- Panel of `edge-router-0`, tab **State**, **Firewall rules**: each chain's policy, `drop` for `forward` and `input`, then its rules by number with what each matches and its packet and byte counters.

  | Chain | Rule | Lets through |
  | --- | --- | --- |
  | `forward` | 10 | The replies of what a rule let through (established, related) |
  | `forward` | 20 | The inside (`eth2`) to the internet (`eth0`) |
  | `forward` | 30 | The inside to the DMZ (`eth3`) |
  | `forward` | 40 | The outside (`eth1`) to `10.0.254.20`, TCP 80, the published web |
  | `forward` | 45 | The cluster's side (`eth0`) to the same, for the port opened on the workers |
  | `forward` | 50, 60 | The outside to `10.0.254.10`, TCP and UDP 5201, the published iperf |
  | `input` | 10 | Loopback |
  | `input` | 20 | The replies of the router's own connections |
  | `input` | 30 | Everything from the inside, OSPF and management |
  | `input` | 40 | ICMP from anywhere |

- `svc-router-0`, **Firewall rules**, `forward` with a policy of `drop`:

  | Rule | Lets through |
  | --- | --- |
  | 10 | Replies (established, related) |
  | 20 | Whatever the services start (`eth2`) |
  | 30, 40 | The rooms (`192.168.0.0/23`) to `dns-server-0`, UDP and TCP 53 |
  | 50 | The rooms to `web-internal-0`, TCP 80 |
  | 60 | The rooms to `iperf-server-1`, TCP 5201 |
  | 70 | ICMP |

- What still works, from `user-0`: `nslookup web-internal`, `wget -qO- http://web-internal`, `wget -qO- http://web-public`, the iperf3 test of step 9, `ping 8.8.8.8` when the cluster has a way out, and from outside the published web and iperf of steps 10 and 11, the web through a worker included.
- What no longer does:
  - From `web-public-0`, the internal page and `ping -c 2 192.168.0.10`: the DMZ starts nothing toward the inside.
  - From `user-0`, `nc -z -w 3 192.168.10.20 22` now waits three seconds and fails: a port of the services that no rule names is dropped.
  - From `web-public-0`, `nc -z -w 3 10.0.254.254 22` waits too, the edge does not answer the DMZ, while from `user-0` to `10.0.255.254` it is refused at once (input 30).
- **Firewall rules** again: rule 30 of the edge's `forward` counted the users' visits to the DMZ, rule 50 of `svc-router-0` theirs to the internal web.
- Restart `edge-router-0` from its menu: its pod is recreated and KubeNDT puts the rules back in their order with the policies, and its two OSPF neighbours come back to `Full`, their hellos let in by input 30.
- To try, each undone with `firewall_remove_rule` or by sending the rule again:
  - Remove input 30 on `edge-router-0`: within the dead interval, 40 s, its adjacencies go down and the users lose the DMZ. Sent again, they are `Full` in seconds.
  - Add rule 65 to `svc-router-0`'s `forward`, `drop`, source `192.168.1.0/24`, protocol `icmp`: room B stops pinging the services while room A goes on, since 65 comes before the 70 that accepts them, and both rooms still get the internal web.
  - Add rule 80 to the same chain, `reject` with protocol `tcp`: from `user-0`, `nc -z -w 3 192.168.10.20 22` fails at once, refused by the router, where the policy let it wait three seconds.

Notes on the rules:

- A rule is `firewall_add_rule` with a chain (`forward`, `input` or `output`), a number and an action (`accept`, `drop` or `reject`), and what it matches: interfaces in and out, source and destination, protocol (`tcp`, `udp` or `icmp`), destination port and connection state. The chain is checked from the lowest number up and the first match decides; nothing matching, the policy does (`firewall_set_policy`). A rule sent again with the same number replaces it in place, and `firewall_remove_rule` takes it by number.
- The number lives in the rule's iptables comment (`kubendt-30`), so a rule numbered 25 sent later lands between 20 and 30. A rule written by hand is left where it is and shows with no number.
- The FRR image ships no `iptables`, so the node's own shell does not see these rules. **Tools**, **Network tools shell** on the router does: `iptables -S` and `nft list ruleset` read them there, and a rule can be written by hand.
- A port forward changes the destination before the forward chain sees the packet, so rules 40 to 60 name the servers' own addresses, not the uplink's or the pod's.
- OSPF is protocol 89, not one a rule takes, so input 30 lets it in by its interface. Without that rule the edge's adjacencies go down once the dead interval passes without hellos.
- An iptables `LOG` rule in a pod writes nothing on a usual worker, whose kernel logs netfilter for the host's namespace alone, so the counters are what tells which rule hit.

## Troubleshooting

- **A node runs without its content**: a mounted file was missing at import, which the deploy reports as a `mount_file_missing` warning. Verify all six files from the [Files In This Folder](#files-in-this-folder) table exist in the Namespace File Manager and import the topology again.
- **OSPF neighbors not forming**: verify the `10.0.255.0/24` links are up on all three routers. Both ends of every link get the same MTU from the platform, so an adjacency stuck in ExStart points at the configuration, not at an MTU mismatch.
- **DNS not resolving**: check that `dns-server-0` is in `Running` state and that its zone files were loaded correctly, open a shell on it and run `named-checkzone kubendt.local /etc/bind/db.kubendt.local`. Also confirm `user-*` nodes have `192.168.10.15` in `/etc/resolv.conf` after applying the conf.
- **iperf3 internal test fails**: verify `user-*` nodes can reach `192.168.10.0/24` via ping first. If not, check OSPF routes on `room-router-0` and `svc-router-0`.
- **iperf3 external DNAT fails**: check that the port forward appears in **NAT rules** on `edge-router-0`, and that `iperf-server-0` has a default route via `10.0.254.254`. After step 14, **Firewall rules** shows whether rule 50 of `forward` counts the connection.
- **`web-internal` returns default nginx page**: the file `web_internal/index_internal.html` did not exist when the topology was imported, so it was not mounted. Create it, clear the topology and import it again. A restart is enough only for a file edited after the import.
- **Internet access not working**: verify the masquerade on `edge-router-0 eth0` in **NAT rules** and that pods in the cluster can reach the internet at all; the external IP on `eth1` only matters for the DNAT tests.
- **A path stops after step 14**: **Firewall rules** on `edge-router-0` and `svc-router-0` shows each rule with its counter; a rule that should match and stays at zero has its interfaces swapped (`in_iface` is where the packet came in) or names the address the packet had before the DNAT. Setting the policies back to `accept` opens a router while looking.

> Last reviewed: 27 Dec 2026
