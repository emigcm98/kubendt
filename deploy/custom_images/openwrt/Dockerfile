# The KubeNDT OpenWrt router node: OpenWrt's own root filesystem with FRR
# from its packages and a configuration that suits a pod. Packaging only, no
# patches: the official image boots as a home router would, which in a pod
# takes the cluster's interface for its LAN.
#
# Published as ghcr.io/emigcm98/kubendt-openwrt:<OpenWrt version> and :latest
# by openwrt-image.yml on every change to this folder on main. The tag is
# OpenWrt's version, not KubeNDT's. x86-64 only, as the workers are.
ARG OPENWRT_VERSION=25.12.6
FROM docker.io/openwrt/rootfs:x86-64-${OPENWRT_VERSION}

# FRR's daemons behind the driver's routing, the full ip and bridge tools its
# reads want, iptables over nftables for its firewall rules, conntrack to
# forget the connections a change of NAT leaves behind, and WireGuard's tools
# with netifd's protocol for it. The module is the worker's kernel's.
RUN mkdir -p /var/lock /var/run \
 && apk add frr frr-zebra frr-staticd frr-ospfd frr-ospf6d frr-ripd frr-ripngd frr-bgpd frr-isisd frr-bfdd frr-vrrpd frr-watchfrr \
      ip-full ip-bridge iptables-nft ip6tables-nft conntrack wireguard-tools \
 && sed -i 's/^\(ospfd\|ospf6d\|ripd\|ripngd\|bgpd\|isisd\|bfdd\|vrrpd\)=no/\1=yes/' /etc/frr/daemons \
 && /etc/init.d/frr enable \
 # No ssh and no time server: the platform reaches the node through the
 # cluster, and a lab has no way to a pool of them.
 && /etc/init.d/dropbear disable \
 && /etc/init.d/sysntpd disable \
 # The preinit sets a rescue address on the board's default LAN port, which
 # is eth0 here, then flushes that port and takes it down.
 && sed -i 's/^pi_preinit_no_failsafe=.*/pi_preinit_no_failsafe="y"/' /lib/preinit/00_preinit.conf \
 && rm -rf /var/lock /var/run/* /tmp/*

# With no network config OpenWrt writes one at its first boot that bridges
# eth0 into a LAN with a DHCP server on it. These say what a node starts as:
# the loopback alone, a firewall that lets everything through but what comes
# in on eth0, no pool and no DNS.
COPY config/ /etc/config/
COPY uci-defaults/ /etc/uci-defaults/

# logd would read the worker's kernel log, see the script.
COPY init.d/ /etc/init.d/
RUN /etc/init.d/nokmsg enable

CMD ["/sbin/init"]
