# KubeNDT: Concrete Implementation Mechanisms

## 1. Driver Architecture & Resolution

### 1.1 Generic Driver Registration System

**Files**: `backend/drivers/registry/registry.go`, `backend/drivers/register_all.go`

The system uses Go generics with a reflection-based registry:

```
Registry Pattern:
  - Register[T Driver](ctor func() T)    // Generic registration
  - NewByName(name string)               // Retrieve driver by name
  - ResolveDefaultForType(t string)      // Get default driver for type
  - ValidDriversForType(t string)        // List valid drivers for type
```

**Registry Structure**:

- `registry`: map[string]reflect.Type, driver name → concrete type
- `registryType`: map[string]string, driver name → logical type (host|switch|router)
- `DefaultDriverByType`: map specifies default driver per type

**Registration Process**:

1. Each driver has a `NewXxxDriver()` constructor returning `*XxxDriver` implementing `Driver` interface
2. Constructor called, extracts Name() and Type() from instance
3. Stores reflect.Type in registry with validation that Name/Type are non-empty
4. NewByName() uses reflection to instantiate new instances from stored type

**Registered Drivers** (in register_all.go; how to write one is in [DRIVERS.md](DRIVERS.md)):

- `HostDriver` (type: host), basic IP manipulation
- `HostDriver` (type: host), L2, L3, TC with ReplaceIP override
- `LinuxSwitchDriver` (type: switch), Linux bridge operations, routing on its VLAN interfaces too
- `OpenVSwitchDriver` (type: switch), OVS-specific operations
- `LinuxRouterDriver` (type: router), IP routing + TC
- `FRRRouterDriver` (type: router), FRR router with OSPF capability via vtysh
- `VyOSRouterDriver` (type: router), VyOS-specific driver for QEMU-based VyOS nodes; implements L2, L3, NAT and OSPF via VyOS CLI; also auto-adds `/dev/kvm` device mount

### 1.2 Capability Interface Contracts

**Files**: `backend/capabilities/*.go`, `backend/actions/*.go`

**Interfaces** (defining capability contracts):

- `L2Capable`: LinkUp(iface), LinkDown(iface)
- `L3Capable`: SetIP, ReplaceIP, RemoveIP, SetDefaultRoute, RemoveDefaultRoute, Add/RemoveStaticRoute, Add/RemoveDNSNameserver, Add/RemoveDNSSearch
- `NATCapable`: EnableSNAT, DisableSNAT, EnableDNAT, DisableDNAT
- `FirewallCapable`: AddFirewallRule, RemoveFirewallRule, SetFirewallPolicy
- `SwitchCapable`: SetupBridge, TeardownBridge, Add/RemoveInterfaceToBridge
- `VLANCapable`: VLANSetAccess, VLANSetTrunk, VLANClearPort
- `SubinterfaceCapable`: AddVLANSubinterface, RemoveVLANSubinterface
- `LoopbackCapable`: AddLoopback, RemoveLoopback
- `STPCapable`: STPEnable, STPDisable, STPSetBridgePriority, STPSetPort
- `OpenFlowCapable`: SetController, RemoveController, SetFailMode, AddFlow, DeleteFlow (Open vSwitch only)
- `OSPFCapable`: OSPFAddNetwork, OSPFRemoveNetwork, OSPFSetRouterID, OSPFRemoveRouterID, OSPFPassiveDefault, OSPFRemovePassiveDefault, OSPFNoPassive, OSPFRemoveNoPassive, OSPFOriginateDefault, OSPFRemoveOriginateDefault, OSPFMTUIgnore, OSPFRemoveMTUIgnore

**Capability Bases** (default implementations):

- `L2Base`: Returns `[][]string` with `ip link set <iface> up|down`
- `L3Base`: IP addr, route, DNS operations with idempotent shell commands
- `SwitchBase`: Linux bridge commands (brctl)
- `NATBase`: iptables SNAT/DNAT rules
- `FirewallBase`: iptables filter rules placed by the number in their comment, run from the toolbox when the image has no iptables

Traffic control has no capability base. Its `tc` command builder is universal and lives in `helpers`, and shaping runs on any pod through the pod's own `tc` or a toolbox fallback.

**Embedding Pattern**:

```go
type HostDriver struct {
  drivers_meta.Meta          // Provides Name(), Type()
  capabilities.L2Base        // Embedded, provides LinkUp/LinkDown
  capabilities.L3Base        // Embedded, provides IP operations
}
```

Drivers can override methods (e.g., HostDriver overrides ReplaceIP with idempotent shell check).

### 1.3 Driver Resolution for Pods

**Files**: `backend/helpers/driver_resolver.go`, `backend/helpers/configurator.go`

**GetDriverForPod(namespace, podName) → interface{}**:

1. Fetches pod object from Kubernetes
2. Reads the `kubendt/driver` label for the driver name (every pod has one, including QEMU pods, since the runtime is now derived from the driver itself via `drivers_meta.RuntimeProvider`)
3. Calls `drivers_registry.NewByName(drvName)` to instantiate driver
4. Returns `interface{}` (to be type-asserted by consumers)

**ResolveDriverExecutionPlanForPod(namespace, podName, driver, action) → (executor, [][]string, error)**:

1. `actions.Lookup(action.type)`: an unknown type is an error
2. `Validate`: required fields, kinds (iface, cidr, ip, port, executor) and the protected interface "eth0", which only the SNAT toggles, a port forward and a firewall rule may name
3. `Supports`: the driver must implement the action's capability interface. Universal actions (`custom`, `add_qdisc`, `del_qdisc`) match every driver, and a pod without a driver label
4. `GuestInterfaceMapper`, when the driver implements it: every interface param is translated to the guest name before the action runs
5. `Run`: the capability method builds the rows, e.g. `["ip", "addr", "add", "10.0.0.1/24", "dev", "eth1"]`
6. The executor is the action's own (universal actions), the one the request names (`custom` with `executor`), or the driver's (`ExecutorMeta`)

**Custom action type**:

- `type: "custom"` executes an arbitrary command without requiring a driver label on the pod.
- `command` field accepts a **string** (wrapped automatically in `["sh", "-c", <cmd>]`, enabling pipes/redirects) or an **array of strings** (used as-is for exact arg control).
- `executor` (optional) names a registered executor. The default is `kubectl`, the pod's container. On a VyOS node `ssh_qemu` runs the command in the guest shell and `vyos_ssh_cli` runs it as an op-mode command there.
- Pod does not need the `kubendt/driver` label. A pod can mix `custom` actions with driver-based actions, custom ones always succeed (if the pod exists), driver-based ones fail if no driver is found.
- A `custom` action runs every time it is asked for, it is never skipped as already applied.
- `driver_type` in history/response is empty (`""`) for custom actions.
- Example:
  ```json
  { "type": "custom", "command": "mongosh open5gs --eval 'db.subscribers.insertOne({imsi:\"001010000000001\"})'" }
  { "type": "custom", "command": ["sysctl", "-w", "net.ipv4.ip_forward=1"] }
  ```

**Driver Assignment** (ResolveDriversForNodes):

- QEMU nodes: error if explicit driver specified
- A node names its type, its driver or both; with the driver alone, the type is the driver's (`FillNodeType`)
- Non-QEMU nodes:
  - No driver → use default for node type (host/switch/router)
  - Explicit driver → validate registration and type compatibility
  - Returns error if driver unknown or type mismatch

---

## 2. Heal Pass Mechanism

### 2.1 Multi-Round Recovery Strategy

**File**: `backend/helpers/heal.go`, `HealMissingInterfaces(namespace, nodes, links, maxRounds=2)`

**Overview**: Bounded recovery strategy that progressively restarts pods to recover missing interfaces.

**Algorithm**:

```
FOR round = 1 TO maxRounds:
  1. Build desired link state from input
  2. Collect issues: for each link, check if both endpoints have their interfaces
     - Query pod "ip a" output, parse interface list
     - Skip pods that are terminating or not found

  3. If no issues → SUCCESS

  4. For each link with missing interfaces:
     - Round 1: Restart only the missing side (avoid restart cascades)
     - Round >1: Restart both endpoints (force clear meshnet skip state)
     - If both sides missing: intelligently choose one endpoint (uses pod type + missing count)

  5. Sleep(2*round seconds) and retry

  6. On final round: validate again, return error if issues persist
```

### 2.2 Interface Checking

**Function**: `podHasInterfaceWithRetries(namespace, podName, ifName, retries=3)`

- Executes `ip a` in pod via kubectl exec
- Parses output with regex to extract interface names
- Filters out eth0, localhost, tap* interfaces
- Returns (bool, reason) where reason explains why missing (pod-not-found, pod-terminating, interface-missing)

**Decision Functions**:

- `shouldCountAsMissing(reason)`: returns false for pod-terminating, pod-not-found
- `chooseRestartEndpoint()`: when both sides of link are broken, picks endpoint with:
  - Fewest total missing interfaces (spreads restarts)
  - Priority to routers/switches over hosts

### 2.3 Heal Pass Triggers

**File**: `backend/handlers/network.go`, `DeployNetwork()` handler

- Called at end of deploy after StatefulSets created and pods ready
- Mod workflow calls `HealMissingInterfaces` after topology setup
- Scale-up and Add now pre-declare both sides of every new link in the Topology CRDs AND pre-inject peer skip entries (`injectPeerSkipEntries`) before creating/patching StatefulSets. With both pieces in place the new pod's first CNI ADD materialises the veth on both ends in a single pass, so the post-modify heal pass typically passes with zero restarts (see Section 3.2 for the per-phase details).

### 2.4 Driver Operation Replay

**File**: `backend/helpers/driver_operation_history.go`

**ReplayDriverOperationsForPod(namespace, podName)**:

1. List all persisted operations for pod (ordered by ID)
2. Resolve driver from pod labels
3. `PlanActions` resolves every operation; one that no longer resolves (unknown, invalid, unsupported by the current driver) is pruned
4. `RunPlannedActions` executes them in order with retries: consecutive operations on one guest commit go as a single batch, a transient transport error (SSH not up yet) aborts the replay and keeps the operations, a permanent failure prunes the operation
5. Return DriverReplayStats{Total, Replayed, Pruned}

**One pipeline**: `PlanActions` and `RunPlannedActions` (`backend/helpers/action_pipeline.go`) are shared by the configure request, the replay, the peer replay after a restart and the link attributes of the topology. Each caller only adds its own bookkeeping: duplicate skips and results for configure, pruning for replay, warnings for link attributes.

**Persistence**: Operations stored in SQLite `driver_operation_history` table during modify/configure operations

- Fields: namespace, pod_name, driver_type, action_type, action_json (serialized ActionEntry)
- Indexed on (namespace, pod_name) and executed_at for efficient retrieval

---

### 2.4 MTU pass

Right after the heal pass of a deploy, and on a restart or a modify before the history of the recreated pods is replayed (and once more after the heal of a modify), `helpers.ApplyPlatformMTU` writes one MTU on every link of the namespace. Meshnet creates a veth at 1500 and a VXLAN at the worker NIC's MTU minus 50, and a bridge drops frames larger than its egress port without ICMP, so a uniform value is what keeps a lab independent of placement. The value is `KUBENDT_LINK_MTU` (default 1450), or the link's own `mtu` when the topology declares one (validated between 68 and the variable, at least 1280 with IPv6 addresses, stored in `link_attributes.mtu` next to the shaping and echoed by `get-network`); the `links` section of a configure request sets it on a running link with `RecordLinkMTUs`, which updates the row and runs the pass on the two pods of that link only. The pass lists the links from the Topology CRDs and the pods' workers, takes the heal pass's reads for the pods it listed (`HealMissingInterfaces` returns, per pod, the interfaces with their MTU, minus the pods it restarted and their neighbours) and reads the rest with one `ip -o link show` per pod (a sysfs loop when that does not parse), records per worker the MTU of every VXLAN end created since the backend started (a fresh device is born at the ceiling, the kernel reports no ceiling afterwards and only refuses to go above it, and an older device may already have been lowered by a pass), settles the namespace value (an explicit value above a known ceiling fails the operation naming link, worker and value; the default is lowered with a warning), and writes what differs, one interface at a time so a refusal names itself: a VXLAN end the kernel refuses when memory knew no ceiling fails an explicit value the same way, or lowers the default to what that end carries and writes every link again: one `sh -c` with the `ip link set` of every interface and tap per pod, then, for a VM guest, one read through the driver's interface inspector and a commit through its `GuestMTUSetter` (VyOS: `set interfaces ethernet ethN mtu N` by API) only when an interface reports another value. The VyOS pod gets `KUBENDT_LINK_MTU` in its environment, and its entrypoint sets the pod's `ethN` and `tapN` and writes `mtu` into the guest's boot config, so a deploy or a restart normally commits nothing. Nothing is persisted in the operation history; the pass simply runs again whenever pods are recreated. Cost: one exec per pod the heal did not read, one per pod with changes, one cached read per guest, in parallel, reported as `timeline.backend_ms.mtu`. The heal pass itself now costs one exec per pod instead of one per link endpoint. `GET /network/links` returns the namespace's value and the known ceiling of each VXLAN end; the interface listing carries each interface's `mtu`. The same per-pod script writes the addresses a link declares beyond the first on each end (`types.Addrs`, a string or an array in JSON; the extras live in `link_attributes.local_addresses` and `peer_addresses`, schema version 3, keyed from either end by `LoadLinkAttributes`), with `ip addr replace` so they are written every pass without a read, skipping the ones the pod's history removed (`addressesRemovedBy`); a VM pod's guest gets them from `KUBENDT_LINK_ADDRESSES` at boot and `setGuestLinks` commits the MTU and the addresses its inspector lacks in one commit. The pass reports them as `link_mtu.addresses`, and the interface listing carries every global address of an interface as `addresses`.

## 3. Deploy & Modify Workflows

### 3.1 Deployment Workflow

**File**: `backend/handlers/network.go`, `DeployNetwork(c *gin.Context)`

**Complete Flow** (13 steps):

```
1. Parse JSON request (nodes + links)
   - Validate: nodes ≥ 2, links ≥ 1

2. Validate namespace (enabled flag in k8s annotation)

3. Acquire namespace operation lock (prevents concurrent deploys)

4. Check topology state (must be empty)

5. Validate node types (host|switch|router)

6. Resolve drivers for nodes
   - QEMU nodes → driver=""
   - Non-QEMU → assign defaults or validate explicit drivers

7. Normalize replicas (0→1, cap at 128) and terminationGracePeriodSeconds (unset→2, must be >= 1)
   - Validate nodeName / nodeSelector against the cluster's nodes (one list per request, 400 on a miss)
   - Resolve the placement: the request's `placement`, else `KUBENDT_PLACEMENT`, else none (400 on a word that is neither pack nor spread); it is written on the namespace as the `kubendt/placement` annotation before any StatefulSet exists

8. Prepare link UIDs
   - Generate or retrieve unique UIDs per link from link_uid_registry
   - Same UID used for both endpoints (deterministic)

9. Create Topology CRDs
   - One Topology CRD per pod (node.Replicas times)
   - Topology.spec.links contains:
     {local_intf, local_ip, peer_pod, peer_intf, peer_ip, uid}
   - Link definitions resolved for replicas:
     "node-0" or "node-0" converted to actual pod names

10. Create ConfigMaps from mount files
    - Read from files/<namespace>/<filename>
    - Create ConfigMap named <nodename>-file-<sanitized-filename>
    - Skip if file doesn't exist (warn, continue)

11. Create StatefulSets for each node
    - Replicas = node.Replicas
    - Pod template includes labels:
      kubendt/type: node.Type
      kubendt/driver: node.Driver
      kubendt/runtime: "qemu" | "k8s-linux"   (derived from the driver via drivers_meta.RuntimeProvider; read everywhere through helpers.RuntimeOf, which also understands the kubendt/qemu label of pods from older versions)
    - Annotation: k8s.v1.cni.cncf.io/networks = meshnet
    - terminationGracePeriodSeconds from the node (default 2 s, not the Kubernetes 30 s)
    - nodeSelector / nodeName from the node, when set
    - a preferred pod affinity (pack) or anti-affinity (spread) toward the namespace's own pods on `kubernetes.io/hostname`, weight 100, from the namespace's placement; a modify's add reads the same annotation, a clear removes it
    - QEMU pods: Stdin=true, TTY=true, /dev/kvm added, Privileged=true
    - Any node without `commands`: Stdin=true, TTY=true, so an image whose entrypoint is a shell stays up
    - Non-QEMU pods: NET_ADMIN capability
    - Readiness probe: the node's `readiness` command when set, else the driver's, else none (Ready when running)
    - Routers/switches: net.ipv4.ip_forward and net.ipv6.conf.all.forwarding sysctls = 1

12. Wait for pods ready (watch on pod events, 180s timeout)
    - Then open the ports the nodes declare (`expose`): a NodePort Service per replica and port

13. Heal missing interfaces (bounded, 2 rounds)
    - Detects and recovers missing network interfaces
    - Restarts pods as needed

14. Set namespace topology state = true (in SQLite)
```

### 3.2 Modify Workflow (Add / Delete / Scale)

**File**: `backend/handlers/network.go`, `ModifyNetwork(c *gin.Context)`

A single modify request can contain any combination of `add`, `delete` and `scale` sections. The handler runs them in a fixed order so the resulting topology state is deterministic regardless of the user's payload order:

```
1. delete       (remove nodes/links)
2. scale-down   (shrink existing StatefulSets)
3. scale-up     (grow existing StatefulSets)
4. add          (create new nodes/links)
```

#### Add Phase: `ApplyAddToExistingTopology()`

```
1. Validation:
   - New nodes don't exist in namespace
   - Driver resolution for new nodes
   - Link validation (nodes/interfaces exist)

2. Prepare:
   - Assign/generate link UIDs (consistent with existing)
   - Create ConfigMaps for new node mounts

3. Declare CRDs FIRST (avoids heal restart):
   - Create Topology CRDs for new pods (new-pod side declared)
   - upsertAppendLinksInTopologies for all add.links (peer side declared)
   - injectPeerSkipEntries on every new pod (writes
     {link_uid, new_pod_name} to each peer.status.skipped so the
     new pod's first CNI ADD knows it must create the veth itself
     instead of waiting for the long-running peer to re-fire CNI)

4. Create infrastructure:
   - Create StatefulSets for new nodes
   - Wait for new pods Ready

5. Recovery:
   - Restart any existing QEMU peer that gained a new link
     (NICs are fixed at QEMU launch and require re-launch)
   - Restart one endpoint of every link added between two pods that
     already existed (Meshnet wires a link only on a CNI ADD, so such a
     link never appears on its own). Chosen with the heal pass's rule,
     skipped when the other end is a new pod or is being restarted anyway
   - Replay driver operations on restarted pods; the heal pass then only
     verifies the new links
```

#### Delete Phase: `ApplyDeleteOnExistingTopology()`

```
1. Validation:
   - Nodes/links exist in topology
   - Links reference valid pods

2. Modify topologies:
   - Remove links from Topology CRDs
   - Remove Topology CRDs for deleted pods

3. Delete infrastructure:
   - Delete StatefulSets (cascade deletes Pods)

4. Cleanup:
   - Restart affected pods (peers of deleted pods)
   - Replay operations on restarted pods
```

#### Scale Phase: `ApplyScaleDowns()` and `ApplyScaleUps()`

**File**: `backend/helpers/network_scale.go`

`BuildScalePlans()` first validates the requested replica counts against the current StatefulSets, rejects overlaps with `add.nodes` / `delete.nodes` and drops no-op entries (a `scale` that already matches the current count is logged and skipped). The plans are then split by direction so scale-downs and scale-ups run in sequence with clean state in between.

**Scale-down**, `ApplyScaleDowns()`:

```
For each scale-down plan (new < current):
  1. Compute orphan pods (ordinals [new, current))
  2. RemoveLinksReferencingDeletedPods (strip peer-side link entries)
  3. Delete orphan Topology CRDs
  4. Patch StatefulSet.Spec.Replicas = new
     (k8s terminates pods from highest ordinal downward)
  5. DeleteDriverOperationHistoryForPod for each orphan
```

**Scale-up**, `ApplyScaleUps()`:

```
For each scale-up plan (new > current):
  1. Compute new pods (ordinals [current, new))
  2. Pick the add.links that touch the new pods (relevantLinks)
  3. Declare CRDs FIRST:
     - CreateTopologyForPod for each new pod with relevantLinks
     - upsertAppendLinksInTopologies for the peer side
     - injectPeerSkipEntries on each new pod (same rationale as
       in Add Phase, avoids the heal restart)
  4. Patch StatefulSet.Spec.Replicas = new
  5. WaitForPodsReadyByName for the new ordinals only
  6. Return consumedUIDs so the handler strips these links from
     request.Add.Links before invoking ApplyAddToExistingTopology
     (otherwise ValidateInterfaceConflicts would see the interface
     as already in use on the just-materialised pod)
```

The scale phases reuse the same Topology / StatefulSet / driver primitives as Add and Delete, so the heal pass, soft-heal and replay all apply uniformly across the four lifecycle operations.

### 3.3 Soft-Heal Mechanism (Post-Modify)

**File**: `backend/handlers/network.go`, after add/delete

```
Soft-heal Phase (non-destructive heal):
1. Collect restarted pods from add/delete operations
2. Build links from Topology CRDs
3. Filter links touching restarted pods
4. Expand nudge set to include all peers of restarted pods
5. For each nudged pod:
   - NudgePodReconcile: Update pod annotation "kubendt/reconcile-at" = current timestamp
   - NudgeTopologyReconcile: Update Topology annotation "kubendt/reconcile-at" = current timestamp
6. No pod restart, no operation replay (just hints to external controllers)

This avoids expensive heal rounds by hinting to meshnet to re-process
these pods WITHOUT restarting them.
```

---

## 4. State Recovery

### 4.1 SQLite Schema

**File**: `backend/database/database.go`

All per-namespace tables carry a `cluster_id` column (the canonical cluster ID = `kube-system` namespace UID; see [ARCHITECTURE.md](ARCHITECTURE.md#cluster-scoping)) so identically-named namespaces in different clusters never collide. Queries filter by the active cluster's ID, resolved via `kubeclient.CurrentClusterID`.

The schema version is tracked with `PRAGMA user_version` and advanced by `applyMigrations`; the first released schema is version `1`.

**Tables**:

1. **node_positions**
   - (cluster_id, namespace, node_id) PRIMARY KEY
   - x, y: frontend visualization coordinates

2. **namespace_state**
   - (cluster_id, namespace) PRIMARY KEY
   - has_topology: 0|1 (whether topology deployed)
   - updated_at: timestamp

3. **namespace_operations**
   - (cluster_id, namespace) PRIMARY KEY (enforces single operation per namespace)
   - operation_type: "deploy-network" | "modify-network"
   - started_at: timestamp

4. **link_uid_registry**
   - id, cluster_id, uid, namespace, node_name, interface_name, peer_node_name, peer_interface_name
   - uid: generated or assigned UID per link (unique within a cluster)
   - Indexed on (cluster_id, uid) and (cluster_id, namespace)

5. **driver_operation_history**
   - id (primary), cluster_id, namespace, pod_name, driver_type, action_type
   - action_json: serialized types.ActionEntry (all action-specific fields)
   - executed_at: timestamp
   - Indexed on (cluster_id, namespace, pod_name) and executed_at

6. **namespace_file_meta**
   - (cluster_id, namespace, path) PRIMARY KEY
   - sensitive: 0|1 (materialise the file as a Secret instead of a ConfigMap)
   - updated_at: timestamp

7. **clusters**
   - cluster_id PRIMARY KEY
   - context_name, server, last_seen: readable registry of known clusters, mirrored to `FILES_BASE_PATH/clusters.json`

### 4.2 Operation History Flow

**Persistence**:

1. During `ConfigureNetwork()` handler: for each action executed successfully
   - Call `SaveDriverOperation(namespace, podName, driverType, actionEntry)`
   - Serializes actionEntry to JSON, inserts into driver_operation_history
   - Idempotent: no dedup, just appends

2. During pod restart (heal pass):
   - Call `ReplayDriverOperationsForPods(namespace, []podNames)`
   - Lists operations from DB, resolves driver, re-executes commands
   - Handles failures: prunes stale entries

### 4.3 Pod Restart & Recovery Sequence

**When pod crashes or is deleted/restarted**:

1. Kubernetes restarts pod (StatefulSet ensures recreation)
2. Pod mounts receive Topology CRD (meshnet populates networks)
3. Network interfaces appear in pod (meshnet creates veth pairs)
4. The backend heal pass detects missing interfaces (if partial)
   - Triggers RestartPod (kills + StatefulSet recreates)
5. Post-restart: ReplayDriverOperationsForPods
   - Reads history from driver_operation_history
   - Resolves driver from pod label
   - Replays all previous operations in order
   - Handles failures: removes entries or continues

### 4.4 Backend Restart Handling

**When backend restarts**:

1. Database persists all operations
2. Next modify/deploy call will replay operations on affected pods
3. Topology state stored in namespace_state (allows resume)
4. Operation locks released at deployment end (or timeout mechanism TBD)

---

## 5. VM-based Node Adaptation

### 5.1 QEMU Node Characteristics

**Definition**:

- A node is QEMU-based when its resolved driver implements `drivers_meta.RuntimeProvider` and returns `RuntimeQEMU` (e.g. `VyOSRouterDriver`). The internal `NodeSpec.Qemu` field is populated by `ResolveDriversForNodes` from that source; it is not user-input and is not exposed in the request/response JSON.
- Pod labels at deployment time:
  - `kubendt/runtime: "qemu"`; the backend reads it through `helpers.RuntimeOf`, which still understands the `kubendt/qemu` label that older versions set

### 5.2 Detection & Adaptation

**File**: `backend/handlers/shell.go`, `InteractiveShellWebSocket()`

**QEMU Detection**:

```go
helpers.IsGuestVM(podObj.Labels) // kubendt/runtime, or kubendt/qemu on pods from older versions
```

**Shell Mode Adaptation**:

- The modes a node offers come from `helpers.PodShells`: `sh` for every container, `toolbox` for every node that is not a VM, `serial` for a guest VM or a node with `shellMode: serial`, plus what the driver declares through `drivers_meta.ShellProvider` (`vtysh` on FRR, `vyos` on VyOS). The pod listing publishes them as `shells` and the node menu builds its Shell group from that list, with the toolbox shell among its Tools; a double-click opens the driver's own console, else the serial console, else the pod shell.
- `mode="serial"`: Uses k8s attach API (direct console, no pty allocation)
- `mode="sh"`: Uses k8s exec API with bash when the image has it, sh otherwise
- `mode="toolbox"`: exec of `sh` in the pod's toolbox (11.1), injected when the pod has none, which the terminal says while it waits. It is on the node's network with the tools its image lacks (`iptables`, `nft`, `tshark`, `mtr`), not in its filesystem or among its processes
- A declared mode: exec of the driver's command with a TTY
- Closing the window: Kubernetes does not kill what an exec started when its client goes, so the handler types Ctrl-C and then `exit` (a few times, for `vtysh` inside configure or a shell opened from the shell, after what the driver declares for its console), and cancels the stream two seconds later if the shell is still there. A socket that only drops (a proxy's idle timeout) gets Ctrl-U in place of Ctrl-C: what runs goes on and a half-typed line is cleared, not run. A serial console gets one `exit` and its stdin closed, which ends the attach
- `mode="auto"` (default): the serial console when there is one, the pod shell otherwise

### 5.3 Configuration Differences

**File**: `backend/helpers/pods.go`, `CreateNetworkStatefulSet()`

**QEMU-specific pod configuration**:

```
Container:
  - Stdin: true     # Enable STDIN for serial console
  - TTY: true       # Allocate TTY for terminal
  - Env injected via Downward API:
    - POD_NAME: metadata.name
    - POD_NAMESPACE: metadata.namespace
    (Used for MAC generation inside VM)

SecurityContext:
  - Privileged: true    (required for VM hypervisor)
  - NET_ADMIN: added

DeviceMount:
  - /dev/kvm         (auto-added if not present)
  - Additional devices from node.Devices

Volume:
  - HostPath mounts for all devices

PodSecurityContext:
  - Sysctls: net.ipv4.ip_forward=1 and net.ipv6.conf.all.forwarding=1 (routers and switches)
```

**Non-QEMU pods**:

```
Container:
  - Stdin: false
  - TTY: false
  - SecurityContext: NET_ADMIN only (not Privileged)

DeviceMount:
  - Only explicit devices from node.Devices
```

### 5.4 Driver Handling for QEMU

**Files**: `backend/helpers/driver_resolver.go`, `backend/drivers/meta/runtime.go`

The execution runtime (QEMU vs native Linux process) is declared by the driver, not by the user. Drivers that need a guest VM implement the `RuntimeProvider` interface:

```go
type RuntimeProvider interface {
    Runtime() string  // RuntimeQEMU | RuntimeNative
}
```

`VyOSRouterDriver` returns `RuntimeQEMU`. Every other driver omits the interface and defaults to native execution.

`ResolveDriversForNodes` resolves the driver name first (assigning the type default when empty, validating registration and type consistency), then sets `node.Qemu = (driver implements RuntimeProvider && Runtime() == RuntimeQEMU)`. Downstream code (StatefulSet labels, ConfigMap publisher, restart logic) reads `node.Qemu` exactly as before, only its source changed.

**Rationale**: the runtime is a property of the driver, not of the topology. The user picks a driver and the driver dictates whether QEMU is needed. This eliminates the previous error class where a topology could declare `qemu: true` with an incompatible driver, and it stops leaking an implementation detail into the public API.

### 5.5 Heal Pass Considerations

**QEMU pods in the heal pass**:

- Still participate in interface validation (if links reference them)
- Interfaces detected via `ip a` exec in the QEMU container
- Restart via pod deletion (no special handling)
- Post-restart: QEMU pod boots OS, meshnet configures networks
- Driver actions ARE replayed on QEMU pods after restart (every QEMU pod has a driver now)

---

## 6. Summary of Key Data Flows

### Deploy Flow (Simplified)

```
User Request (Nodes + Links)
  ↓
Namespace Lock (prevent concurrent ops)
  ↓
Validate nodes/types, Resolve drivers, Normalize replicas
  ↓
Create Topology CRDs (per pod)
  ↓
Create ConfigMaps (mounts + kubendt-internal-iface-counts for QEMU pods)
  ↓
Create StatefulSets (labels: driver + qemu/runtime derived from driver's RuntimeProvider)
  ↓
Wait pods ready (180s)
  ↓
HealMissingInterfaces (2 rounds, restart+replay ops)
  ↓
Set namespace_state.has_topology = 1
  ↓
Return success
```

### Action Execution Flow (Modify)

```
User Action (e.g., SetIP on pod)
  ↓
GetDriverForPod (read label, instantiate)
  ↓
ResolveDriverCommands (type-assert capability, get shell cmds)
  ↓
Execute via Exec (kubectl exec, capture output)
  ↓
Success? → SaveDriverOperation (SQLite insert)
  ↓
Return result
```

### Pod Restart Recovery Flow

```
Pod deleted/crashed
  ↓
StatefulSet recreates pod
  ↓
Meshnet populates networks
  ↓
The heal pass detects missing interfaces
  ↓
Restart pod again (soft-heal)
  ↓
ReplayDriverOperations (query history, resolve driver, re-exec)
  ↓
Interfaces operational
```

---

## 7. Key Implementation Details

### 7.1 Pod Naming Convention

- Node name: "router1" (base)
- Pod names: "router1-0", "router1-1", ... (for replicas)
- Link references can use base name (auto → -0) or full pod name
- Link UID generated once, stored in link_uid_registry

### 7.2 Idempotency

- **L3 operations**: Shell scripts check state before modifying (e.g., "grep -q || add")
- **Operation replay**: Re-executes operations, idempotent because commands use replace/sync
- **Configuration**: ConfigMaps mounted read-only, same content on restart
- **Driver operations**: Multiple executions of same action should reach same state

### 7.3 Protected Interface

- eth0: Default Kubernetes network, cannot be manipulated
- Driver commands protect eth0 via check in ResolveDriverCommands
- SNAT/DNAT allowed on eth0 for external connectivity

### 7.4 Namespace Locking

- Single operation at a time per namespace (SQLite PRIMARY KEY on namespace)
- Locks released at operation end (or via explicit endpoint)
- Prevents race conditions in multi-tenant scenarios

### 7.5 Link UID assignments

- UIDs: 1,000,000 - 10,000,000 (random generation)
- Stored in link_uid_registry for persistence
- Same UID used for both endpoints (canonical)
- Used for interface naming in meshnet (via UID mapping)

---

## 8. Technical Dependencies

**Kubernetes Concepts**:

- StatefulSets: pod lifecycle, scaling, deletion
- Pods: networking, labels, annotations
- ConfigMaps: file distribution
- Custom Resources (Topology CRD): optional, meshnet-operated

**External Controllers**:

- meshnet: CNI plugin, creates/manages network namespaces & veth pairs
- Kubernetes API: pod exec, pod deletion, resource creation

**Runtime**:

- kubectl exec: remote command execution
- SQL: state persistence
- Go reflection: driver instantiation

---

## 9. Error Handling & Edge Cases

### 9.1 Missing Interfaces Recovery

- Retry with exponential backoff (round-based)
- Bounded by maxRounds (default 2)
- Logs detailed reasons for each missing interface
- Returns error if after maxRounds issues persist

### 9.2 Operation Failures

- Unsupported driver action: pruned from history
- Execution failure: stale entry deleted, operation not retried
- Replay failure: logged, operation removed from history

### 9.3 Namespace Conflicts

- Second deploy on occupied namespace: 409 Conflict
- Concurrent modify ops: 409 Conflict (operation lock)
- Missing topology on modify: 400 Bad Request

### 9.4 QEMU vs Container Constraints

- QEMU nodes without an explicit driver: unmanaged, network configuration must be applied inside the guest OS manually.
- QEMU nodes with `VyOSRouterDriver`: fully managed via VyOS CLI; the driver translates the same declarative actions (L2, L3, NAT, OSPF) into VyOS-specific commands executed in the container.
- Require `/dev/kvm` on the host (not all systems). `VyOSRouterDriver` adds this device automatically.
- Serial console mode requires kernel support (attach API).

---

## 10. Extensibility Points

1. **New drivers**: one struct with `Meta`, the capability bases or interfaces of its type, an executor when needed, and the optional interfaces the node has; registered in `RegisterAllDrivers()`. The guide is [DRIVERS.md](DRIVERS.md).
2. **New capabilities**: an interface in `backend/capabilities`, a base with the Linux commands, and its actions declared next to it with `actions.Register`; dispatch, validation, `GET /drivers`, Swagger and the expected plans derive from that declaration.
3. **New actions**: a field in `types.ActionEntry` with its JSON name, a `Param` of the right kind in `backend/actions/params.go`, and an `actions.Action` entry in the capability's `init`; then `go test ./helpers -run TestActionPlans -update` and a review of the plans.
4. **New executors**: a `KubectlBase` registered in an `init` of `backend/executor`, with `CommandKinder` when it takes lines or batches.
5. **Heal strategy**: `HealMissingInterfaces` (restart logic, retry count).
6. **State recovery**: alternative backends possible (Etcd, gRPC) by replacing the SQLite layer.

## 11. Packet Capture

Live per-interface capture surfaced in the UI as a Wireshark-like panel (packet list, protocol-tree detail, display filter, `.pcap` export).

### 11.1 The toolbox

There is no dedicated capture pod. `tshark` runs in the pod's **toolbox**, an ephemeral container injected into the target pod. Since all containers in a pod share the network namespace, it sees the pod's data-plane interfaces (`ethN` from Meshnet, `tapN` created by the QEMU entrypoint): one code path covers both `k8s-linux` and QEMU nodes, and capture is always pod-side (`ethN`/`tapN`), never inside a guest VM.

Capture, traceroute, traffic control and the toolbox shell of the node menu share one toolbox per pod. `helpers.EnsureToolbox` reuses the running one, whichever tool injected it, or injects a fresh `toolbox-*` container and waits for it, serialized per pod so concurrent tools converge on one. It lives as long as the pod, since a NAT64 translator or a DHCP client may run in it, and the pod's deletion collects it. Code: `backend/helpers/toolbox.go`.

Image: `ghcr.io/emigcm98/kubendt-toolbox:<backend version>` by default, built from `deploy/custom_images/toolbox/` and published with every release (`latest` for a development backend), with every tool the backend execs and `nft` for whoever opens its shell; override with `KUBENDT_TOOLBOX_IMAGE` (`KUBENDT_CAPTURE_IMAGE` still works), `nicolaka/netshoot` carries the same tools. The container is granted `NET_RAW`+`NET_ADMIN`. Requires cluster support for ephemeral containers (GA since k8s 1.25).

### 11.2 One tshark, two outputs

A single `tshark` per run both writes the full `.pcap` (`-F pcap`, classic format) and prints the standard Wireshark columns (No/Time/Source/Destination/ Protocol/Length/Info) as line-buffered TSV (`-T fields` with `_ws.col.*`). The backend execs it into the container and forwards each stdout line to the browser over a WebSocket. Cancelling the exec context (socket close / Stop) kills `tshark` — that is the clean stop. See `helpers.BuildCaptureCommand`, `handlers.CaptureWebSocket`.

- **Detail**: on click, one packet is re-dissected from the saved pcap on demand (`tshark -r … -Y "frame.number==N" -T json`) — Wireshark's real tree.
- **Export all**: `cat` the pcap. **Export filtered**: `editcap -r … <ranges>` for the frame numbers currently matching the display filter.

### 11.3 One pcap file per run

A reused container hosts successive runs (start/stop/reconnect/clear); each run writes its own `/tmp/kubendt-capture-<runid>.pcap`. Separate files prevent a freshly started `tshark` from sharing a path with a previous one that hasn't fully exited — two writers on one path produce a sparse, half-zeroed, corrupt pcap. The run id reaches the client in the WebSocket `meta` frame and is echoed back on download/detail/clear as `?pcap=<runid>`.

### 11.4 Connection & lifecycle

WebSocket keepalive (server pings + read deadline; the browser auto-pongs) keeps an idle-interface capture alive; on a drop the panel reconnects, naming the toolbox that holds its pcap. The capture process dies on stop/close; the toolbox stays, as 11.1 explains.

Endpoints live under `/capture/*` (Swagger tag **capture**): `ws` (stream), `pcap` (download), `clear`, `packet` (detail). Code: `backend/helpers/capture.go`, `backend/handlers/capture.go`, `backend/routes.go`; UI: `frontend/src/components/CapturePanel.js` with entry points in `EdgeContextMenu.js` and `LinkInfoPanel.js`.

## 12. Traceroute / Packet-Path Visualization

Traces the real L3 path from a source pod to any IP or hostname and animates it on the graph. An envelope hops node by node along the lit edges, with step and scrub controls, a red ✕ when it is dropped or a green ✓ when it arrives, and an optional per-hop latency and loss table. The pods run a real dataplane (Meshnet) so this is the actual path the traffic takes, not a simulation.

### 12.1 Where a tool runs

The probe does not run in the node image. On a container node it runs in the pod's toolbox (11.1), so any image works (busybox, FRR, mongo) with nothing to install; `NET_RAW` covers the ICMP sockets and `tcptraceroute`. On a guest VM node the pod netns has no IP stack, so the tool runs inside the guest: the driver implements `drivers_meta.GuestToolProvider`, whose `GuestWrapper` prefixes the argv (`ssh_qemu sudo` on VyOS) and whose `GuestTools` lists the tools its image ships. `helpers.ToolRunner` is the one place that decides, for the trace and the throughput test alike, and a VM driver that does not declare a tool gets an error naming the node and the driver. The pod listing and `GET /drivers` publish `tools`, so the menus and the throughput panel only ask and show what is missing dimmed with the reason.

### 12.2 Resolving hops to topology nodes

Every hop IP is mapped back to a node. `helpers.BuildTraceIPIndex` builds the index up front from the live IPv4 addresses of every pod (`ip -o -4 addr show`, which keeps the MAC-less TUN devices like `ogstun` and `uesimtun0` that the normal interface listing drops, so tunnel endpoints resolve) plus the IPs declared on the topology links. A guest VM is asked inside the guest, through its driver's wrapper, a router with no tools to run in its dataplane (freeRtr) through its driver's own read of its interfaces, and an address on `lo` counts like any other, so a trace to a router's loopback ends on that router. `helpers.AnnotateTraceHop` tags each hop.

- `l3`, resolved to a node. The path from the previous hop is the shortest one over the links (`TraceTopology`, `BFSPath`), so the packet animates through the switches on that segment.
- `tunnel`, resolved but with no topology path from the previous hop, like a GTP-U tunnel from UE to UPF. Drawn as a dashed overlay edge. The frontend refines this. When both ends sit on the same external-network node they share a physical L2 segment, so it reroutes through the grey node instead.
- `external`, a real IP outside the topology. Private ranges show as "external network", public ones as the internet (the packet flies outward).
- `timeout`, no reply for that TTL.

Each step of an `l3` path is a leg with its cable (`TraceHop.Legs`, in `helpers/trace_legs.go`): the pods and the interfaces at its ends, which is how the graph draws it on the right one of several links between two nodes. A leg is known when the interface the hop answered from names it and it lies on a shortest way there, or when it is the only cable between its two nodes and the way crosses nothing but switches. The rest are `estimated`, dotted on the graph and marked in the hop list: a way that crosses a node which would have answered and did not (under a tunnel, past a router that timed out), and a cable among several that nothing told apart, where the first that no hop next to it is known to use is taken (in by one cable and out by the other, as on a UPF). A Linux router signs its answer with the address of the interface the answer leaves by, so over parallel cables with an asymmetric return the known leg is the reply's, not the probe's; VyOS signs with the one the probe came in by.

### 12.3 Modes, probes and verdict

Trace mode runs `traceroute`, ICMP by default (`-I`), UDP, or TCP through `tcptraceroute` (BusyBox `traceroute` has no `-T`). It streams line by line for the live animation and gives up after 3 consecutive no-replies (`MaxConsecutiveTraceTimeouts`) rather than grinding all the way to `-m 30`.

Metrics mode runs `mtr -n --json -c <cycles>` once and parses the report into the same hops, adding loss, avg, best, worst, last, jitter (StDev) and gmean.

The verdict is `unreachable` when a router answers ICMP `!N` or `!H` (red ✕), `delivered` when the destination replies (green ✓), or `unreached` when replies just stop. That last one stays amber because it might be a host filtering ICMP rather than a real drop.

Both modes go through one shared core, `helpers.RunTrace`, with an `emit(hop)` callback. The WebSocket forwards each hop live and the REST handler collects them into one document. A hop is emitted again, with its TTL, when the next one settles which cable it took; both ends replace it in their list.

### 12.4 Interfaces and endpoints

Two front-ends sit over the same core (Swagger tag **trace**). The source node must be L3-capable, so a switch is rejected.

- `GET /trace/ws/{namespace}/{podName}` (WebSocket) streams `meta`, `status`, `hop` and `error` frames for the animated `TracePanel`. It is one-shot and closing the socket cancels the probe.
- `GET /trace/run/{namespace}/{podName}?dest=&method=&metrics=&cycles=` runs the same probe and returns it as one JSON document (`source`, `destination`, `method`, `mode`, `outcome`, `startedAt`, `finishedAt`, `hops`), the same shape as the panel's JSON export.

Code lives in `backend/helpers/trace.go`, `backend/helpers/trace_legs.go`, `backend/handlers/trace.go` and `backend/routes.go`. The UI is `frontend/src/components/TracePanel.js` plus the packet and edge overlay in `InnerGraph.js` (`traceLegs.js` finds the edge of a leg), launched from the node `ContextMenu.js`.

### 12.5 Limitations

IPv4 only (`ip -o -4`, no `-6`). One trace at a time, unlike capture. TCP probes hit port 80. Loss and latency on intermediate hops can mislead because routers often rate-limit ICMP while still forwarding, so only the final hop's numbers are fully trustworthy.

## 13. Throughput Tests

An iperf3 run between two pods, through their toolboxes (11.1). The backend starts the server on the pod that owns the destination address, on a port of its own from 5301 up so it never collides with a server the lab runs in the pod (the toolbox shares the netns), waits for its listening line, then runs the client with `--json-stream` and forwards each interval as it is printed. The server serves one test (`-1`) and exits. `server=none` skips that and points the client at a server the lab already runs, as example 4's iperf-server; `server=<pod>` names the pod explicitly.

Options: `proto` tcp or udp, `duration` 1 to 120 s, `bandwidth` (iperf3 `-b`, the offered rate for UDP), `parallel` streams, `reverse`, `port`. The report carries one entry per interval (bytes, bits per second, retransmissions for TCP, datagrams for UDP) and the end totals from both sides, with jitter and loss for UDP and the CPU each end burned.

Endpoints under `/iperf/*` (Swagger tag **iperf**): `GET /iperf/ws/{namespace}/{podName}` streams `meta`, `status`, `interval`, `summary` and `error` frames and closing the socket stops the test; `GET /iperf/run/{namespace}/{podName}` returns the same run as one document. The source must be L3-capable and, for now, a container node: a VyOS guest cannot be reached from the pod netns where the toolbox lives. Code: `backend/helpers/iperf.go`, `backend/handlers/iperf.go`; the parser's tests run on recorded `--json-stream` output in `helpers/testdata`.

The panel (`frontend/src/components/IperfPanel.js`) is a floating window of the trace family, opened from Tools in the node menu or from the link menu in either direction, which fills the address of the other end. Both ends run through `helpers.ToolRunner` (12.1), so a VyOS node is offered once its image ships iperf3 and the driver declares it. It takes the destination from a node or an address, whether the backend starts the server or one already runs, TCP or UDP, duration, offered rate, streams and reverse, draws one bar per interval in plain SVG as the frames arrive, shows the end totals and exports the run as the same JSON the REST endpoint returns.
