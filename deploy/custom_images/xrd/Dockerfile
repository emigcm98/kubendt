# The KubeNDT Cisco XRd router node: Cisco's own XRd control plane image with
# an entrypoint that hands a pod's interfaces to the router, a gNMI client the
# platform configures it with and a way into its CLI. Packaging only, nothing
# of Cisco's is changed.
#
# Cisco's image is not in this repository nor in any registry of KubeNDT's,
# and neither is this one: load your own first and build on it, see
# README-xrd.md. build.sh tags the result as the driver expects.

# The XRd release the driver was written against.
ARG XRD_VERSION=24.4.2
# Cisco's image as it was loaded and named on this host.
ARG BASE=localhost/xrd-control-plane:${XRD_VERSION}

# gnmic, OpenConfig's gNMI client (Apache 2.0), as its project releases it.
FROM docker.io/library/alpine:3.20 AS gnmic
ARG GNMIC_VERSION=0.50.0
ARG GNMIC_SHA256=86b39675a0677f5a7ff6ed235630bd0f914c47d6181f0c0802f174134e44319e
ADD https://github.com/openconfig/gnmic/releases/download/v${GNMIC_VERSION}/gnmic_${GNMIC_VERSION}_Linux_x86_64.tar.gz /tmp/gnmic.tar.gz
RUN echo "${GNMIC_SHA256}  /tmp/gnmic.tar.gz" | sha256sum -c - && tar -xzf /tmp/gnmic.tar.gz -C /usr/local/bin gnmic

FROM ${BASE}

# The revision of what this folder adds. The image's tag is the XRd version
# and this one, 24.4.2-4, and the driver knows exactly that image.
LABEL org.kubendt.revision="4"

COPY --from=gnmic /usr/local/bin/gnmic /usr/local/bin/gnmic
COPY --chmod=0755 entrypoint.sh /usr/local/bin/kubendt-entrypoint
COPY --chmod=0755 ready.sh /usr/local/bin/kubendt-ready
COPY --chmod=0755 apply.sh /usr/local/bin/kubendt-apply
COPY --chmod=0755 cli.sh /usr/local/bin/kubendt-cli
COPY --chmod=0755 rewire.sh /usr/local/bin/kubendt-rewire-tc

ENTRYPOINT ["/usr/local/bin/kubendt-entrypoint"]
