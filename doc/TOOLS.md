# Capture, trace and throughput

The three tools of a node's and a link's menu, and how the backend runs each. Where a tool runs by kind of node, and what a guest image must ship to offer one, is in [DRIVERS.md](DRIVERS.md#where-a-tool-runs).

## The toolbox

There is no dedicated pod for any of them. They run in the pod's **toolbox**, an ephemeral container injected into the target pod. All containers of a pod share the network namespace, so it sees the pod's link interfaces (`ethN` from Meshnet, `tapN` created by a VM image's entrypoint).

Capture, the trace, the throughput test, traffic control and the Network tools shell of the node menu share one toolbox per pod. `helpers.EnsureToolbox` reuses the running one, whichever tool injected it, or injects a fresh `toolbox-*` container and waits for it, serialized per pod so concurrent tools converge on one. It lives as long as the pod, since a NAT64 translator or a DHCP client may run in it, and the pod's deletion collects it. Code: `backend/helpers/toolbox.go`.

Image: `ghcr.io/emigcm98/kubendt-toolbox:<backend version>` by default, built from `deploy/custom_images/toolbox/` and published with every release (`latest` for a development backend), with every tool the backend execs and `nft` for whoever opens its shell. Override it with `KUBENDT_TOOLBOX_IMAGE` (`KUBENDT_CAPTURE_IMAGE` still works), `nicolaka/netshoot` carries the same tools. The container is granted `NET_RAW` and `NET_ADMIN`. It needs a cluster with ephemeral containers (GA since Kubernetes 1.25).

## Packet capture

Live capture on one interface, shown in the UI as a Wireshark-like panel: packet list, protocol tree, display filter and `.pcap` export. It is always taken in the pod (`ethN` or `tapN`), never inside a guest VM, so one code path covers every node.

A single `tshark` per run writes the full `.pcap` (`-F pcap`, classic format) and prints the standard Wireshark columns (No, Time, Source, Destination, Protocol, Length, Info) as line-buffered TSV (`-T fields` with `_ws.col.*`). The backend execs it in the toolbox and forwards each line to the browser over a WebSocket. Cancelling the exec, on Stop or when the socket closes, kills `tshark`, and that is the clean stop. See `helpers.BuildCaptureCommand` and `handlers.CaptureWebSocket`.

- **Detail**: on click, one packet is dissected again from the saved pcap (`tshark -r … -Y "frame.number==N" -T json`), which gives Wireshark's real tree.
- **Export all**: `cat` the pcap. **Export filtered**: `editcap -r … <ranges>` for the frame numbers that match the display filter.

Each run writes its own `/tmp/kubendt-capture-<runid>.pcap`. A reused toolbox hosts successive runs (start, stop, reconnect, clear), and two `tshark` writing one path, the new one and an old one that has not exited yet, leave a corrupt pcap. The run id reaches the client in the WebSocket `meta` frame and comes back on download, detail and clear as `?pcap=<runid>`.

A WebSocket keepalive (server pings and a read deadline, the browser answers by itself) keeps a capture on an idle interface alive. On a drop the panel reconnects, naming the toolbox that holds its pcap.

Endpoints under `/capture/*` (Swagger tag **capture**): `ws` (stream), `pcap` (download), `clear`, `packet` (detail). Code: `backend/helpers/capture.go`, `backend/handlers/capture.go`. UI: `frontend/src/components/CapturePanel.js`, opened from `EdgeContextMenu.js` and `LinkInfoPanel.js`.

## Path trace

Traces the real L3 path from a source pod to any address or hostname and animates it on the graph. An envelope hops node by node along the lit edges, with step and scrub controls, a red ✕ when it is dropped or a green ✓ when it arrives, and an optional table of latency and loss per hop. The pods run a real dataplane, so this is the path the traffic takes, not a simulation.

The probe needs the node's IP stack: a container node runs it in its toolbox, so any image works with nothing to install, and a VM node runs it inside the guest when its driver declares the tool. `helpers.ToolRunner` decides, for the trace and the throughput test alike. The pod listing and `GET /drivers` publish each node's `tools`, so the menus offer what a node can run and show the rest dimmed with the reason.

### Hops and nodes

Every hop address is mapped back to a node. `helpers.BuildTraceIPIndex` builds the index first, from the addresses declared on the topology's links and the live ones of every pod (`ip -o addr show`, which keeps the MAC-less TUN devices such as `ogstun` and `uesimtun0`, so tunnel endpoints resolve). A guest VM is asked inside the guest through its driver's wrapper, a router with no tools in its dataplane (freeRtr, XRd) through its driver's own read of its interfaces, and an address on `lo` counts like any other, so a trace to a router's loopback ends on that router. `helpers.AnnotateTraceHop` tags each hop:

- `l3`, resolved to a node. The path from the previous hop is the shortest one over the links (`BuildTraceTopology`, `BFSPath`), so the packet animates through the switches on that segment.
- `tunnel`, resolved but with no topology path from the previous hop, like a GTP-U tunnel from UE to UPF. Drawn as a dashed overlay edge. When both ends sit on the same external-network node they share a physical L2 segment, and the frontend routes it through that node instead.
- `external`, a real address outside the topology. Private ranges show as "external network", public ones as the internet.
- `timeout`, no reply for that TTL.

Each step of an `l3` path is a leg with its cable (`TraceHop.Legs`, in `helpers/trace_legs.go`): the pods and the interfaces at its ends, which is how the graph draws it on the right one of several links between two nodes. A leg is known when the interface the hop answered from names it and it lies on a shortest way there, or when it is the only cable between its two nodes and the way crosses nothing but switches. The rest are `estimated`, dotted on the graph and marked in the hop list: a way that crosses a node which would have answered and did not (under a tunnel, past a router that timed out), and a cable among several that nothing told apart. A Linux router signs its answer with the address of the interface the answer leaves by, so over parallel cables with an asymmetric return the known leg is the reply's, not the probe's. VyOS signs with the one the probe came in by.

### Modes and verdict

Trace mode runs `traceroute`, ICMP by default (`-I`), UDP, or TCP through `tcptraceroute` (BusyBox `traceroute` has no `-T`). It streams line by line for the live animation and gives up after three hops in a row with no reply (`MaxConsecutiveTraceTimeouts`) instead of going on to `-m 30`.

Metrics mode runs `mtr -n --json -c <cycles>` once and parses the report into the same hops, adding loss, average, best, worst, last, jitter (StDev) and gmean.

The verdict is `unreachable` when a router answers ICMP `!N` or `!H` (red ✕), `delivered` when the destination replies (green ✓), or `unreached` when replies just stop. That last one stays amber, since it may be a host that filters ICMP and not a drop.

Both modes go through `helpers.RunTrace`, with an `emit(hop)` callback. The WebSocket forwards each hop live and the REST handler collects them into one document. A hop is emitted again, with its TTL, when the next one settles which cable it took, and both ends replace it in their list.

### Endpoints

Swagger tag **trace**. The source node must be L3-capable, so a switch is refused.

- `GET /trace/ws/{namespace}/{podName}` (WebSocket) streams `meta`, `status`, `hop` and `error` frames for the animated panel. It is one-shot, and closing the socket cancels the probe.
- `GET /trace/run/{namespace}/{podName}?dest=&method=&metrics=&cycles=` runs the same probe and returns it as one JSON document (`source`, `destination`, `method`, `mode`, `outcome`, `startedAt`, `finishedAt`, `hops`), the shape of the panel's JSON export.

Code: `backend/helpers/trace.go`, `backend/helpers/trace_legs.go`, `backend/handlers/trace.go`. UI: `frontend/src/components/TracePanel.js` and the packet and edge overlay in `InnerGraph.js` (`traceLegs.js` finds the edge of a leg), launched from the node's `ContextMenu.js`.

### Limits

The UI runs one trace at a time, unlike capture. TCP probes go to port 80 and are IPv4 only, `tcptraceroute` having no IPv6. Loss and latency on intermediate hops can mislead, since routers often rate-limit ICMP while they forward, so only the last hop's numbers are to be trusted fully.

## Throughput tests

An iperf3 run between two pods. The backend starts the server on the pod that owns the destination address, on a port of its own from 5301 up so it never collides with a server the lab runs in the pod, waits for its listening line, then runs the client with `--json-stream` and forwards each interval as it is printed. The server serves one test (`-1`) and exits. `server=none` skips that and points the client at a server the lab already runs, as example 4's iperf-server does, and `server=<pod>` names the pod.

Options: `proto` tcp or udp, `duration` 1 to 120 s, `bandwidth` (iperf3 `-b`, the offered rate for UDP), `parallel` streams, `reverse`, `port`. The report carries one entry per interval (bytes, bits per second, retransmissions for TCP, datagrams for UDP) and the end totals from both sides, with jitter and loss for UDP and the CPU each end burned.

Endpoints under `/iperf/*` (Swagger tag **iperf**): `GET /iperf/ws/{namespace}/{podName}` streams `meta`, `status`, `interval`, `summary` and `error` frames and closing the socket stops the test, `GET /iperf/run/{namespace}/{podName}` returns the same run as one document. The source must be L3-capable. Both ends run through `helpers.ToolRunner`, so a VM node takes part when its driver declares `iperf`, as VyOS does. Code: `backend/helpers/iperf.go`, `backend/handlers/iperf.go`. The parser's tests run on recorded `--json-stream` output in `helpers/testdata`.

The panel (`frontend/src/components/IperfPanel.js`) is a floating window opened from Tools in the node menu, or from the link menu in either direction, which fills the address of the other end. It takes the destination from a node or an address, whether the backend starts the server or one already runs, TCP or UDP, duration, offered rate, streams and reverse, draws one bar per interval as the frames arrive, shows the end totals and exports the run as the JSON the REST endpoint returns.
