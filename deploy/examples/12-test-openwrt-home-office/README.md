# 12-test-openwrt-home-office

A home and an office behind the same provider, each with an OpenWrt router doing what one does on a desk: hand out addresses, answer names, translate what leaves and let a port in. Every image comes from a public registry, so it deploys with nothing built beforehand. It exercises:

- OpenWrt as a router node, configured through KubeNDT's actions and kept in its own files (`/etc/config/network`, `dhcp`, `firewall`), which its web interface shows too
- DHCP on both routers: a pool on a LAN bridge, a second one for a guests' network, an address kept for a host by its MAC, and hosts that ask for theirs
- DNS on both: the names of the leases, a name given by hand, and the home router asking the office's for what it does not know
- Source NAT toward the provider, a port forward to a host of the LAN, and a firewall rule that cuts the guests from it
- The office routed instead of translated: its OpenWrt speaks OSPF to the provider's FRR router through the FRR it carries

## Topology Overview

![Topology](../../../doc/images/tests/12-test-openwrt-home-office.png)

Nodes deployed:

| Node | Driver | Image | Role |
| --- | --- | --- | --- |
| `isp` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | The provider's router, OSPF with the office and the way out of the lab through its own `eth0` |
| `home` | `OpenWrtRouterDriver` | `ghcr.io/emigcm98/kubendt-openwrt:25.12.6` | The home router: LAN bridge, guests' network, DHCP, DNS, NAT and a port forward |
| `office` | `OpenWrtRouterDriver` | `ghcr.io/emigcm98/kubendt-openwrt:25.12.6` | The office router: LAN bridge, DHCP, DNS, OSPF |
| `pc`, `guest`, `desk` | `HostDriver` | `alpine:3.24.2` | Hosts that take their address by DHCP: one on the home LAN, one on the guests' network, one in the office |
| `nas` | `HostDriver` | `nginx:1.31.6-alpine` | A web server on the home LAN, known to the router by its MAC |
| `srv` | `HostDriver` | `nginx:1.31.6-alpine` | The office's web server, with a fixed address |

Networks:

| Network | Subnet | Router side | Hosts |
| --- | --- | --- | --- |
| Home LAN | `192.168.1.0/24` | `home br-lan` (`.1`), a bridge over `eth2` and `eth3` | `pc` by DHCP (`.100` to `.199`), `nas` always `.10` |
| Guests | `192.168.2.0/24` | `home eth4` (`.1`) | `guest` by DHCP (`.100` to `.199`) |
| Home uplink | `203.0.113.0/30` | `home eth1` (`.2`) | `isp eth1` (`.1`) |
| Office LAN | `10.20.0.0/24` | `office br-lan` (`.1`), a bridge over `eth2` and `eth3` | `srv` (`.10`), `desk` by DHCP (`.100` to `.199`) |
| Office uplink | `198.51.100.0/30` | `office eth1` (`.2`) | `isp eth2` (`.1`) |

The hosts that ask by DHCP have no address in the topology file, and the router ends of the links that go into a bridge have none either: the bridge carries it.

## Files In This Folder

- `topology-network-test-home-office.json`: the eight nodes and seven links, with the three zones drawn as annotations
- `files/nas/index.html`, `files/srv/index.html`: the pages the two web servers mount
- `network_conf_routers.json`: everything on the three routers. OSPF and the way out on `isp`; on `office` its bridge, OSPF, a pool, the DNS server and the name `www.office.example`; on `home` its bridge, the default route, source NAT, the port forward, two pools and the DNS server
- `network_conf_hosts.json`: the MAC `nas` is known by, the DHCP clients of `nas`, `pc`, `guest` and `desk`, and `srv`'s default route
- `network_conf_guests.json`: one firewall rule on `home` that drops what the guests send to the home LAN

Apply them in that order. After the first the routers serve and nobody has asked yet; after the second every host has its address, gateway and resolver; the third cuts the guests off.

## Notable Characteristics

- The actions are the ones of the other routers (`dhcp_add_pool`, `dns_set_server`, `enable_snat`, `enable_dnat`, `setup_bridge`), and on OpenWrt they become sections of its own configuration, applied by its own daemons: netifd, dnsmasq and its firewall. `uci show dhcp` in the router's terminal lists the pools and the names, and its web interface shows the same.
- The LAN of each router is a bridge named `br-lan`, as OpenWrt calls it on a real device: the router's ports are the switch. A pool is tied to the interface that holds its subnet, here the bridge.
- A pool says what its hosts are told: `home` hands out itself as gateway and resolver and `home` as the domain, so a lease named `pc` answers as `pc.home`. The guests' pool names no domain and its leases answer under OpenWrt's own, `lan`.
- `nas` gets `192.168.1.10` because the pool keeps that address for its MAC (`static_leases`), and `set_mac` gives the interface that MAC, since a link's MAC is otherwise random. Its name, `nas.home`, comes from the lease.
- The home pool's leases last two minutes, the least dnsmasq takes, so the renewals show in a capture and a restarted router has its leases back within a minute. The others keep OpenWrt's twelve hours.
- `home` answers names to its two networks only (`prefixes`) and asks the office's server for the rest (`dns_servers`). The office's server answers whoever reaches the two addresses it is given.
- Home is behind NAT and the office is not: `isp` learns `10.20.0.0/24` by OSPF and has no route to `192.168.1.0/24`, which leaves home as `203.0.113.2`. What comes in to home is the one port forwarded, 8080 toward `nas`.
- `isp` masquerades through its own `eth0`, the pod's interface on the cluster, which is the lab's way out: a host of the home LAN reaches the cluster's network, and the internet where the cluster has it, behind two translations.
- The firewall rule is one of the router's numbered rules (`firewall_add_rule`), in the forward chain, by interface. The guests keep their gateway, their resolver and the way out.
- Both OpenWrt routers come from the same image. It starts with no pool, no DNS and a firewall that lets everything through except what comes in on the pod's own interface, so the web interface is reachable from the lab's networks and not from the cluster's.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `home-office` or any name you prefer).

### 2. Upload the two pages

- Open the Namespace File Manager.
- Create the folders `nas/` and `srv/` and, in each, an `index.html` with the content of `files/nas/index.html` and `files/srv/index.html`.

### 3. Import topology

- Go to the namespace graph view.
- Click **Import topology**.
- Select `topology-network-test-home-office.json`.
- Wait until the eight nodes are running (about half a minute).

### 4. The routers

- Click **Load network conf** and select `network_conf_routers.json`.
- Panel of `office`, tab **State**, **OSPF neighbors**: `1.1.1.1`, the provider's router, in `Full`. On `isp`, **Routing table** lists `10.20.0.0/24` by OSPF.
- Panel of `home`, **State**, **NAT rules**: `out eth1, masquerade` and the port forward, `in eth1, tcp port 8080, to 192.168.1.10:80`.
- In `home`'s terminal, its own configuration holds what was sent:

  ```bash
  uci show dhcp | grep kubendt
  uci show firewall | grep kubendt
  ```

### 5. The hosts ask

- Load `network_conf_hosts.json`.
- Panel of `home`, **State**, **DHCP leases**: `pc` and `nas` under `192.168.1.0/24`, `nas` on `192.168.1.10`, and `phone` (the guest) under `192.168.2.0/24`, each with the seconds it has left.
- Panel of `pc`, **State**, **DHCP client**: its address, `192.168.1.1` as gateway and resolver, `home` as domain and a lease of 120 seconds.
- A capture on the link between `pc` and `home` shows the client renew every minute: a DHCP request and its acknowledgement.

### 6. Names

- From `pc`, the NAS by the name of its lease, and the office's web by a name the home router has to ask for:

  ```bash
  wget -qO- http://nas.home
  nslookup www.office.example
  wget -qO- http://www.office.example
  ```

  The second answer is `10.20.0.10`, which `home` got from `198.51.100.2`, the office's server.

- From `pc`, the router's own web interface answers on `http://192.168.1.1`.

### 7. In and out

- From `desk`, in the office, the NAS through the port home forwards:

  ```bash
  wget -qO- http://203.0.113.2:8080
  ```

- From `srv`, `ping 192.168.1.10` gets no answer: nothing outside home has a route to its LAN.
- A capture on the link between `home` and `isp` while `pc` fetches the office's page shows `203.0.113.2` as the source, not `pc`'s address.
- From `pc`, an address of the cluster's network, or of the internet where the cluster reaches it, answers through `isp`:

  ```bash
  ping -c 3 1.1.1.1
  ```

### 8. Guests

- From `guest`, `ping 192.168.1.10` answers: the router routes between its two networks.
- Load `network_conf_guests.json`.
- The same ping gets no answer, and the guest still opens the office's page:

  ```bash
  ping -c 3 192.168.1.10
  wget -qO- http://www.office.example
  ```

- Panel of `home`, **State**, **Firewall rules**: rule 10 of the forward chain, with the packets it dropped.

## Experiments

- **Restart the home router.** Restart `home` from its menu: its bridge, pools, names, NAT and the firewall rule are replayed, and the hosts keep their addresses. `nas.home` answers again once `nas` renews its lease, within a minute, since dnsmasq keeps its leases in memory.
- **Another address for the NAS.** Send the home pool again from the panel of `home` with `192.168.1.20` in its static lease, then `dhcp_client_disable` and `dhcp_client_enable` on `nas`: it moves, and the port forward, which names the old address, stops answering until it is sent again with the new one.
- **A guest that knows the way.** Remove the firewall rule (`firewall_remove_rule`, chain `forward`, rule 10) and the guests reach the NAS again; add it back with `dst_cidr` `192.168.1.10/32` and they are cut from the NAS only.
- **The office's server goes quiet.** Send `dns_remove_server` to `office`: `pc` still opens `nas.home`, a name `home` knows, and no longer resolves `www.office.example`.
- **Routed like the office.** Send `disable_snat` on `eth1` to `home`: `pc` no longer reaches the office, since `isp` has no route back to `192.168.1.0/24`. An OSPF network for the home LAN on `home` and for `203.0.113.0/30` on both ends would give it one.

## Troubleshooting

- A host has no address after the hosts step: its client is still asking. **DHCP client** on the host says `asking`, and **DHCP leases** on its router shows whether the pool is there. The client keeps trying and takes the address when the pool comes.
- `nas` got an address of the range, not `192.168.1.10`: its client asked before `set_mac` gave it the MAC of the static lease, which happens when the two are sent by hand the other way round. Disable and enable its client again.
- `wget: bad address` from `pc`: the name did not resolve. `nslookup <name> 192.168.1.1` tells whether the router answers at all; for `www.office.example`, `nslookup www.office.example 198.51.100.2` from `home` tells whether the office's server does.
- `dhcp_add_pool` fails with "no interface of the node is on" the subnet: the pool goes on the interface that holds an address of that subnet, so the bridge and its address come first, as in the file.
- `office` has no OSPF neighbour: its link to `isp` is `eth1` on both ends of the file's networks, `198.51.100.0/30`; **OSPF neighbors** on `isp` and `ip addr` on both show which end is missing.
- The ping from `pc` to an outside address gets no answer: the cluster may not let its pods out, or masquerade them itself only for some networks. The lab's own checks do not depend on it.

> Last reviewed: 14 Dec 2026
