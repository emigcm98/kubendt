# Experiments

Scripts that measure KubeNDT through its public API and `kubectl`. They produced the figures in the paper's evaluation and they are the way to reproduce them, or to re-measure after a change. They need a real cluster and a running backend, so they are not part of CI.

## Prerequisites

- Python 3.10 or newer, standard library only.
- `kubectl` pointing at the cluster the backend manages (`KUBECTL_CONTEXT` selects a context). metrics-server for the footprint and telemetry scripts, two workers for the placement ones, KVM on a worker for the VM ones, and for the regression's example 14 the XRd node image on the workers.
- A backend. `KUBENDT_URL` (default `http://localhost:8080`) plus `KUBENDT_PASSWORD` or `KUBENDT_TOKEN`, or a backend started with `KUBENDT_AUTH_DISABLED=true`.
- Images pulled on every worker before timing anything. `deploy_scaling.py` does one unrecorded warmup deploy for that.

The measuring scripts take `--runs`, `--out`, `--keep` and `--help`. `gen_topology.py` and `inventory.py` have flags of their own, and the regression keeps an example with `KEEP`. `SITE_IMAGES=<registry path>` makes the regression and the matrix take VyOS, XRd and EXOS from a private registry instead of `localhost/`. Namespaces are named `exp-*`, `matrix` for the matrix and each README's own for the regression, and removed at the end unless kept.

## Scripts

| Script | What it measures | Main knobs |
| --- | --- | --- |
| `matrix.py` | The test matrix: one lab with a node of each kind it knows (host, Linux router, FRR, Linux bridge, Open vSwitch, P4 switch, VyOS, and EXOS with `--exos`), each with a neighbour on its own worker and one on another, and each event taken through each kind (a link given and taken live, shaping, an MTU and an address changed on a running link, a restart, a pod deleted or evicted behind KubeNDT, and on request a container stopped, a move to the other worker, the Meshnet daemon restarted, a worker restarted, an interface deleted in the node). After every event, on every kind: the wiring and the daemon's status against the pod, what the node was configured with, the traffic, nothing left behind, the same interfaces. Run before a release, next to the regression. | `--kinds`, `--events`, `--nodes`, `--move`, `--daemon`, `--reboot`, `--keep` |
| `regression.py` | The `deploy/examples/` end to end, as their READMEs describe, with a restart per example to exercise replay, then what a deploy and a modify refuse and what a scale keeps of a link, on a lab of two hosts, two accounts on one lab (password policy, quota, sharing by level, the namespace's options) and a lab that pulls from a private registry the run starts on a worker. An example with a failed check keeps its pods' placement and logs, its events and its Topologies' status in its result file. Release gate. | example numbers, `checks`, `users` or `registries`, `KEEP`, `SKIP_RAW`, `EXTERNAL_FROM` (the published services of examples 4 and 6 from outside: `local` or ssh hosts that reach their uplinks) |
| `deploy_scaling.py` | Deploy time by topology size, with the per-pod timeline: creation and readiness spread, critical path, platform overhead over the Kubernetes path, affine fit. Also times a fixed topology (`--topology`, `--configure`). | `--sizes`, `--shape`, `--image` |
| `configure_throughput.py` | One action to every pod at once: wall time, sequential-equivalent time, speedup, per-pod exec time. | `--sizes` |
| `modify_vs_redeploy.py` | Each in-place operation (add/delete node, add/delete link, scale up/down, restart) against clear + deploy: time, pods recreated, unavailability per pod, loss on a link nobody touched. | `--nodes`, `--grace` |
| `restart_latency.py` | One restart split into preparation, termination, scheduling, sandbox and CNI, container start, readiness, detection, replay of the pod's history, re-application on its neighbours. | `--grace`, `--depth` |
| `replay_verify.py` | Snapshot, restart, snapshot, diff: addresses, routes, FRR config, NAT, bridge ports, qdiscs, on the restarted pod and its neighbours, with pings across routers before and after. Then replay time against history depth with mixed actions. | `--targets`, `--depth`, `--vyos-image` |
| `placement_fidelity.py` | Same-worker (veth) against cross-worker (VXLAN) link: MTU, largest DF packet, RTT, loss, TCP throughput and retransmissions, UDP loss and jitter, pod CPU. `--vyos-image` adds the QEMU/TAP path. | `--workers`, `--udp-rate` |
| `tc_fidelity.py` | netem delay and loss and tbf rate as configured against as measured, with the qdisc read back through the API and a stated tolerance. `--composite` applies the three in one netem, `--models` checks the jitter distributions and a Gilbert-Elliott loss, `--offload` compares TCP with the segmentation offloads on and off, `--tcp-loss` sends one TCP stream through a netem loss and counts the segments retransmitted per packet dropped (about one where the loss is applied per packet, as KubeNDT Meshnet does, several where the qdisc sits in the pod), `--qos` measures ping RTT under bulk load with and without an htb priority class. | `--delays`, `--losses`, `--rates`, `--cross`, `--composite`, `--models`, `--offload`, `--tcp-loss`, `--qos` |
| `vm_scaling.py` | VyOS VMs against FRR containers, 1 to N routers: deploy time split by phase, readiness (guest boot) and footprint. | `--sizes`, `--node-selector` |
| `footprint.py` | Steady-state CPU and memory per pod and per namespace from the same samples, plus the backend process or container and the in-cluster helpers. Deploys a topology first when asked, importing a zip of mounts before it. | `--namespace`, `--topology`, `--configure`, `--zip`, `--backend-pid` |
| `telemetry_overhead.py` | Latency of the endpoints the dashboard polls and backend CPU and memory under N concurrent pollers. | `--namespace`, `--clients`, `--period` |
| `inventory.py` | Versions, node resources, image digests, compressed and unpacked sizes, entrypoints and readiness probes for a set of topologies or a namespace. | `--topologies`, `--namespace` |
| `gen_topology.py` | The synthetic topologies the scripts use (sparse, ring, line), importable and as a CLI. | `--shape`, `--sizes` |

`common.py` holds the API client, the kubectl helpers, the timeline math and the result recorder.

## Pictures of the examples

`pictures/pictures.js` makes the graph pictures the example READMEs show (`doc/images/tests/`). It deploys each example on the cluster the backend points at, with the layout its topology file carries, exports the graph through the UI's own Export > Image (PNG at 2x, white background, a 24 px margin), applies the modify steps an example's second picture needs, and deletes the namespace. It needs a backend, the UI and Chromium:

```bash
cd experiments/pictures && npm ci
KUBENDT_API=http://localhost:8080 KUBENDT_UI=http://localhost:3000 KUBENDT_PASSWORD=admin123 node pictures.js            # all the examples
node pictures.js 2-test-frr-ospf-rip 3-test-modify-ospf                                                                  # some of them
```

`CHROME` names the browser (default `/usr/bin/chromium-browser`), `OUT` the folder the pictures land in, `--keep` leaves the namespaces deployed. The namespaces are the ones the READMEs use, so a namespace that already exists stops the run.

## Output

Each run writes `results/<script>/<timestamp>/` with `meta.json` (backend version, repository commit, cluster nodes, the Meshnet it ran on with its image digest per node and whether its CRD is the fork's, arguments with any password or token redacted), `rows.jsonl` appended as the run goes, `rows.csv` and `summary.json` at the end, `notes.log`, and the raw API responses the run relied on. `results/` is ignored by git. The data behind the paper lives in its artifacts repository, not here.

## Reading the numbers

- Restarts always go through `PATCH /pods/restart`. A pod deleted with a raw `kubectl delete pod` gets its history back too, from the backend's recovery a few seconds after it is Ready, unless the backend runs with `KUBENDT_RECOVERY=off`.
- The timeline mixes two clocks, Kubernetes stamps at 1 s resolution and backend milliseconds. `doc/TIMING.md` explains the fields and why phases are a critical path, not a sum.
- Ready means something different per node type. For a plain container it is the image up, for VyOS the guest's HTTP API answering, for FRR its daemons answering, for OVS `ovsdb-server` up. Compare readiness figures with that in mind.
- The default host image is `alpine:3.24.2` running `sleep infinity`, chosen because it is Ready as soon as it runs and other platforms can run the same thing.
