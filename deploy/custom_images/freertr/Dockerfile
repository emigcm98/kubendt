# The KubeNDT freeRtr router node: freeRtr built from a tag of its source,
# with the one native helper a pod needs (pcapInt, which reads a kernel
# interface for the router) and an entrypoint that hands it the pod's
# interfaces. Packaging only, no patches: upstream publishes its router as a
# jar and its only container image is containerlab's, with no versioned tag.
#
# Published as ghcr.io/emigcm98/kubendt-freertr:<freeRtr version>-<revision>
# and :latest by freertr-image.yml on every change to this folder on main.
# The tag is freeRtr's version, not KubeNDT's: the backend only talks to its
# HTTP API.

# The version in the tag, a tag of mc36/freeRtr without its "v". freeRtr tags
# one a day.
ARG FREERTR_VERSION=26.12.18

FROM alpine:3.24 AS build
ARG FREERTR_VERSION
ADD https://github.com/mc36/freeRtr/archive/refs/tags/v${FREERTR_VERSION}.tar.gz /freertr.tar.gz

# cj.sh and cp.sh of the source tree, compile and pack. cs.sh is left out,
# it signs the jar with the author's own keystore.
RUN apk add --no-cache openjdk21-jdk gcc musl-dev libpcap-dev linux-headers zip findutils coreutils \
 && mkdir /freertr && tar xzf /freertr.tar.gz -C /freertr --strip-components=1 \
 && cd /freertr/src && javac @compiler.txt 2>/dev/null && sh ./cp.sh \
 && cd /freertr/misc/iface && gcc -O3 -o /freertr/pcapInt.bin pcapInt.c -lpthread -lpcap

FROM alpine:3.24
ARG FREERTR_VERSION
LABEL org.opencontainers.image.source="https://github.com/emigcm98/kubendt" \
      org.opencontainers.image.description="freeRtr built from its source, the KubeNDT freeRtr router node" \
      org.opencontainers.image.licenses="CC-BY-SA-4.0"

# tc and ethtool for the entrypoint's wiring, busybox-extras for the telnet
# client behind the node's CLI shell.
RUN apk add --no-cache openjdk21-jre-headless libpcap iproute2 ethtool busybox-extras tini \
 && mkdir -p /rtr/run /usr/share/doc/freertr
COPY --from=build /freertr/src/rtr.jar /rtr/rtr.jar
COPY --from=build /freertr/pcapInt.bin /rtr/pcapInt.bin

# What its licence asks of a copy: who made it, where it is and under what.
RUN printf '%s\n' \
      "freeRtr ${FREERTR_VERSION}, http://www.freertr.org/" \
      "Source: https://github.com/mc36/freeRtr/tree/v${FREERTR_VERSION}" \
      "License: Creative Commons Attribution-ShareAlike 4.0, http://creativecommons.org/licenses/by-sa/4.0/" \
      "Built from that tag with no changes. The entrypoint and the rewire script next to it are KubeNDT's (AGPL-3.0-or-later)." \
      > /usr/share/doc/freertr/NOTICE

# The revision of what this folder adds. The image's tag is freeRtr's
# version and this one, 26.12.18-2, and the driver knows exactly that image.
LABEL org.kubendt.revision="2"

COPY entrypoint.sh /usr/local/bin/entrypoint.sh
COPY kubendt-rewire-tc /usr/local/bin/kubendt-rewire-tc
ENTRYPOINT ["/sbin/tini", "--", "/usr/local/bin/entrypoint.sh"]
