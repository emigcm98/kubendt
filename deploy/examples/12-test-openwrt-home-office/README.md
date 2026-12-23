# 12-test-openwrt-home-office

Working from home: two people, each behind the router of their own home, connect to their office's VPN, and the office decides how far each one gets. A member of staff reaches the intranet; an administrator reaches that and the management network too. The routers are OpenWrt, the VPN is WireGuard, and every image comes from a public registry, so it deploys with nothing built beforehand. It exercises:

- OpenWrt as a router node in three roles: two home routers with a LAN bridge, DHCP, DNS and NAT, and an office router with VLANs, a port forward, a VPN and a firewall
- WireGuard: the office's router ends the tunnels through KubeNDT's actions, and each PC is a client set up the way a person would, from a `wg0.conf` in the file manager and `wg-quick`
- A firewall that says who goes where by the address each client has in the tunnel, which holds whatever the client's own configuration says
- An office split in three VLANs on a switch, staff, management and a DMZ, with two servers that each have a leg for their service and another for their management
- A web that anyone reaches on the office router's public address, next to one that answers only from inside or through the VPN
- The office's DNS handed to the clients by the tunnel, so the internal names resolve only while it is up

## Prerequisites

| What it needs | |
| --- | --- |
| Pods | 12 |
| Memory | Up to about 300 MiB |
| CPU | Up to about 1 core |
| Images | All public, pulled when it deploys |
| Licences | None |
| Cluster | Internet from the pods, and the `wireguard` kernel module on the workers |

The two PCs install WireGuard's tools from Alpine's packages when they start, so the cluster's pods need a way out to the internet. The workers' kernel has to carry the `wireguard` module, in Linux since 5.6; see [the cluster guide](../../../doc/How-to-deploy-a-K8s-cluster.md).

## Topology Overview

![Topology](../../../doc/images/tests/12-test-openwrt-home-office.png)

Nodes deployed:

| Node | Driver | Image | Role |
| --- | --- | --- | --- |
| `isp` | `FRRRouterDriver` | `quay.io/frrouting/frr:10.7.1` | The provider's router between the three sites, and the way out of the lab through its own `eth0` |
| `user-home`, `admin-home` | `OpenWrtRouterDriver` | `ghcr.io/emigcm98/kubendt-openwrt:25.12.6` | The two home routers: a LAN bridge, DHCP, DNS and NAT |
| `office` | `OpenWrtRouterDriver` | `ghcr.io/emigcm98/kubendt-openwrt:25.12.6` | The office's router: the three VLANs, NAT, the public web's port forward, DHCP and DNS, the VPN and the firewall |
| `switch` | `OpenVSwitchDriver` | `ghcr.io/emigcm98/kubendt-ovs:3.7.1` | The office's switch: a trunk to the router and an access port per server leg and per host |
| `user-pc`, `admin-pc` | `HostDriver` | `alpine:3.24.2` | The two people's PCs, VPN clients, one in each home |
| `nas` | `HostDriver` | `nginx:1.31.6-alpine` | A file server on the user's home LAN, with an address kept for its MAC |
| `printer` | `HostDriver` | `alpine:3.24.2` | A device on the admin's home LAN |
| `staff` | `HostDriver` | `alpine:3.24.2` | A desk inside the office, on the staff VLAN |
| `intranet` | `HostDriver` | `nginx:1.31.6-alpine` | The office's internal web: its page on the staff VLAN, its management panel on the management VLAN |
| `web` | `HostDriver` | `nginx:1.31.6-alpine` | The office's public web: its page in the DMZ, its management panel on the management VLAN |

Networks:

| Network | Subnet | Router side | Hosts |
| --- | --- | --- | --- |
| User's home LAN | `192.168.1.0/24` | `user-home br-lan` (`.1`) | `user-pc` by DHCP, `nas` always `.10` |
| Admin's home LAN | `192.168.2.0/24` | `admin-home br-lan` (`.1`) | `admin-pc` and `printer` by DHCP |
| User's uplink | `203.0.113.0/30` | `user-home eth1` (`.2`) | `isp eth1` (`.1`) |
| Admin's uplink | `203.0.113.4/30` | `admin-home eth1` (`.6`) | `isp eth2` (`.5`) |
| Office uplink | `198.51.100.0/30` | `office eth1` (`.2`), the office's public address | `isp eth3` (`.1`) |
| Staff, VLAN 10 | `10.20.10.0/24` | `office eth2.10` (`.1`) | `intranet` (`.10`), `staff` by DHCP |
| Management, VLAN 20 | `10.20.20.0/24` | `office eth2.20` (`.1`) | `intranet`'s panel (`.10`), `web`'s panel (`.20`) |
| DMZ, VLAN 30 | `10.20.30.0/24` | `office eth2.30` (`.1`) | `web` (`.10`) |
| VPN | `10.8.0.0/24` | `office wg0` (`.1`) | the user (`.2`), the admin (`.3`) |

Who reaches what once everything is applied:

| From | Public web | Intranet | Management panels |
| --- | --- | --- | --- |
| Anyone, no VPN | yes, on `198.51.100.2` | no | no |
| The user, on the VPN | yes | yes | no |
| The admin, on the VPN | yes | yes | yes |
| `staff`, inside the office | yes | yes | no |

## Files In This Folder

- `topology-network-test-home-office.json`: the twelve nodes and thirteen links, the sites and the VLANs drawn as annotations
- `files/`: what the nodes mount from the file manager
  - `user-pc/wg0.conf`, `admin-pc/wg0.conf`: each client's WireGuard configuration, its key, its address in the tunnel, the office's public key and address, and the networks it sends through the tunnel
  - `intranet/`, `web/`: each server's nginx configuration, its page and its management panel
  - `nas/index.html`: the NAS's page
- `network_conf_homes.json`: the provider's way out and the two home routers, with their bridge, default route, NAT, DHCP pool and DNS
- `network_conf_office.json`: the switch's VLANs, and on the office's router the three VLAN interfaces, the default route, NAT, the public web's port forward, the staff's DHCP pool and the DNS with the office's names
- `network_conf_hosts.json`: the DHCP clients of the PCs, the NAS, the printer and the office's desk
- `network_conf_vpn.json`: the WireGuard interface of the office's router and its two peers
- `network_conf_connect.json`: `wg-quick up wg0` on both PCs, for whoever does not type it
- `network_conf_firewall.json`: the office's rules, who crosses to where and what its router takes from outside, and two rules on each home router that close it to the provider's side
- `network_conf_expose.json`: what lets the office router's web interface and the office's public web in from the cluster's side, for the last step

Apply them in that order. The keys in these files are the example's own, written down so that it is the same on every deploy; they open nothing else.

## Notable Characteristics

- The actions are the ones of the other routers, and on OpenWrt they become its own configuration: netifd for the interfaces and the tunnel, dnsmasq for DHCP and DNS, its nftables firewall for NAT and the rules. `uci show network`, `uci show dhcp` and `nft list ruleset` in a router's terminal show all of it.
- WireGuard has no client and server: each end has a key pair and lists the other's public key. Here the office's router is the end with a public address and a port, and each PC calls it. A PC sits behind its home router's NAT, so it sends a keepalive every 25 seconds to keep the way back open.
- The office's end is three actions: `wg_add_interface` with its key, port and address, and a `wg_add_peer` for each person, with the one address that person has in the tunnel. That address is who they are to the firewall.
- The clients are not KubeNDT's: the PCs install `wireguard-tools` as they start (`commands` in the topology) and read `/etc/wireguard/wg0.conf`, mounted from the file manager. `AllowedIPs` there is what each client sends through the tunnel: the user's file names the staff VLAN, the admin's the management VLAN too.
- A client's file is the client's to change, so it protects nothing. The firewall of the office's router is what holds: rule 20 lets the admin's address anywhere, rule 30 the user's to the staff VLAN alone, and the policy drops the rest. Step 8 shows it before and after.
- The rules are numbered and sit in the forward chain of the router's own firewall. Rule 10 lets through the flows it already knows, so each of the others needs to say only who may begin.
- A VLAN on OpenWrt is a subinterface of the trunk, `eth2.10`, and the switch does the access ports. The router routes between the three, which is why the firewall has to say that staff does not reach management.
- Each server has two legs on the switch, one in the VLAN of its service and one in the management VLAN, and its nginx listens on each address apart: the page on port 80 of one, the panel on port 8080 of the other. The two management links are the ones named in the graph.
- The public web sits in a DMZ, a VLAN of its own, so what comes in from the internet lands in a network with nothing else in it. The office router forwards its port 80 there, and rule 40 lets exactly that in.
- The tunnel brings the office's resolver: the client's file writes it into `/etc/resolv.conf` when the tunnel comes up and puts back the one it found when it goes down. `intranet.office.example` resolves with the VPN up and not without. The file does it with two lines of its own, since `wg-quick`'s `DNS` setting wants to replace a file that a pod does not let it replace.
- Each router refuses what comes in from the provider's side except what it answers to: the office its VPN port and pings, the homes nothing. Without those rules the web interface of each router would answer on its public address.
- `isp` masquerades through its own `eth0`, the pod's interface on the cluster, which is the lab's way out to the internet.

## Step-By-Step (UI)

### 1. Create namespace

Create a namespace (e.g. `home-office` or any name you prefer).

### 2. Upload the files

- Open the Namespace File Manager.
- Upload the content of `files/`, keeping its folders: `user-pc/`, `admin-pc/`, `intranet/`, `web/` and `nas/`.

### 3. Import topology

- Go to the namespace graph view.
- Click **Import topology**.
- Select `topology-network-test-home-office.json`.
- Wait until the twelve nodes are running. The two PCs take a little longer, they install their VPN client first.

The topology asks for ports 80 and 8080 of `office` opened on the workers (`"expose": [{ "port": 80 }, { "port": 8080 }]`), for the last step. By default only an admin of the platform may do that (`KUBENDT_EXPOSE_PORTS`), and any other account gets the import refused with `EXPOSE_REFUSED`: delete the `expose` block of `office` and import again, every step but the last works without it.

### 4. The homes and the office

- Click **Load network conf** and select `network_conf_homes.json`, then `network_conf_office.json`, then `network_conf_hosts.json`.
- Panel of `user-home`, tab **State**, **DHCP leases**: `pc` and `nas`, the NAS on `192.168.1.10`. On `office`, the desk under `10.20.10.0/24`.
- Panel of `switch`, **State**, **VLAN ports**: `eth1` a trunk of 10, 20 and 30, the others access ports.
- From `user-pc`, its own NAS and the office's public web, and not the intranet:

  ```bash
  wget -qO- http://nas.home
  wget -qO- http://198.51.100.2
  wget -qO- -T 3 http://10.20.10.10
  ```

  The last one times out: nothing outside the office has a route to its private networks.

- From `staff`, the intranet by its name: `wget -qO- http://intranet.office.example`.

### 5. The VPN on the office's router

- Load `network_conf_vpn.json`.
- Panel of `office`, **State**, **WireGuard interfaces**: `wg0` with its public key, the one in the PCs' files, and port 51820. **WireGuard peers**: `user` and `admin`, with no endpoint and no handshake yet. Nobody has called.

### 6. Connect

- In the terminal of `user-pc`, look at the file and bring the tunnel up:

  ```bash
  cat /etc/wireguard/wg0.conf
  wg-quick up wg0
  wg show
  ```

  Do the same on `admin-pc`, or load `network_conf_connect.json`, which runs it on both.

- **WireGuard peers** on `office` now shows each one with an endpoint, `203.0.113.2` and `203.0.113.6`, the public addresses of the two home routers and not the PCs' own, a handshake and bytes.
- A capture on the link between `user-home` and `isp` shows UDP to port 51820 and nothing readable inside.

### 7. Inside

- From `user-pc`, the intranet by a name that only the office's resolver knows:

  ```bash
  cat /etc/resolv.conf
  wget -qO- http://intranet.office.example
  ```

- From `admin-pc`, the two management panels:

  ```bash
  wget -qO- http://intranet-admin.office.example:8080
  wget -qO- http://web-admin.office.example:8080
  ```

- From `user-pc`, the same panel times out: its file sends nothing for `10.20.20.0/24` into the tunnel.

### 8. The firewall

- The user's file is the user's. From `user-pc`, widen it by hand and reach the panel:

  ```bash
  wg set wg0 peer $(wg show wg0 peers) allowed-ips 10.8.0.1/32,10.20.10.0/24,10.20.20.0/24
  ip route replace 10.20.20.0/24 dev wg0
  wget -qO- http://10.20.20.10:8080
  ```

  It answers. Nothing at the office stops it yet.

- Load `network_conf_firewall.json`.
- The same `wget` from `user-pc` now times out, and the intranet still answers. From `admin-pc` both still do.
- From `staff`, the intranet answers and `wget -qO- -T 3 http://10.20.20.10:8080` does not.
- From `user-pc`, the public web still answers on `http://198.51.100.2`, and the router's own web interface no longer does: `nc -z -w 3 198.51.100.2 443` connected before and now waits its three seconds out.
- Panel of `office`, **State**, **Firewall rules**: the numbered rules of the forward chain with what each has let through, the policy with what it dropped, and below them the rules the router's firewall has of its own.

### 9. Two pages in your browser

The topology declares two ports on `office`, so the deploy opened both on the workers: 80, where OpenWrt's own web interface, LuCI, listens, and 8080, which nothing answers yet. The router has kept both shut all along, since it rejects what comes in from the cluster's network.

- Open the panel of `office`, tab **State**. Under **Exposed ports**, the rows of `80/tcp` and `8080/tcp` show a worker's address and the port the cluster picked for each. Open them: nothing answers.
- Load `network_conf_expose.json`. Rule 40 of `office`'s input chain accepts TCP 80 on `eth0`, the pod's own interface. A port forward on `eth0` sends 8080 to the public web, `10.20.30.10:80`, and rule 45 of the forward chain lets it through, as rule 40 did for what comes from the provider.
- Open the address of `80/tcp` again: LuCI's login, user `root` with no password.
- Open the address of `8080/tcp`: the office's public web, the page the homes see on `198.51.100.2`.

Neither port has a login of KubeNDT's in front of it, and from here on whoever reaches a worker reaches the router as root. When done, **close** on a row takes its port away, and typing the port and pressing **Expose** would open it again.

## Experiments

- **A third person.** Make a key pair on any node that has the tools (`wg genkey | tee key | wg pubkey`), add a peer on `office` with the public one and `10.8.0.4/32`, and a rule for that address between 30 and 40. Until the rule is there the tunnel comes up and nothing crosses: the policy drops it.
- **The office restarts.** Restart `office` from its menu: its interfaces, tunnel, peers and rules are replayed, and each PC is back within its keepalive, half a minute, without touching it.
- **A home router restarts.** Restart `user-home`: the NAT it kept for the PC's tunnel is gone, and the next keepalive opens it again.
- **Disconnect.** `wg-quick down wg0` on a PC: its home's resolver is back in `/etc/resolv.conf` and `intranet.office.example` no longer resolves.
- **Revoke.** `wg_remove_peer` on `office` with the user's public key: that tunnel dies at once and the admin's goes on.
- **Staff into management.** Add a forward rule on `office` that accepts from `eth2.10` to `eth2.20` and the desk reaches the panels: the router was routing between the VLANs all along, the policy was what stopped it.

## Troubleshooting

- The import is refused with `EXPOSE_REFUSED`: the account may not open ports on the workers. Import as an admin, or without the `expose` block of `office`.
- A PC is not Ready: it is still installing `wireguard-tools`, or the cluster's pods have no way out to Alpine's packages. Its log says which.
- `wg-quick up wg0` says the device type is unknown: the worker's kernel has no `wireguard` module.
- The tunnel is up and nothing answers: **WireGuard peers** on `office` shows whether that peer has a handshake. With none, the keys of the file and of the peer do not match, or the PC has no way to `198.51.100.2`; with one, look at **Firewall rules**.
- `intranet.office.example` does not resolve on a PC with the tunnel up: `/etc/resolv.conf` should name `10.8.0.1`. A PC that asked for its address again since has its home's resolver back; take the tunnel down and up.
- A server does not start: it waits for the address of its management leg before nginx listens on it. `ip addr` on the server shows whether `eth2` has it.
- `staff` gets no address: the switch's ports are not in their VLANs yet, or the pool is not on `eth2.10`. **VLAN ports** on `switch` and **DHCP leases** on `office` show which.

> Last reviewed: 23 Dec 2026
