# The KubeNDT Cisco XRd router node: Cisco's own XRd control plane image with
# an entrypoint that hands a pod's interfaces to the router. Packaging only,
# nothing of Cisco's is changed.
#
# Cisco's image is not in this repository nor in any registry of KubeNDT's,
# and neither is this one: load your own first and build on it, see
# README-xrd.md. build.sh tags the result as the driver expects.

# The XRd release the driver was written against.
ARG XRD_VERSION=24.4.2
# Cisco's image as it was loaded and named on this host.
ARG BASE=localhost/xrd-control-plane:${XRD_VERSION}
FROM ${BASE}

# The revision of what this folder adds. The image's tag is the XRd version
# and this one, 24.4.2-1, and the driver knows exactly that image.
LABEL org.kubendt.revision="1"

COPY --chmod=0755 entrypoint.sh /usr/local/bin/kubendt-entrypoint
COPY --chmod=0755 ready.sh /usr/local/bin/kubendt-ready

ENTRYPOINT ["/usr/local/bin/kubendt-entrypoint"]
