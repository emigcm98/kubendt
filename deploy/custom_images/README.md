# Custom images

The images this repository builds. The rule for a node image: KubeNDT publishes one only when upstream offers no maintained, versioned image that runs as a single container, and the image is packaging alone, the distribution's package or the upstream source tag with no patches (BMv2 is built from its tag, since its official image is a debug build with no version). Anything with a living upstream image stays on it: FRR from `quay.io/frrouting/frr`, Faucet from `faucet/faucet`, plain `alpine` and `ubuntu`, the Open5GS images.

| Folder | Image | Role | Tag | Built |
|---|---|---|---|---|
| `toolbox/` | `ghcr.io/emigcm98/kubendt-toolbox` | The container the backend injects into a pod for capture, trace, throughput tests, the tools an image lacks and the node's toolbox shell | KubeNDT's version, since the backend pulls its own, and `latest` | On every change to the folder (`latest`) and on every release |
| `ovs/` | `ghcr.io/emigcm98/kubendt-ovs` | The Open vSwitch node: the only upstream images stopped in 2018 | Open vSwitch's version and `latest` | On every change to the folder |
| `p4/` | `ghcr.io/emigcm98/kubendt-p4` | The P4 switch node, BMv2's `simple_switch` built for forwarding: the official image is a debug build with no versioned tag | bmv2's version and `latest` | On every change to the folder |
| `openwrt/` | `ghcr.io/emigcm98/kubendt-openwrt` | The OpenWrt router node: OpenWrt's official root filesystem with FRR from its packages and a configuration that suits a pod, since the stock image boots as a home router and takes the pod's own interface for its LAN. It hands out no address and answers no name until told to, and its log daemon is kept off the worker's kernel log. Its firewall is nftables, which the workers' kernel has to carry, as it has the `wireguard` module for the node's tunnels | OpenWrt's version and `latest` | On every change to the folder |
| `freertr/` | `ghcr.io/emigcm98/kubendt-freertr` | The freeRtr router node: freeRtr built from a tag of its source, unchanged, with the helper that reads a pod's interface for it, since upstream ships a jar and no versioned image. Its entrypoint hands the router the pod's interfaces with their addresses and opens its API and its CLI on the pod's loopback. freeRtr is CC BY-SA 4.0, and the image carries its notice | freeRtr's version and `latest` | On every change to the folder |
| `qemu/vyos-router/` | `localhost/vyos-router:dev` | VyOS as a QEMU guest in a pod | Built by hand from a VyOS rolling ISO and imported on the workers, see [README-vyos.md](qemu/vyos-router/README-vyos.md) | Not published, it weighs over a gigabyte |
| `qemu/exos-switch/` | `localhost/exos-switch:dev` | Extreme EXOS (Switch Engine) as a QEMU guest in a pod, the vendor switch | Built by hand from Extreme's own VM image and imported on the workers, see [README-exos.md](qemu/exos-switch/README-exos.md) | Never, Extreme's image is for lab use and not redistributed |

> Last reviewed: 19 Dec 2026
