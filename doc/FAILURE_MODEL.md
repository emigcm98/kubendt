# Failure model

What KubeNDT survives, what it loses, and what you have to fix by hand. The short version: the cluster is the source of truth for the topology and for everything KubeNDT knows about it (the histories, the layouts, the files, the users and tokens), the backend keeps nothing of its own, so the platform recovers from most of its own failures on the next request, and between operations it reads the lab pods every few seconds to put back the configuration of one Kubernetes recreated behind its back.

## Where state lives

| State | Where | Survives backend restart | Survives losing the backend volume |
| --- | --- | --- | --- |
| Topology (nodes, links, IPs from the CRDs) | Kubernetes: StatefulSets, Meshnet Topology CRDs, ConfigMaps, Secrets | yes | yes |
| Configuration applied to nodes (routes, bridges, OSPF, NAT, qdiscs) | inside the pods, plus the pod's history in its namespace | yes | yes, it is in the cluster |
| Operation history (what replay uses) | one `kubendt-internal-history-<pod>` ConfigMap per pod in the namespace, the rows an older backend kept in SQLite `driver_operation_history` moved there on the first touch | yes | yes, it is in the cluster |
| Link attributes (the shaping, `mtu` and extra addresses a link declares) | the `kubendt/link-attrs` annotation on the Topology object of the pod the topology named, read once from SQLite `link_attributes` where an older backend left rows | yes | yes, it is in the cluster |
| Node positions and annotations of the graph | the `kubendt-internal-layout` ConfigMap of the namespace, mirrored into SQLite `node_positions` while a database is open, and `kubendt-internal-layout-<namespace>` in the `kubendt-system` namespace once the namespace is deleted keeping it | yes | yes, it is in the cluster |
| Files of the namespace file manager | one ConfigMap per file, a Secret when sensitive, in the namespace (`kubendt-file-*`, `kubendt-secret-file-*`), the same object the pods mount; what an older backend kept under `FILES_BASE_PATH` moves there on the first touch | yes | yes, they are in the cluster |
| `sensitive` flag of files | the kind of the file's object, a Secret | yes | yes |
| Link uids | read from the Topology objects of every namespace when a deploy needs one | nothing kept | nothing to lose |
| Operation locks | a `kubendt-internal-lock` Lease in the namespace, renewed while the operation runs | yes | taken over by the next operation once it expires, a minute at most |
| Pod claims | a `kubendt-internal-recovery-<pod>` Lease in the namespace while a Restart or the recovery puts that pod's configuration back | yes | taken over once it expires, a minute at most |
| Whether a pod carries its configuration | the `kubendt/applied` annotation on the pod, with `kubendt/applied-sandbox` next to it, written when a deploy, a modify or a Restart leaves it configured; a pod Kubernetes makes anew has none | yes | yes, it is in the cluster |
| Whether a namespace's pods were taken as configured | the `kubendt/recovery-adopted` annotation on the namespace, set when KubeNDT makes it or the recovery first sees it | yes | yes, it is in the cluster |
| Admin password, API tokens | Secrets in the system namespace of the cluster in use (`kubendt-user-admin`, `kubendt-token-<id>`), what an older backend kept in SQLite moved there on the first bind | yes | yes, they are in the cluster |
| Browser sessions | a signed cookie, the key a Secret in the system namespace (`kubendt-internal-session-key`) | yes, every backend of the cluster accepts them | yes, the key is in the cluster |

SQLite is optional. When `KUBENDT_DB_PATH` names a file (`/data/kubendt.db` on the `backend-db` volume in compose) or a `kubendt.db` sits in the working directory, it is opened and what an older backend kept in it moves to the cluster as it is touched; a new install needs none.

## Backend failures

**Process restart** (crash, OOM, upgrade). Nothing is lost. A lock a dead backend left behind is a Lease that expires within a minute and the next operation takes it over, and the backend lists namespaces by the `kubendt/enabled` label and topologies from the CRDs, so it sees and operates whatever is deployed. A replacement backend on another machine, or the pod Kubernetes starts in its place, does the same as long as it reaches the cluster.

**Interrupted operation.** A deploy that dies half way leaves the resources it created in the cluster. The next deploy into that namespace is refused with `409 already has a deployed topology`, because the guard looks at the cluster. Recovery is one call: `DELETE /network/clear-topology/{namespace}` removes the StatefulSets, the Topology objects, the node ConfigMaps, the mounts of deleted files, the lock and the history of that namespace, keeps its files and its layout, and the deploy can be repeated. A deploy whose pods never become Ready rolls itself back the same way. A modify or a restart that dies mid way leaves the affected pods in whatever state Kubernetes left them, and the heal pass of the next modify, or a Restart of the pod, brings them back. A modify that stops halfway can be sent again: a link left declared at one end only is deleted or added again.

**Lost database or volume.** Nothing, once its rows have moved: the topology, the history the replay uses, the layout, the files, the admin password and the API tokens are objects of the cluster, and a replacement backend with the kubeconfig carries on with them, browser sessions included.

**Wrong cluster or credentials.** With no kubeconfig or no permissions the API answers errors and the dashboard shows the cluster as unreachable. Nothing is modified.

**The cluster's API does not answer.** At start the backend does not exit: it serves the UI and the health endpoints, `/readyz` answers 200 with `checks.kubernetes: unreachable`, and a login or any other request answers 503 `CLUSTER_UNREACHABLE`, with a session or a token too, since the accounts live in the cluster and nothing is read or written until it answers. It asks again every few seconds and binds by itself. The UI shows a page saying so in place of the login, and a page that was open keeps its session. Lost while running, sessions hold, `/readyz` and a notice in the UI say it, requests to the cluster fail with the API's own error and the recovery of pods waits. Nothing is modified either way.

**The backend does not answer.** The UI's nginx stays up and answers 502 for `/api`: it resolves the backend's name when a request needs it, so it starts before the backend and follows it to a new address. The UI says the backend is not answering and goes on by itself when it is back.

## Cluster and pod failures

**Pod recreated by KubeNDT** (the Restart action, a modify that restarts a peer, the heal pass). Handled. The link pass puts the MTU and the extra addresses of its links back (with KubeNDT Meshnet the daemon does, from the Topology), the pod's history is replayed in order, the neighbours' operations that touch the interface Meshnet recreated (bridge membership, addresses, routes, qdiscs) are re-applied, guest-VM neighbours get their TC redirect rewired (KubeNDT Meshnet keeps the neighbours' interfaces, so nothing is done to them), and a command that fails while a daemon is still starting is retried before the operation is given up on. Restart latency is bounded by the node's `terminationGracePeriodSeconds` (2 s by default) plus its image start and readiness time.

**Pod recreated behind KubeNDT's back** (`kubectl delete pod`, eviction, node failure). Handled, unless `KUBENDT_RECOVERY=off`. A pod KubeNDT leaves configured carries the `kubendt/applied` annotation and a pod Kubernetes makes anew has none, so the backend, which reads the lab pods of the cluster every five seconds, takes a Ready pod without it for a recreated one and does what a Restart does once the old pod is gone: the link pass, the replay of its history and, on the stock Meshnet, of its neighbours' operations. It takes the namespace's lock and the pod's claim meanwhile, so a deploy, a modify or a clear of that namespace and a configure or a Restart of that pod answer 409 until it ends, seconds as a rule. The pod's events say what was put back (`Recovered`).

This replay never shortens a history: an operation that fails stays in it, the pod is recreated and tried again from nothing, three times with a growing wait, and then left with `recovery: failed` in the pod listing, why in `recoveryError`, a red dot on the graph and a `RecoveryFailed` event. A Restart of the pod tries again, as a user's Restart always did, dropping what cannot be applied. A pod found with its configuration half applied and nobody working on it, a backend that died in the middle, is recreated and recovered the same way.

**Container restarted in place** (a process that crashed, an OOM kill, a liveness failure). The pod and its network namespace stay, so what lives in the kernel is still there: addresses, routes, a Linux bridge and its ports, iptables rules. What the node's process held is gone: the configuration of FRR's daemons, an Open vSwitch bridge, a P4 switch's program and ports, the whole guest of a VM. The stamp carries the restart count it was written at, so the sweep sees the difference. A host, a Linux router or a Linux bridge is only stamped again, unless its history holds an action that leaves a process running (`nat64_enable`) or a `custom` one, which could have. That holds while the pod is in the sandbox it was stamped in (`kubendt/applied-sandbox`, the time Kubernetes says the sandbox was made): a sandbox made anew, after its worker rebooted for one, is the same pod by name and UID with an empty network namespace, and then every node is recreated, these too. Any other node has its pod recreated and recovered as above, at once, without waiting for a VM to boot in place: a replay on the same pod would run on top of what the kernel kept. What was typed by hand in such a pod's kernel goes with it. A pod recreated three times in ten minutes whose container restarts again is left `failed` with `its container keeps restarting`, until a Restart.

A lab that was running before a backend with the recovery first saw it is taken as it is, its pods stamped without a replay and the namespace marked (`kubendt/recovery-adopted`), so what was recreated before that still needs a Restart. A backend older than the stamp must not run next to one that recovers: it stamps nothing, and its pods would be recovered on top of what they have.

On the stock Meshnet a recreated pod may stay in `ContainerCreating` with `rename link kokoNNN -> ethX: file exists`: Meshnet failed to clean the peer end of a cross-worker link, the pod never gets Ready and so is never recovered. Delete that interface in the peer pod (`ip link del ethX`) and the kubelet's next retry succeeds. The Restart action avoids this because it removes the peer ends before deleting the pod, and KubeNDT Meshnet does not leave them.

**Worker node down.** A node is a StatefulSet, and Kubernetes does not make a StatefulSet's pod anew while the old one may still run: with the worker unreachable its pods stay `Terminating` until the worker returns, its Node object is deleted or it is marked out of service (`node.kubernetes.io/out-of-service`), which is the administrator's call. Once Kubernetes does recreate them, on that worker or on another, they are recovered as above. With KubeNDT Meshnet a pod is recovered as soon as the Meshnet daemon runs on the worker it landed on, whatever the state of the others. On the stock Meshnet, whose passes read every pod of the namespace, the recovery waits until Meshnet is ready on every node again. Pods pinned with `nodeName` to that worker stay Pending until it returns. Links to pods on other workers switch between veth and VXLAN if the placement changes, `GET /network/links` shows the current realization.

**Meshnet not running.** The dashboard shows it and the deploy is refused, since pods would come up with no links wired. A Meshnet pod restarting while a deploy is in progress shows up as missing interfaces, which the heal pass repairs by restarting the affected endpoints, at most two rounds.

## What stays manual

- A pod whose recovery gave up, or one recreated before the recovery adopted its namespace: one Restart per pod through the API.
- On the stock Meshnet, a cross-worker peer interface left behind by an external recreation: `ip link del` in the peer pod.
- Anything applied inside a pod by hand (shell) is not in the history and is not replayed.
- Internal state of the workloads themselves (routing tables learnt by protocols, 5G sessions, database contents) is theirs to rebuild. Replay restores what KubeNDT applied, not what the processes derived from it.
- Backups. KubeNDT's state is in the cluster's etcd with everything else, so the cluster's backup is the one that covers it; there is no volume of KubeNDT's own to save.

## Control-plane resources

The backend and the UI run outside the twin's namespace: on the KubeNDT host, as containers of the compose stack, or as the two pods of `kubendt-system` when installed in the cluster. The per-namespace resource figures Kubernetes reports for a twin do not include them, so measure them apart (`docker stats` on the compose stack, the process on the host, or `kubectl top pods -n kubendt-system`) and report both numbers.
