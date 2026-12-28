package types

// ErrorResponse is returned on all error responses.
type ErrorResponse struct {
	Error string `json:"error" example:"descriptive error message"`
}

// MessageResponse is returned on simple success responses.
type MessageResponse struct {
	Message string `json:"message" example:"ok"`
}

// ImportArchiveResponse is the outcome of an archive import. An entry that
// cannot become a file (too big, binary, a name that is not a valid key) is
// skipped with its reason and the rest is imported.
type ImportArchiveResponse struct {
	Message  string   `json:"message" example:"File imported successfully"`
	Imported int      `json:"imported" example:"3"`
	Skipped  []string `json:"skipped,omitempty" example:"bin/tool: binary content is not supported"`
}

// Warning is a non-fatal incident surfaced in the response of a deploy or
// modify operation. The kind is a stable machine-readable identifier; the
// detail is human-readable and safe to display verbatim.
type Warning struct {
	Node   string `json:"node,omitempty" example:"web-server"`
	Kind   string `json:"kind" example:"mount_file_missing"`
	File   string `json:"file,omitempty" example:"web-server/index.html"`
	Detail string `json:"detail" example:"File not found in namespace file manager. Mount skipped, the pod will start without it."`
}

// PodEffect is what a modify does to one of the pods it touches.
type PodEffect struct {
	Pod string `json:"pod" example:"router1-0"`
	// kept is a pod that goes on running and loses configuration.
	Change string `json:"change" example:"recreated" enums:"created,recreated,deleted,kept"`
	Why    string `json:"why,omitempty" example:"the node changes: image"`
	// The operations of its configuration that go. The rest stay, and are
	// applied again on a recreated pod.
	Forgets []string `json:"forgets,omitempty" example:"ospf_set_cost on eth1"`
}

// PodLogTail is the end of the log of a pod a deploy gave up on, kept in the
// error response since the rollback deletes the pod.
type PodLogTail struct {
	Pod      string `json:"pod" example:"web-server-0"`
	Restarts int    `json:"restarts" example:"1"`
	// The last lines of the container as it ran when the deploy gave up.
	Log string `json:"log,omitempty"`
	// The last lines of the run before its last restart.
	PreviousLog string `json:"previous_log,omitempty"`
}

// MaxReplicas caps how many pods a single node may request. Shared by deploy,
// modify and scale validation.
const MaxReplicas = 128

// DefaultTerminationGracePeriodSeconds is what a node gets when the topology
// does not set one. Kubernetes would default to 30 s, but emulated nodes are
// stateless (their configuration is replayed after a restart) and the usual
// `sh -c "... && sleep infinity"` entrypoint ignores SIGTERM anyway, so waiting
// only delays the SIGKILL and every pod-recreating operation by ~30 s.
const DefaultTerminationGracePeriodSeconds int64 = 2

// OperationTimeline is the per-pod lifecycle record attached to deploy,
// modify and restart responses. It exists so the platform's own cost can be
// told apart from the substrate's: the Kubernetes stamps are read from the
// Pod object as Kubernetes wrote them, the observed ones are the backend's
// clock. Pods progress in parallel, so the total is a critical path, not the
// sum of the phases.
type OperationTimeline struct {
	// When the backend started handling the request, RFC3339 with ms.
	RequestStartedAt string `json:"request_started_at" example:"2026-09-20T12:47:47.120Z"`
	// Backend phases in ms since request_started_at. Only the ones that
	// apply to the operation are present.
	BackendMs BackendPhasesMs `json:"backend_ms"`
	Pods      []PodTimeline   `json:"pods"`
}

// BackendPhasesMs holds the duration of each backend phase in milliseconds.
type BackendPhasesMs struct {
	// Input validation and driver resolution (deploy).
	Validation *int64 `json:"validation,omitempty" example:"12"`
	// Topology CRDs, ConfigMaps and StatefulSets created (deploy).
	ResourceCreation *int64 `json:"resource_creation,omitempty" example:"470"`
	// Everything before pods start being deleted (restart) or before the
	// wait begins (modify): topology updates, peer cleanup, delete calls.
	Prepare *int64 `json:"prepare,omitempty" example:"1180"`
	// From the first pod delete/create until every affected pod is Ready.
	WaitReady *int64 `json:"wait_ready,omitempty" example:"5300"`
	// Replay of the persisted operation history on the recreated pods themselves.
	Replay *int64 `json:"replay,omitempty" example:"40"`
	// Re-application, on the neighbours of the recreated pods, of the operations
	// that touch the interfaces Meshnet recreated with them. Recovery cost of the
	// neighbours, kept apart from the pods' own replay.
	PeerReplay *int64 `json:"peer_replay,omitempty" example:"1800"`
	// Interface validation and healing after the pods are Ready, or on the
	// fork's path the wait on the Meshnet daemon's status.
	Heal *int64 `json:"heal,omitempty" example:"380"`
	// The platform MTU set on every link once the pods are Ready, both pod
	// ends and the guest of a VM node.
	MTU   *int64 `json:"mtu,omitempty" example:"650"`
	Total int64  `json:"total" example:"6760"`
}

// PodTimeline is one pod's lifecycle during the operation.
type PodTimeline struct {
	Pod string `json:"pod" example:"router1-0"`
	// Stamps written by Kubernetes on the Pod object, RFC3339, 1 s
	// resolution. Empty when the cluster does not report a condition.
	Kubernetes PodKubernetesStamps `json:"kubernetes"`
	// Transitions as the backend saw them, in ms since request_started_at.
	// A step that had already happened when the backend started watching
	// the pod is omitted.
	Observed PodObservedStamps `json:"observed_ms"`
}

// PodKubernetesStamps are read from metadata and status of the Pod.
type PodKubernetesStamps struct {
	// metadata.creationTimestamp, when the StatefulSet controller created the pod.
	Created string `json:"created,omitempty" example:"2026-09-20T12:47:51Z"`
	// PodScheduled condition, a worker was chosen.
	Scheduled string `json:"scheduled,omitempty" example:"2026-09-20T12:47:51Z"`
	// PodReadyToStartContainers condition, sandbox created and CNI attachment
	// done (this is where Meshnet wires the interfaces). Needs Kubernetes 1.29+.
	SandboxReady string `json:"sandbox_ready,omitempty" example:"2026-09-20T12:47:52Z"`
	// containerStatuses[0].state.running.startedAt, image pulled and process started.
	ContainerStarted string `json:"container_started,omitempty" example:"2026-09-20T12:47:52Z"`
	// Ready condition, the readiness probe passed.
	Ready string `json:"ready,omitempty" example:"2026-09-20T12:47:53Z"`
}

// PodObservedStamps are milliseconds since request_started_at on the backend clock.
type PodObservedStamps struct {
	// The backend asked Kubernetes to delete the previous pod (restart, modify).
	DeleteIssued *int64 `json:"delete_issued,omitempty" example:"1180"`
	// The previous pod object disappeared, termination complete (restart, modify).
	OldPodGone       *int64 `json:"old_pod_gone,omitempty" example:"4210"`
	Scheduled        *int64 `json:"scheduled,omitempty" example:"4300"`
	SandboxReady     *int64 `json:"sandbox_ready,omitempty" example:"5100"`
	ContainerStarted *int64 `json:"container_started,omitempty" example:"5900"`
	// The pod became Ready and the backend's watch delivered it. Against
	// kubernetes.ready this is the platform's detection lag.
	ReadySeen *int64 `json:"ready_seen,omitempty" example:"6480"`
}

// LinkStatus is a link as it exists on the cluster, with the worker behind
// each endpoint and how Meshnet realized it. Returned by GET /network/links.
type LinkStatus struct {
	Name       string `json:"name,omitempty" example:"N3"`
	UID        *int   `json:"uid,omitempty" example:"5122263"`
	Node       string `json:"node" example:"router1-0"`
	LocalIntf  string `json:"localIntf" example:"eth2"`
	LocalIP    string `json:"localIp,omitempty" example:"10.0.0.1/30"`
	PeerNode   string `json:"peerNode" example:"router2-0"`
	PeerIntf   string `json:"peerIntf" example:"eth2"`
	PeerIP     string `json:"peerIp,omitempty" example:"10.0.0.2/30"`
	NodeWorker string `json:"nodeWorker,omitempty" example:"k8s-worker1"`
	PeerWorker string `json:"peerWorker,omitempty" example:"k8s-worker2"`
	// veth when both pods share a worker, vxlan when they do not, external for
	// host uplinks, pending while an endpoint has no worker yet.
	Realization string `json:"realization" example:"vxlan"`
	// The most a VXLAN end can carry on its worker (the NIC's MTU minus the
	// encapsulation), known once a cross-worker link has been wired there.
	NodeMaxMTU *int `json:"nodeMaxMtu,omitempty" example:"1450"`
	PeerMaxMTU *int `json:"peerMaxMtu,omitempty" example:"1450"`
	// What KubeNDT Meshnet reports of each end, absent with the stock Meshnet:
	// the link's state there (up, down, off while the other pod does not run,
	// unplugged or failed), why it failed or why the end's shaping could not
	// be applied, and the shaping the daemon has in place for what the end
	// sends.
	NodeState   string      `json:"nodeState,omitempty" example:"up"`
	PeerState   string      `json:"peerState,omitempty" example:"up"`
	NodeError   string      `json:"nodeError,omitempty"`
	PeerError   string      `json:"peerError,omitempty"`
	NodeShaping *QdiscState `json:"nodeShaping,omitempty"`
	PeerShaping *QdiscState `json:"peerShaping,omitempty"`
	// The link's kind and the speed it gives the link, absent without one,
	// and the speed the daemon has in place for what each end sends.
	Kind         string `json:"kind,omitempty" example:"serial"`
	KindRate     string `json:"kindRate,omitempty" example:"1544kbit"`
	NodeKindRate string `json:"nodeKindRate,omitempty" example:"1544kbit"`
	PeerKindRate string `json:"peerKindRate,omitempty" example:"1544kbit"`
}

// LinksStatusResponse is returned by GET /network/links/:namespace.
type LinksStatusResponse struct {
	// The MTU the platform set on every link of the namespace, 0 before the
	// first pass.
	MTU   int          `json:"mtu" example:"1450"`
	Links []LinkStatus `json:"links"`
}

// Structure for a Node (Statefulset pod) in the JSON request
type NodeSpec struct {
	Name      string `json:"name" example:"router1"`
	Image     string `json:"image" example:"quay.io/frrouting/frr:10.7.1"`
	Type      string `json:"type" example:"router"`
	ShellMode string `json:"shellMode,omitempty" example:"sh"`
	// Qemu is no longer accepted from request payloads; it is derived from
	// the resolved driver via drivers_meta.RuntimeProvider. The field remains
	// in the struct so downstream backend code that branches on runtime
	// keeps working transparently.
	Qemu bool `json:"-"`
	// GuestDataplane is derived from the driver too: a container node whose
	// dataplane is its own. A VM is a guest with or without it, see IsGuest.
	GuestDataplane bool `json:"-"`
	// PullSecret is the Secret of the namespace the image is pulled with, the
	// one of its private registry.
	PullSecret string `json:"-"`
	Privileged bool   `json:"privileged,omitempty" example:"true"`
	Replicas   int    `json:"replicas,omitempty" example:"1"`
	// Commands replaces the image's entrypoint and then has to keep running
	// itself (`sh -c "... && sleep infinity"`). Without it the image runs as
	// it is, with a tty and stdin open so a shell entrypoint stays up.
	Commands []string `json:"commands,omitempty"`
	// Readiness is a command run in the container every 2 s until it exits 0;
	// the node is Ready then, and a deploy or a modify waits for it. For a
	// node whose startup installs or starts what the lab uses (a daemon, a
	// tool its checks run). Without it a node is Ready when its container
	// runs, or when its driver's probe passes.
	Readiness []string          `json:"readiness,omitempty" example:"sh,-c,command -v ping"`
	Env       map[string]string `json:"env,omitempty"`
	Mounts    []MountSpec       `json:"mounts,omitempty"`
	Devices   []DeviceSpec      `json:"devices,omitempty"`
	Driver    string            `json:"driver,omitempty" example:"frr-router"`
	// Icon is the drawing the graph shows the node with, by name from
	// GET /network/node-icons. Without it the node's type decides.
	Icon string `json:"icon,omitempty" example:"desktop"`
	// Seconds Kubernetes waits for the pod to exit on SIGTERM before it is
	// killed. Bounds restart, delete and scale-down latency. Defaults to
	// DefaultTerminationGracePeriodSeconds, must be >= 1 when set.
	TerminationGracePeriodSeconds int64 `json:"terminationGracePeriodSeconds,omitempty" example:"2"`
	// NodeSelector keeps the pod on workers carrying these labels, e.g. a
	// KVM-capable worker for a QEMU node. NodeName pins it to one worker by
	// name and bypasses the scheduler. Both apply to every replica of the
	// node, and both are validated against the cluster before deploying.
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
	NodeName     string            `json:"nodeName,omitempty" example:"k8s-worker1"`
	// Expose opens these ports of every replica on the workers, each on a
	// port the cluster picks. Whoever reaches a worker reaches them, so the
	// deploy is refused for an account that may not open ports.
	Expose []ExposeSpec `json:"expose,omitempty"`
}

// IsGuest says whether the node has a dataplane of its own, a guest VM or a
// container that declares one: the pod's kernel holds none of its addresses.
func (n NodeSpec) IsGuest() bool {
	return n.Qemu || n.GuestDataplane
}

// ExposeSpec is a port of a node to open on the workers.
type ExposeSpec struct {
	Port int `json:"port" example:"80"`
	// tcp when empty.
	Protocol string `json:"protocol,omitempty" example:"tcp" enums:"tcp,udp"`
}

// ExposedPort is a port of a pod open on the workers: any worker's address
// and nodePort reach it, host being the worker the pod runs on.
type ExposedPort struct {
	Port     int    `json:"port" example:"80"`
	Protocol string `json:"protocol" example:"tcp"`
	NodePort int    `json:"nodePort" example:"31742"`
	Host     string `json:"host,omitempty" example:"10.0.0.21"`
}

// Structure for a network link (CRD Topology) in the JSON request
type LinkSpec struct {
	LocalIntf string `json:"localIntf" example:"eth1"`
	Node      string `json:"node" example:"router1"`
	PeerNode  string `json:"peerNode" example:"router2"` // use "external" as reserved name for host uplinks
	PeerIntf  string `json:"peerIntf" example:"eth1"`
	UID       *int   `json:"uid" example:"1"`
	// The addresses of each end: one string, or an array when the interface
	// carries several (dual stack, a second IPv4). The first is wired with
	// the link by Meshnet, the rest are set by the platform after wiring and
	// on every recreation; the two ends share at least one family.
	LocalIP   Addrs  `json:"localIp" swaggertype:"string" example:"10.0.0.1/24"`
	PeerIP    Addrs  `json:"peerIp" swaggertype:"string" example:"10.0.0.2/24"`
	PeerLabel string `json:"peerLabel,omitempty" example:"router2-eth1"`
	Name      string `json:"name,omitempty" example:"N3"`
	// Shaping the platform applies on both ends once the link is wired: a
	// netem with the delay, jitter, loss and bandwidth (tc units, delay is
	// one-way per direction). Persisted as operations of each end, so a
	// restart replays them. A link to the external network gets it on the
	// node's end only.
	Delay     string `json:"delay,omitempty" example:"10ms"`
	Jitter    string `json:"jitter,omitempty" example:"2ms"`
	Loss      string `json:"loss,omitempty" example:"0.5%"`
	Bandwidth string `json:"bandwidth,omitempty" example:"50mbit"`
	// MTU of the link, on both ends, instead of the platform's value. Between
	// 68 and KUBENDT_LINK_MTU, at least 1280 with IPv6 addresses; set by the
	// MTU pass after wiring, not an operation of the history.
	MTU int `json:"mtu,omitempty" example:"1400"`
	// Kind is what the link's cable is, one of GET /network/link-kinds: it
	// gives the link its speed in both directions, under whatever shaping
	// the ends carry, and how it is drawn. Empty for a link that carries
	// what its pods give. Needs a Meshnet that takes it, and none on a link
	// to the external network.
	Kind string `json:"kind,omitempty" example:"fastethernet"`
}

// Structure for mounting a backend file into a pod. Mounts are always
// read-only at the container level (ConfigMap/Secret + SubPath does not
// propagate writes). Edits to the file content go through the namespace
// file manager and re-sync the underlying resource on save.
//
// Sensitive is a per-file flag. On import, if any mount of a file declares
// sensitive=true, the file is marked sensitive in namespace_file_meta and
// materialised as a Kubernetes Secret instead of a ConfigMap. Cannot unmark
// via JSON (omitempty makes "absent" indistinguishable from "false"); use
// the file manager toggle to clear the flag.
type MountSpec struct {
	File      string `json:"file" example:"ospfd.conf"`             // file name inside namespace directory
	MountTo   string `json:"mountTo" example:"/etc/frr/ospfd.conf"` // absolute path in container
	Sensitive bool   `json:"sensitive,omitempty" example:"false"`   // marks the file as sensitive (Secret-backed)
	Missing   bool   `json:"missing,omitempty" example:"false"`     // file is mounted but no longer present in the namespace file manager
}

// Main structure for the deployment request. The layout is optional: the
// export writes it so a file replicates a scenario with its picture, and a
// deploy that carries one applies it to the namespace.
type DeployRequest struct {
	Nodes  []NodeSpec `json:"nodes"`
	Links  []LinkSpec `json:"links"`
	Layout *Layout    `json:"layout,omitempty"`
	// How the pods spread over the workers: "pack" prefers one worker for
	// the whole namespace (every link a veth, no VXLAN), "spread" a different
	// worker per pod, empty leaves it to the scheduler or to
	// KUBENDT_PLACEMENT. A node's own nodeName and nodeSelector still win.
	Placement string `json:"placement,omitempty" example:"pack"`
}

// ScaleSpec is one entry in the network-modify "scale" section.
// It addresses an existing node (by base name, not indexed pod name) and
// the absolute number of replicas it should end with after the operation.
// Replicas must be >= 1 (to remove the node entirely use delete.nodes).
type ScaleSpec struct {
	Name     string `json:"name" example:"host"`
	Replicas int    `json:"replicas" example:"4"`
}

type DeviceSpec struct {
	Path string `json:"path" example:"/dev/net/tun"` // absolute path on host
}

// QdiscState is the shaping state of one interface as GET /pods/tc returns
// it, read from `tc -j qdisc show`. Values are canonical whatever tc printed:
// times in ms, percentages with "%", rates in bit, kbit, mbit or gbit, sizes
// in bytes. Only the fields the qdisc carries are present.
// InterfaceCounters is one row of /proc/net/dev: what the kernel has seen on
// an interface since it came up.
type InterfaceCounters struct {
	RxBytes   int64 `json:"rx_bytes" example:"32308"`
	RxPackets int64 `json:"rx_packets" example:"507"`
	RxErrors  int64 `json:"rx_errors" example:"0"`
	RxDropped int64 `json:"rx_dropped" example:"0"`
	TxBytes   int64 `json:"tx_bytes" example:"696"`
	TxPackets int64 `json:"tx_packets" example:"10"`
	TxErrors  int64 `json:"tx_errors" example:"0"`
	TxDropped int64 `json:"tx_dropped" example:"0"`
}

// PodCountersResponse is returned by GET /pods/counters/{namespace}/{podName}.
// At is the read time in Unix milliseconds, so two reads give rates.
type PodCountersResponse struct {
	Pod string `json:"pod" example:"router1-0"`
	// At is the backend's clock when the read came back, to set pods side by side.
	At int64 `json:"at" example:"1760260000000"`
	// UptimeMs is the node's clock read in the same exec as the counters, so
	// two reads of one pod give exact rates whatever the exec took. Only
	// between reads with the same PodUID: a pod made again starts its
	// counters over, and another node keeps another clock.
	UptimeMs   int64                        `json:"uptime_ms,omitempty" example:"864012340"`
	PodUID     string                       `json:"pod_uid,omitempty" example:"3f2a6c1e-8d4b-4f0a-9c7e-2b1d5e6f7a80"`
	Interfaces map[string]InterfaceCounters `json:"interfaces"`
}

type QdiscState struct {
	Qdisc string `json:"qdisc" example:"netem"`
	// False on the kernel default (noqueue, pfifo_fast, mq), true for anything installed on purpose.
	Shaped bool   `json:"shaped" example:"true"`
	Handle string `json:"handle,omitempty" example:"8001"`
	Parent string `json:"parent,omitempty" example:"root"`
	// netem
	Delay              string `json:"delay,omitempty" example:"50ms"`
	Jitter             string `json:"jitter,omitempty" example:"10ms"`
	DelayCorrelation   string `json:"delay_correlation,omitempty" example:"25%"`
	Loss               string `json:"loss,omitempty" example:"1%"`
	LossCorrelation    string `json:"loss_correlation,omitempty" example:"10%"`
	Duplicate          string `json:"duplicate,omitempty" example:"0.5%"`
	Corrupt            string `json:"corrupt,omitempty" example:"0.1%"`
	Reorder            string `json:"reorder,omitempty" example:"25%"`
	ReorderCorrelation string `json:"reorder_correlation,omitempty" example:"50%"`
	Limit              *int   `json:"limit,omitempty" example:"1000"`
	// LossModel is "gemodel" when a Gilbert-Elliott loss model is active, with
	// its parameters (p, r, 1-h, 1-k) in Gemodel.
	LossModel string            `json:"loss_model,omitempty" example:"gemodel"`
	Gemodel   map[string]string `json:"gemodel,omitempty"`
	// Slot is netem's slot, as asked: max_delay is left out when it is
	// min_delay, a count when there is no cap.
	Slot *SlotSpec `json:"slot,omitempty"`
	// Rate is netem's rate or tbf's. Burst and Latency are tbf's.
	Rate    string `json:"rate,omitempty" example:"500kbit"`
	Burst   string `json:"burst,omitempty" example:"4096b"`
	Latency string `json:"latency,omitempty" example:"50ms"`
	// Classes are the htb classes under this root, each with its leaf and the
	// matches that feed it. DefaultClass is the one unmatched traffic goes to.
	Classes      []*QdiscClass `json:"classes,omitempty"`
	DefaultClass string        `json:"default_class,omitempty" example:"1:12"`
	// Children are the qdiscs attached below this one, when a tree was set by hand.
	Children []*QdiscState `json:"children,omitempty"`
	// Raw is what tc printed for this qdisc.
	Raw string `json:"raw,omitempty"`
	// Declared is true when KubeNDT Meshnet applies this shaping from the
	// link's Topology, on the peer's node end, where tc in the pod does not
	// see it. Error is the daemon's when it could not apply it, the last
	// valid one staying in place. Applied is true once the daemon reports it
	// in place. Its absence says nothing: the peer may not run, or the daemon
	// may be one that does not report it.
	Declared bool   `json:"declared,omitempty" example:"true"`
	Applied  bool   `json:"applied,omitempty" example:"true"`
	Error    string `json:"error,omitempty"`
}

// QdiscClass is one htb class as read back: its rates, priority, the flower
// matches sending traffic to it and the leaf qdisc under it.
type QdiscClass struct {
	ClassID string      `json:"classid" example:"1:11"`
	Parent  string      `json:"parent,omitempty" example:"1:1"`
	Rate    string      `json:"rate,omitempty" example:"2mbit"`
	Ceil    string      `json:"ceil,omitempty" example:"10mbit"`
	Prio    *int        `json:"prio,omitempty" example:"0"`
	Default bool        `json:"default,omitempty" example:"false"`
	Match   []TCMatch   `json:"match,omitempty"`
	Leaf    *QdiscState `json:"leaf,omitempty"`
}
