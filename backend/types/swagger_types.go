package types

// ─── Common response wrappers ─────────────────────────────────────────────────

// NamespaceInfo is returned for each namespace in the list.
type NamespaceInfo struct {
	Name      string `json:"name" example:"prueba"`
	Status    string `json:"status" example:"Active"`
	CreatedAt string `json:"createdAt" example:"2026-01-15 10:30:00"`
	Uptime    string `json:"uptime" example:"5 days, 2 hours, 10 minutes"`
	// HasTopology reflects whether a KubeNDT topology is currently deployed
	// in this namespace (StatefulSets/Topology CRDs registered). Updated by
	// deploy / modify / clear flows and cheap to read (DB lookup).
	HasTopology bool `json:"has_topology" example:"true"`
	// Owner is the account the namespace belongs to, "" for one from before
	// the accounts, which admins alone see.
	Owner string `json:"owner" example:"alice"`
	// Level is what the asking account may do in it: viewer, operator,
	// editor or owner. Admins hold owner everywhere.
	Level string `json:"level" example:"editor"`
	// Guests are the other accounts in it, each with its level.
	Guests map[string]string `json:"guests" swaggertype:"object,string" example:"bob:editor,carol:viewer"`
	// Pods counts the nodes the topology declares, Links its links once each.
	Pods  int `json:"pods" example:"8"`
	Links int `json:"links" example:"7"`
	// Created is the creation time in RFC 3339, in UTC.
	Created string `json:"created" example:"2026-01-15T09:30:00Z"`
}

// NamespacesListResponse is returned by GET /namespaces/.
type NamespacesListResponse struct {
	Namespaces []NamespaceInfo `json:"namespaces"`
}

// NamespaceSummarySection describes general namespace metadata.
type NamespaceSummarySection struct {
	Name      string `json:"name" example:"demo"`
	Status    string `json:"status" example:"Active"`
	CreatedAt string `json:"created_at" example:"2026-03-23T16:14:08+01:00"`
	Age       string `json:"age" example:"34m58s"`
}

// NamespaceSummaryTopologySection contains topology state counters.
type NamespaceSummaryTopologySection struct {
	HasTopology     bool `json:"has_topology" example:"true"`
	StatefulSets    int  `json:"statefulsets" example:"13"`
	TopologyCRDs    int  `json:"topology_crds" example:"18"`
	LogicalLinks    int  `json:"logical_links" example:"18"`
	LinksToExternal int  `json:"links_to_external" example:"1"`
}

// NamespaceSummaryNodesSection contains node/replica totals.
type NamespaceSummaryNodesSection struct {
	ByType        map[string]int `json:"by_type" swaggertype:"object,integer" example:"host:9,router:3,switch:6"`
	TotalReplicas int            `json:"total_replicas" example:"18"`
}

// NamespaceSummaryPodsSection contains pod readiness and phase distribution.
type NamespaceSummaryPodsSection struct {
	PhaseCounts map[string]int `json:"phase_counts" swaggertype:"object,integer" example:"Running:18"`
	Ready       int            `json:"ready" example:"18"`
	Restarting  int            `json:"restarting" example:"0"`
	Running     int            `json:"running" example:"18"`
	Total       int            `json:"total" example:"18"`
}

// NamespaceSummaryDriversSection contains counters by driver name.
type NamespaceSummaryDriversSection struct {
	ByDriver map[string]int `json:"by_driver" swaggertype:"object,integer" example:"FRRRouterDriver:3,HostDriver:9,LinuxSwitchDriver:6"`
}

// NamespaceSummaryRuntimeSection contains counters by runtime.
type NamespaceSummaryRuntimeSection struct {
	ByRuntime map[string]int `json:"by_runtime" swaggertype:"object,integer" example:"k8s-linux:18"`
}

// NamespaceSummaryOperationsSection contains persisted operation counters.
type NamespaceSummaryOperationsSection struct {
	ByAction        map[string]int `json:"by_action" swaggertype:"object,integer" example:"add_dns_nameserver:4,add_dns_search:4,enable_dnat:3,enable_snat:1,remove_default_route:2,replace_ip:1,set_default_route:9,setup_bridge:6"`
	ByDriver        map[string]int `json:"by_driver" swaggertype:"object,integer" example:"*drivers.FRRRouterDriver:7,*drivers.HostDriver:17,*drivers.LinuxSwitchDriver:6"`
	LastExecutedAt  string         `json:"last_executed_at" example:"2026-03-23T15:15:25.402889011Z"`
	PodsWithHistory int            `json:"pods_with_history" example:"18"`
	TotalPersisted  int            `json:"total_persisted" example:"30"`
}

// NamespaceSummaryOperationLockSection mirrors an active namespace lock.
// This field is null when no operation is currently in progress.
type NamespaceSummaryOperationLockSection struct {
	Namespace     string `json:"namespace" example:"demo"`
	OperationType string `json:"operationType" example:"modify-network"`
	StartedAt     string `json:"startedAt" example:"2026-03-23T15:00:00Z"`
}

// NamespaceSummaryResponse is returned by GET /namespaces/summary/:namespace.
type NamespaceSummaryResponse struct {
	Namespace     NamespaceSummarySection               `json:"namespace"`
	Topology      NamespaceSummaryTopologySection       `json:"topology"`
	Nodes         NamespaceSummaryNodesSection          `json:"nodes"`
	Pods          NamespaceSummaryPodsSection           `json:"pods"`
	Drivers       NamespaceSummaryDriversSection        `json:"drivers"`
	Runtime       NamespaceSummaryRuntimeSection        `json:"runtime"`
	Operations    NamespaceSummaryOperationsSection     `json:"operations"`
	OperationLock *NamespaceSummaryOperationLockSection `json:"operation_lock"`
	TookTime      string                                `json:"took_time" example:"37ms"`
	TookSeconds   float64                               `json:"took_seconds" example:"0.037295681"`
}

// PodInfo describes a single KubeNDT-managed pod.
type PodInfo struct {
	Name      string `json:"name" example:"router1"`
	BaseName  string `json:"baseName" example:"router"`
	Runtime   string `json:"runtime" example:"k8s-linux"`
	Replicas  int    `json:"replicaCount" example:"2"`
	ReplicaID int    `json:"replicaIndex" example:"0"`
	Driver    string `json:"driver" example:"frr-router"`
	Type      string `json:"type" example:"router"`
	Namespace string `json:"namespace" example:"prueba"`
	Image     string `json:"image" example:"quay.io/frrouting/frr:10.7.1"`
	Node      string `json:"node" example:"k8s-worker-1"`
	Status    string `json:"status" example:"Running"`
	CreatedAt string `json:"createdAt" example:"2026-01-15 10:30:00"`
	Uptime    string `json:"uptime" example:"1 days, 4 hours, 5 minutes"`
	// L3Capable reports whether the node can originate a traceroute. It gates the
	// "Traceroute from here" menu item and is true only for L3-capable drivers.
	L3Capable bool `json:"l3capable" example:"true"`
	// LiveLinks reports whether a link added or removed reaches the node while
	// it runs, on KubeNDT Meshnet. A node that binds its interfaces at start
	// (a guest VM) is recreated instead.
	LiveLinks bool `json:"liveLinks" example:"true"`
	// IfaceNames is how the node's driver wants a link's interface named,
	// absent for a node that takes any Linux name.
	IfaceNames *InterfaceNameConstraintsDoc `json:"ifaceNames,omitempty"`
	// Recovery is set while the pod's configuration is not all there:
	// "recovering" while it is being put back (a Restart, or the recovery of
	// a pod Kubernetes recreated) and "failed" when that did not end well,
	// with why in recoveryError. A Restart of the pod tries again.
	Recovery      string `json:"recovery,omitempty" example:"failed"`
	RecoveryError string `json:"recoveryError,omitempty"`
	// Exposed lists the pod's ports open on the workers.
	Exposed []ExposedPort `json:"exposed,omitempty"`
}

// PodsListResponse is returned by GET /pods/:namespace.
type PodsListResponse struct {
	Pods []PodInfo `json:"pods"`
	// ExposePorts says whether the account asking may open a port of a pod
	// of this namespace on the workers.
	ExposePorts bool `json:"exposePorts" example:"false"`
}

// PodInterfaceEntry holds one interface entry returned by GET /pods/ips/:ns/:pod.
type PodInterfaceEntry struct {
	Interface string `json:"interface" example:"eth1"`
	MAC       string `json:"mac" example:"aa:bb:cc:dd:ee:ff"`
	IPv4      string `json:"ipv4" example:"10.0.0.1/24"`
	IPv6      string `json:"ipv6" example:"fd00::1/64"`
	// Every global address of the interface, both families, comma separated.
	Addresses string `json:"addresses" example:"10.0.0.1/24,fd00::1/64"`
}

// PodInterfacesResponse is returned by GET /pods/ips/:ns/:pod.
type PodInterfacesResponse struct {
	Interfaces []PodInterfaceEntry `json:"interfaces"`
}

// DriverReplayStatsDoc summarizes replay outcomes for persisted driver operations.
type DriverReplayStatsDoc struct {
	Total    int `json:"total" example:"3"`
	Replayed int `json:"replayed" example:"2"`
	Pruned   int `json:"pruned" example:"1"`
}

// RestartTimingResponse breaks down the timing of a pod restart operation.
type RestartTimingResponse struct {
	Total      string `json:"total" example:"42.50s"`
	PodRestart string `json:"pod_restart" example:"40.30s"`
	// History of the restarted pod replayed on the new pod.
	Replay string `json:"replay" example:"0.95s"`
	// Neighbour operations touching the recreated interfaces re-applied.
	PeerReplay string `json:"peer_replay" example:"1.80s"`
}

// PeerReplayStatsDoc summarizes the re-apply of neighbour interface state after a restart.
type PeerReplayStatsDoc struct {
	// Neighbours that had operations re-applied.
	Peers int `json:"peers" example:"1"`
	// Persisted operations re-run on neighbours because they touch an interface Meshnet recreated.
	Reapplied int `json:"reapplied" example:"1"`
	Failed    int `json:"failed" example:"0"`
	// Guest-VM neighbours whose TC redirect to the recreated interface was rewired instead.
	QemuRewired int `json:"qemu_rewired" example:"0"`
}

// LinkMTUDoc is what the link pass did after the wiring: the MTU it settled
// on for the namespace, the links it covered, the interfaces it changed and
// the extra addresses it wrote. With KubeNDT Meshnet, changed also counts the
// Topologies whose declarations it wrote, and the rest is the VM guests'.
type LinkMTUDoc struct {
	MTU       int `json:"mtu" example:"1450"`
	Links     int `json:"links" example:"4"`
	Changed   int `json:"changed" example:"8"`
	Addresses int `json:"addresses" example:"2"`
}

// RestartPodResponseDoc is returned by PATCH /pods/restart/:namespace/:podName.
type RestartPodResponseDoc struct {
	Message            string               `json:"message" example:"Pod router1-0 restarted successfully"`
	ReplayedOperations int                  `json:"replayed_operations" example:"2"`
	Replay             DriverReplayStatsDoc `json:"replay"`
	// All zeros on the fork's path, where the neighbours keep their interfaces.
	PeerReplay PeerReplayStatsDoc `json:"peer_replay"`
	// How the links are kept: fork when the Meshnet daemon keeps the neighbours'
	// ends through the restart, stock when KubeNDT remakes and replays them.
	MeshnetPath string                `json:"meshnet_path" example:"fork"`
	LinkMTU     LinkMTUDoc            `json:"link_mtu"`
	Warnings    []WarningDoc          `json:"warnings"`
	TookTime    RestartTimingResponse `json:"took_time"`
	Timeline    OperationTimeline     `json:"timeline"`
}

// InterfaceDetail holds IP/MAC info for a single interface.
type InterfaceDetail struct {
	IP  string `json:"ip" example:"10.0.0.1/24"`
	MAC string `json:"mac" example:"aa:bb:cc:dd:ee:ff"`
}

// NATRule describes a port-forwarding rule.
type NATRule struct {
	ExternalPort int    `json:"externalPort" example:"8080"`
	InternalIP   string `json:"internalIP" example:"10.0.0.5"`
	InternalPort int    `json:"internalPort" example:"80"`
	Protocol     string `json:"protocol" example:"tcp"`
}

// PodInterfaceInfo is returned for a single pod by GET /pods/ips/:ns/:pod
// and also appears as a value in the map returned by GET /namespaces/ips/:ns.
type PodInterfaceInfo struct {
	Interfaces map[string]InterfaceDetail `json:"interfaces"`
	NAT        []NATRule                  `json:"nat,omitempty"`
}

// QdiscResponse is returned by GET /pods/tc/:ns/:pod/:iface.
type QdiscResponse struct {
	Interface string      `json:"interface" example:"eth1"`
	TCParams  *QdiscState `json:"tcparams"`
}

// PodQdiscsResponse is returned by GET /pods/tc/:ns/:pod.
type PodQdiscsResponse struct {
	Pod        string                 `json:"pod" example:"host-0"`
	Interfaces map[string]*QdiscState `json:"interfaces"`
}

// PodMetricsResponse is returned by GET /pods/metrics/:ns/:pod when metrics-server is available.
type PodMetricsResponse struct {
	Available   bool   `json:"available" example:"true"`
	Pod         string `json:"pod" example:"router1-0"`
	CPUMilli    int64  `json:"cpu_milli" example:"145"`
	MemoryBytes int64  `json:"memory_bytes" example:"52428800"`
	MemoryMiB   int64  `json:"memory_mib" example:"50"`
}

// PodMetricsUnavailableResponse is returned by GET /pods/metrics/:ns/:pod when metrics-server is not installed.
type PodMetricsUnavailableResponse struct {
	Available bool   `json:"available" example:"false"`
	Error     string `json:"error" example:"metrics-server not available or not installed"`
}

// NamespacePodMetrics is the per-pod entry inside a NamespaceMetricsResponse.
type NamespacePodMetrics struct {
	Pod         string `json:"pod" example:"frr-router-0"`
	CPUMilli    int64  `json:"cpu_milli" example:"145"`
	MemoryBytes int64  `json:"memory_bytes" example:"52428800"`
	MemoryMiB   int64  `json:"memory_mib" example:"50"`
}

// NamespaceMetricsResponse is returned by GET /namespaces/metrics/:ns when metrics-server is available.
// It reports CPU (millicores) and memory (bytes/MiB) usage per pod and aggregated over the namespace.
type NamespaceMetricsResponse struct {
	Available        bool                  `json:"available" example:"true"`
	Namespace        string                `json:"namespace" example:"modify-ospf"`
	PodCount         int                   `json:"pod_count" example:"6"`
	Pods             []NamespacePodMetrics `json:"pods"`
	TotalCPUMilli    int64                 `json:"total_cpu_milli" example:"870"`
	TotalMemoryBytes int64                 `json:"total_memory_bytes" example:"314572800"`
	TotalMemoryMiB   int64                 `json:"total_memory_mib" example:"300"`
}

// ─── Network ─────────────────────────────────────────────────────────────────

// NetworkTopologyResponse is returned by GET /network/get-network/:ns.
// NetworkAddSpecDoc is the add section of a modify: nodes and links as the
// deploy takes them, and annotations for the graph, one with an id already
// drawn replaces it.
type NetworkAddSpecDoc struct {
	Nodes       []NodeSpec   `json:"nodes"`
	Links       []LinkSpec   `json:"links"`
	Annotations []Annotation `json:"annotations,omitempty"`
}

type NetworkTopologyResponse struct {
	Nodes []NodeSpec `json:"nodes"`
	Links []LinkSpec `json:"links"`
	// The graph's layout, with ?layout=true and when there is one.
	Layout *Layout `json:"layout,omitempty"`
	// The placement the namespace was deployed with, when any.
	Placement string `json:"placement,omitempty" example:"pack"`
}

// DeployTimingResponse breaks down deployment duration by phase.
type DeployTimingResponse struct {
	Total            string `json:"total" example:"51.43s"`
	ResourceCreation string `json:"resource_creation" example:"0.24s"`
	NodeRunning      string `json:"node_running" example:"45.01s"`
	// Duration of the post-deploy heal pass (interface validation and repair),
	// or on the fork's path of the wait on the Meshnet daemon's status.
	// Key kept for compatibility, same figure as timeline.backend_ms.heal.
	Reconciliation string `json:"reconciliation" example:"6.18s"`
}

// WarningDoc describes a non-fatal incident surfaced in deploy/modify responses.
// The operation still succeeded; the caller is expected to display these to
// the user so they know something they declared was not fully applied (e.g.
// a mount file that was not found in the namespace file manager).
type WarningDoc struct {
	Node   string `json:"node,omitempty" example:"web-server"`
	Kind   string `json:"kind" example:"mount_file_missing"`
	File   string `json:"file,omitempty" example:"web-server/index.html"`
	Detail string `json:"detail" example:"File \"web-server/index.html\" not found in namespace file manager. Mount skipped, the pod will start without it."`
}

// DeployNetworkResponse is returned by POST /network/deploy-network/:ns.
type DeployNetworkResponse struct {
	Message  string               `json:"message" example:"Network infrastructure deployed successfully"`
	TookTime DeployTimingResponse `json:"took_time"`
	Timeline OperationTimeline    `json:"timeline"`
	LinkMTU  LinkMTUDoc           `json:"link_mtu"`
	// How the links were checked: fork when the Meshnet daemon's status showed
	// them wired, stock when KubeNDT's heal pass read the pods.
	MeshnetPath string       `json:"meshnet_path" example:"fork"`
	Warnings    []WarningDoc `json:"warnings"`
}

// ClearTimingResponse holds the duration for a clear operation.
type ClearTimingResponse struct {
	Total string `json:"total" example:"1.20s"`
}

// ClearTopologyResponse is returned by DELETE /network/clear-topology/:ns.
type ClearTopologyResponse struct {
	Message  string              `json:"message" example:"Topology resources cleared successfully"`
	TookTime ClearTimingResponse `json:"took_time"`
}

// NetworkDeleteSpecDoc is the delete portion for modify-network payload.
type NetworkDeleteSpecDoc struct {
	Nodes []string   `json:"nodes"`
	Links []LinkSpec `json:"links"`
	// Ids of annotations to remove from the graph.
	Annotations []string `json:"annotations,omitempty"`
}

// NetworkUpdateSpecDoc is the update portion of the modify-network payload:
// what changes where it is. A field left out stays as it is, and one given
// replaces the whole of what it was, so an empty one clears it.
type NetworkUpdateSpecDoc struct {
	// Each entry is a node by name with the fields to change. Its pods are
	// recreated with their configuration replayed, unless only its icon or its
	// exposed ports change. Another driver drops that configuration. Replicas
	// are scale's.
	Nodes []NodeSpec `json:"nodes,omitempty"`
	// Each entry is a link by one of its ends (node and localIntf) with any of
	// name, delay, jitter, loss, bandwidth, mtu and kind. No pod is recreated
	// and no configuration is lost. Naming any of the shaping puts on both ends
	// what the link declares, over what a configure had there. For another
	// address or end, delete the link and add it.
	Links []LinkSpec `json:"links,omitempty"`
}

// NetworkModifyRequestDoc is the request body for POST /network/modify-network/:ns.
// Every section is optional, but the request must include at least one of them
// with content. Execution order inside a single request is:
// delete → scale-down → update → scale-up → add.
type NetworkModifyRequestDoc struct {
	Add    NetworkAddSpecDoc    `json:"add"`
	Delete NetworkDeleteSpecDoc `json:"delete"`
	Update NetworkUpdateSpecDoc `json:"update"`
	// Scale changes the replica count of existing nodes. Each entry takes
	// the absolute number of replicas the node should end with. Replicas
	// must be >= 1 (to remove a node entirely use delete.nodes).
	Scale []ScaleSpec `json:"scale"`
	// Positions merged per pod, how a new node gets its spot on the graph.
	Positions map[string]NodePosition `json:"positions,omitempty"`
}

// ModifyTimingResponse breaks down modify duration by phase.
type ModifyTimingResponse struct {
	Total            string `json:"total" example:"5.23s"`
	ModifyOperations string `json:"modify_operations" example:"3.12s"`
	// Duration of the post-modify heal pass, or on the fork's path of the wait on
	// the Meshnet daemon's status. Key kept for compatibility, same as timeline.backend_ms.heal.
	Reconciliation string `json:"reconciliation" example:"2.11s"`
}

// ModifyNetworkResponse is returned by POST /network/modify-network/:ns.
type ModifyNetworkResponse struct {
	Message  string               `json:"message" example:"network-modify applied successfully"`
	TookTime ModifyTimingResponse `json:"took_time"`
	Timeline OperationTimeline    `json:"timeline"`
	LinkMTU  LinkMTUDoc           `json:"link_mtu"`
	// How the links were kept: fork when the Meshnet daemon wired them live, stock
	// when KubeNDT's own passes did.
	MeshnetPath    string       `json:"meshnet_path" example:"fork"`
	DeletedNodes   []string     `json:"deleted_nodes"`
	UpdatedNodes   []string     `json:"updated_nodes"`
	UpdatedLinks   []string     `json:"updated_links" example:"router1-0:eth1 - host1-0:eth1"`
	RestartedPods  []string     `json:"restarted_pods"`
	ScaledUpPods   []string     `json:"scaled_up_pods"`
	ScaledDownPods []string     `json:"scaled_down_pods"`
	AddNodesCount  int          `json:"add_nodes_count" example:"1"`
	AddLinksCount  int          `json:"add_links_count" example:"1"`
	DelNodesCount  int          `json:"del_nodes_count" example:"0"`
	DelLinksCount  int          `json:"del_links_count" example:"0"`
	ScaleCount     int          `json:"scale_count" example:"1"`
	Warnings       []WarningDoc `json:"warnings"`
}

// DiffNetworkResponse is returned by POST /network/diff-network/:ns.
type DiffNetworkResponse struct {
	// The lab already is the topology sent.
	Same bool `json:"same" example:"false"`
	// Only on a namespace with no topology: the one sent goes to POST
	// /network/deploy-network, and modify is empty.
	Deploy bool `json:"deploy,omitempty" example:"false"`
	// The request that takes the lab there, for POST /network/modify-network.
	Modify NetworkModifyRequestDoc `json:"modify"`
	// The pods that request makes, makes again or takes away, and the ones that
	// lose configuration.
	Pods     []PodEffect  `json:"pods"`
	Warnings []WarningDoc `json:"warnings"`
}

// ModifyFailedResponse is the 500 of a modify. A node that did not come up as
// updated goes back to what it was and is named in not_updated, with the end
// of its pods' logs. The rest of the request is applied.
type ModifyFailedResponse struct {
	Error      string       `json:"error" example:"node 'router1' did not come up as updated: pod 'router1-0' cannot start due to an image error (ErrImagePull)"`
	NotUpdated []string     `json:"not_updated,omitempty" example:"router1"`
	PodLogs    []PodLogTail `json:"pod_logs,omitempty"`
	Warnings   []WarningDoc `json:"warnings,omitempty"`
}

// ConfigureTimingResponse breaks down configure duration.
type ConfigureTimingResponse struct {
	Total                string `json:"total" example:"1.23s"`
	SequentialEquivalent string `json:"sequential_equivalent" example:"7.81s"`
}

// ConfigureErrorDoc is one action that failed in a configure request.
type ConfigureErrorDoc struct {
	Pod    string `json:"pod" example:"router1-0"`
	Driver string `json:"driver" example:"FRRRouterDriver"`
	Error  string `json:"error" example:"exec error: exit status 2 | output: Cannot find device \"eth9\""`
}

// ConfigureActionResultDoc is the outcome of one action on one pod.
type ConfigureActionResultDoc struct {
	Pod         string `json:"pod" example:"router1"`
	ResolvedPod string `json:"resolved_pod,omitempty" example:"router1-0"`
	Driver      string `json:"driver" example:"FRRRouterDriver"`
	Action      string `json:"action" example:"set_ip"`
	// success, failed or skipped (already applied since the pod was created).
	Status   string   `json:"status" example:"success"`
	Commands []string `json:"commands,omitempty" example:"ip addr replace 10.0.0.1/24 dev eth1"`
	Output   string   `json:"output,omitempty"`
	Error    string   `json:"error,omitempty"`
	// Wall time of the pod's whole batch, set on its first action only.
	PodTookMs float64 `json:"pod_took_ms,omitempty" example:"312.4"`
}

// ConfigureNetworkResponse is returned by POST /network/configure/:ns.
type ConfigureNetworkResponse struct {
	// success, or completed_with_errors when any action failed.
	Status        string                     `json:"status" example:"success"`
	Successes     int                        `json:"successes" example:"8"`
	Failures      int                        `json:"failures" example:"0"`
	Skipped       int                        `json:"skipped" example:"0"`
	Errors        []ConfigureErrorDoc        `json:"errors"`
	ActionResults []ConfigureActionResultDoc `json:"action_results"`
	// Present when the request's links section changed an MTU.
	LinkMTU  *LinkMTUDoc             `json:"link_mtu,omitempty"`
	Warnings []WarningDoc            `json:"warnings,omitempty"`
	TookTime ConfigureTimingResponse `json:"took_time"`
	Speedup  float64                 `json:"speedup" example:"6.35"`
}

// NodePosition is one node's canvas coordinates; the positions endpoints
// take and return the map of node name to it, with no wrapper.
type NodePosition struct {
	X float64 `json:"x" example:"120.5"`
	Y float64 `json:"y" example:"340.0"`
}

// Layout is a namespace's graph layout, the positions of its nodes and the
// annotations drawn on it, one document kept in the namespace.
type Layout struct {
	Positions   map[string]NodePosition `json:"positions"`
	Annotations []Annotation            `json:"annotations"`
}

// Annotation is a note, rectangle or ellipse on the graph. Colour, border
// and text size are the names of the graph's palette, not free values.
type Annotation struct {
	ID     string  `json:"id" example:"a1"`
	Type   string  `json:"type" example:"rect"`
	X      float64 `json:"x" example:"40"`
	Y      float64 `json:"y" example:"60"`
	Width  float64 `json:"width,omitempty" example:"320"`
	Height float64 `json:"height,omitempty" example:"200"`
	Text   string  `json:"text,omitempty" example:"Site A"`
	Color  string  `json:"color,omitempty" example:"blue"`
	Border string  `json:"border,omitempty" example:"dashed"`
	// The fill: none, glass (the default) or solid.
	Fill     string `json:"fill,omitempty" example:"solid"`
	TextSize string `json:"text_size,omitempty" example:"md"`
	// Where the text sits in the shape: a corner, a side or the centre.
	TextAnchor string `json:"text_anchor,omitempty" example:"center"`
	Locked     bool   `json:"locked,omitempty"`
	Z          int    `json:"z,omitempty"`
}

// ─── Files ────────────────────────────────────────────────────────────────────

// FileEntry is a single item returned in the file listing.
type FileEntry struct {
	Name    string `json:"name" example:"ospfd.conf"`
	Type    string `json:"type" example:"file"`
	Size    int64  `json:"size" example:"2048"`
	Path    string `json:"path" example:"/prueba/ospfd.conf"`
	ModTime string `json:"modTime" example:"2026-03-10 08:15:00"`
}

// FilesListResponse is returned by GET /files/:ns.
type FilesListResponse struct {
	Files []FileEntry `json:"files"`
}

// UpdateFileContentRequest is the body for PUT /files/:ns/:filename.
type UpdateFileContentRequest struct {
	Content string `json:"content" example:"hostname router1"`
}

// CreateFolderRequest is the body for POST /file-ops/:ns/folder.
type CreateFolderRequest struct {
	Path string `json:"path" example:"configs/routers"`
}

// RenameFileRequest is the body for POST /file-ops/:ns/rename.
type RenameFileRequest struct {
	OldPath string `json:"oldPath" example:"configs/old.conf"`
	NewPath string `json:"newPath" example:"configs/new.conf"`
}

// ─── Drivers ─────────────────────────────────────────────────────────────────

// InterfaceNameConstraintsDoc is the optional set of rules a driver imposes
// on pod-side interface names. Omitted when the driver places no extra
// constraints beyond the Linux kernel ones.
type InterfaceNameConstraintsDoc struct {
	Pattern      string   `json:"pattern" example:"^eth\\d+$"`
	PatternHuman string   `json:"patternHuman" example:"ethN (e.g. eth1, eth10, eth42)"`
	Reserved     []string `json:"reserved" example:"eth0"`
	// Template is how the driver names its Nth interface when that is not
	// ethN, with First the lowest N.
	Template string `json:"template,omitempty" example:"Gi0-0-0-%d"`
	First    int    `json:"first,omitempty" example:"0"`
}

// DriverInfo is a single driver entry returned by GET /drivers/ and
// the full response of GET /drivers/{driver}.
type DriverInfo struct {
	Name                     string                       `json:"name" example:"frr-router"`
	Type                     string                       `json:"type" example:"router"`
	Executor                 string                       `json:"executor" example:"kubectl"`
	IsDefault                bool                         `json:"isDefault" example:"true"`
	Capabilities             []CapabilityEntry            `json:"capabilities"`
	InterfaceNameConstraints *InterfaceNameConstraintsDoc `json:"interfaceNameConstraints,omitempty"`
	Tools                    []string                     `json:"tools" example:"trace,iperf"`
	KnownImages              []string                     `json:"knownImages" example:"quay.io/frrouting/frr:10.7.1"`
	// ImageSource is there for a driver whose image each site builds.
	ImageSource *DriverImageSourceDoc `json:"imageSource,omitempty"`
	Shells      []DriverShellEntry    `json:"shells"`
	Aliases     []string              `json:"aliases" example:"BasicHostDriver"`
}

// DriverImageSourceDoc is what a driver says of an image no registry carries:
// the folder of the repository it is built from and whose software it is.
type DriverImageSourceDoc struct {
	Built string `json:"built,omitempty" example:"deploy/custom_images/xrd"`
	Terms string `json:"terms,omitempty" example:"XRd is Cisco's software under Cisco's terms."`
}

// DriverShellEntry is one shell a driver's nodes open, by its mode.
type DriverShellEntry struct {
	Mode  string `json:"mode" example:"vtysh"`
	Label string `json:"label" example:"vtysh console"`
}

// DriversListResponse is returned by GET /drivers/.
type DriversListResponse struct {
	Drivers []DriverInfo `json:"drivers"`
	// The families capabilities are listed under, in listing order.
	Families []CapabilityFamilyEntry `json:"families"`
}

// DriverMethodParamEntry describes one parameter of an action: the JSON field
// of the configure request, its kind (iface, iface_list, cidr, ip, port, text,
// object, command) and whether the action needs it.
type DriverMethodParamEntry struct {
	Name     string `json:"name" example:"iface"`
	Type     string `json:"type" example:"iface"`
	Required bool   `json:"required" example:"true"`
	// Choices is the closed set the value comes from on this driver, absent when it is open.
	Choices []string `json:"choices,omitempty" example:"broadcast,point-to-point"`
	// Min and Max bound a number, and each number of a list. Absent when nothing bounds it.
	Min *int `json:"min,omitempty" example:"1"`
	Max *int `json:"max,omitempty" example:"65535"`
	// Hint is a line on what the value means, a unit for one.
	Hint string `json:"hint,omitempty" example:"seconds"`
}

// DriverMethodEntry describes one action a driver supports.
type DriverMethodEntry struct {
	Name    string                    `json:"name" example:"link_up"`
	Label   string                    `json:"label" example:"Bring interface up"`
	Params  []DriverMethodParamEntry  `json:"params"`
	Example *DriverMethodExampleEntry `json:"example,omitempty"`
	// Undo is the action that takes this one back on this driver, with the same fields. Absent when what it sets is replaced and never removed.
	Undo string `json:"undo,omitempty" example:"link_down"`
	// IsUndo marks an action that undoes another.
	IsUndo bool `json:"is_undo,omitempty"`
}

// DriverMethodExampleEntry is what the action resolves to for sample
// parameters, absent for a driver that plans from the pod.
type DriverMethodExampleEntry struct {
	Params   map[string]interface{} `json:"params"`
	Commands []string               `json:"commands" example:"ip link set eth1 up"`
}

// CapabilityFamilyEntry is the family a capability is listed under.
type CapabilityFamilyEntry struct {
	ID    string `json:"id" example:"interfaces"`
	Label string `json:"label" example:"Interfaces and addressing"`
}

// CapabilityEntry describes one capability of a driver.
type CapabilityEntry struct {
	ID          string                `json:"id" example:"L3Capable"`
	Family      CapabilityFamilyEntry `json:"family"`
	Label       string                `json:"label" example:"Level 3: IP addressing"`
	Description string                `json:"description" example:"Management of addressing and routes."`
	Methods     []DriverMethodEntry   `json:"methods"`
}

// DriverOperationHistoryEntryDoc describes one persisted driver action execution.
type DriverOperationHistoryEntryDoc struct {
	ID         int64       `json:"id" example:"12"`
	PodName    string      `json:"pod_name" example:"router1-0"`
	DriverType string      `json:"driver_type" example:"*drivers.FRRRouterDriver"`
	ActionType string      `json:"action_type" example:"add_static_route"`
	ExecutedAt string      `json:"executed_at" example:"2026-03-22T11:25:44.113Z"`
	Action     ActionEntry `json:"action"`
	Commands   []string    `json:"commands,omitempty" example:"ip route replace 10.10.0.0/16 via 10.0.0.1 dev net1"`
	// The action that takes the row back from the node. Absent when nothing does: such a row goes by being forgotten and its pod restarted.
	Undo *ActionEntry `json:"undo,omitempty"`
	// The ids of the other rows that leave with this one, as a routing process takes its interfaces.
	Takes []int64 `json:"takes,omitempty" example:"13,14"`
	// The undo is kept as a row of its own: the node would get the state back by itself, as the cluster's default route.
	UndoStays bool `json:"undo_stays,omitempty" example:"false"`
}

// HistoryRowRefDoc names a row of a history by its pod and its id there, as GET /drivers/history gives them.
type HistoryRowRefDoc struct {
	Pod string `json:"pod" example:"router1-0"`
	ID  int64  `json:"id" example:"12"`
}

// UndoConfAskDoc is a row asked to go, by its pod and its id there.
type UndoConfAskDoc struct {
	Pod string `json:"pod" example:"router1-0"`
	ID  int64  `json:"id" example:"12"`
	// Forget it and restart its pod though an action undoes it, for an undo the node refuses.
	Restart bool `json:"restart,omitempty" example:"false"`
}

// UndoConfRequestDoc is the body of POST /network/undo-conf/:ns.
type UndoConfRequestDoc struct {
	// Rows of the namespace's histories.
	Rows []UndoConfAskDoc `json:"rows"`
}

// UndoConfRowDoc is one row asked to go and how it does.
type UndoConfRowDoc struct {
	ID     int64  `json:"id" example:"12"`
	Pod    string `json:"pod" example:"router1-0"`
	Action string `json:"action" example:"ospf_add_network"`
	// Its undo and the commands it runs, when it goes that way.
	Undo     *ActionEntry `json:"undo,omitempty"`
	Commands []string     `json:"commands,omitempty" example:"vtysh -c 'configure terminal' -c 'router ospf' -c 'no network 10.0.6.0/24 area 0'"`
	// The row whose undo takes this one too, so nothing is sent for it.
	With int64 `json:"with,omitempty" example:"0"`
	// The row is forgotten and its pod restarted, for the reason given: nothing undoes it, or a restart was asked for.
	Restart bool   `json:"restart,omitempty" example:"false"`
	Reason  string `json:"reason,omitempty" example:"nothing undoes it"`
	// The undo is kept as a row of its own.
	UndoStays bool `json:"undo_stays,omitempty" example:"false"`
}

// UndoConfTakenDoc is a row nobody asked to remove that leaves with one that was.
type UndoConfTakenDoc struct {
	ID     int64  `json:"id" example:"14"`
	Pod    string `json:"pod" example:"router1-0"`
	Action string `json:"action" example:"isis_add_interface"`
	By     int64  `json:"by" example:"12"`
}

// UndoConfResponseDoc is returned by POST /network/undo-conf/:ns.
type UndoConfResponseDoc struct {
	Namespace string           `json:"namespace" example:"kubendt-test"`
	Rows      []UndoConfRowDoc `json:"rows"`
	// The request for POST /network/configure with the undos, in the order to run.
	Configure ConfigureNetworkRequest `json:"configure"`
	// The rows to delete from the history after it, and the pods to restart then.
	Forget  []HistoryRowRefDoc `json:"forget"`
	Restart []string           `json:"restart" example:"router1-0"`
	// What else leaves the history.
	Takes []UndoConfTakenDoc `json:"takes"`
}

// PodDriverHistoryResponseDoc is returned by GET /drivers/history/:namespace/:podName.
type PodDriverHistoryResponseDoc struct {
	Namespace  string                           `json:"namespace" example:"test-small"`
	Pod        string                           `json:"pod" example:"router1-0"`
	Operations []DriverOperationHistoryEntryDoc `json:"operations"`
}

// NamespaceDriverHistoryResponseDoc is returned by GET /drivers/history/:namespace.
type NamespaceDriverHistoryResponseDoc struct {
	Namespace  string                           `json:"namespace" example:"test-small"`
	Operations []DriverOperationHistoryEntryDoc `json:"operations"`
}

// DeleteDriverHistoryByIDResponseDoc is returned by DELETE /drivers/history/:id.
type DeleteDriverHistoryByIDResponseDoc struct {
	Message string `json:"message" example:"operation deleted"`
	ID      int64  `json:"id" example:"42"`
}

// DeletePodDriverHistoryResponseDoc is returned by DELETE /drivers/history/namespace/:namespace/pod/:podName.
type DeletePodDriverHistoryResponseDoc struct {
	Message   string `json:"message" example:"pod history deleted"`
	Namespace string `json:"namespace" example:"test-small"`
	Pod       string `json:"pod" example:"router1-0"`
}

// DeleteNamespaceDriverHistoryResponseDoc is returned by DELETE /drivers/history/namespace/:namespace.
type DeleteNamespaceDriverHistoryResponseDoc struct {
	Message   string `json:"message" example:"namespace history deleted"`
	Namespace string `json:"namespace" example:"test-small"`
}

// ─── Cluster ─────────────────────────────────────────────────────────────────

// ClusterNodeInfo describes a single Kubernetes node.
type ClusterNodeInfo struct {
	Name             string   `json:"name" example:"k8s-worker-1"`
	Roles            []string `json:"roles" example:"worker"`
	Status           string   `json:"status" example:"Ready"`
	CPUCapacity      string   `json:"cpu_capacity" example:"8"`
	MemoryCapacity   string   `json:"memory_capacity" example:"15.56Gi"`
	CPUUsage         string   `json:"cpu_usage" example:"423m"`
	MemoryUsage      string   `json:"memory_usage" example:"4.32Gi"`
	CPUPercentage    float64  `json:"cpu_percentage" example:"5.28"`
	MemoryPercentage float64  `json:"memory_percentage" example:"27.77"`
	KubeletVersion   string   `json:"kubelet_version" example:"v1.31.0"`
	Meshnet          string   `json:"meshnet" example:"running"`
	// False for a node the scheduler keeps lab pods off: cordoned or tainted,
	// as a control plane usually is.
	Schedulable bool `json:"schedulable" example:"true"`
	// The largest MTU a link from this node to another carries without
	// fragmenting, where KubeNDT Meshnet publishes it.
	VXLANMTU int `json:"vxlan_mtu,omitempty" example:"1450"`
	// The pods the node runs and how many its kubelet takes.
	Pods        int `json:"pods,omitempty" example:"41"`
	PodsAllowed int `json:"pods_allowed,omitempty" example:"110"`
}

// DeployFailedResponse is the 500 of a deploy. When the pods are the cause
// (one never Ready, or one whose process ended) what was created is rolled
// back, and the end of those pods' logs is kept here, since the pods are gone.
type DeployFailedResponse struct {
	Error      string       `json:"error" example:"timeout waiting for pods to be Ready: web-server-0 (running-not-ready, readiness probe failed)"`
	RolledBack bool         `json:"rolledBack,omitempty" example:"true"`
	PodLogs    []PodLogTail `json:"pod_logs,omitempty"`
}

// MeshnetGateResponse is the 412 returned by deploy and modify (add path) when
// the Meshnet CNI is not detected. Retry with ?force=true to proceed anyway.
type MeshnetGateResponse struct {
	Error  string `json:"error" example:"Meshnet CNI not detected in the cluster. Topology links would not be wired. Install Meshnet, or retry with force=true to deploy anyway."`
	Reason string `json:"reason" example:"meshnet_missing"`
}

// MeshnetStatusDoc mirrors the meshnet health block in the cluster status.
type MeshnetStatusDoc struct {
	State     string `json:"state" example:"ok"`
	Ready     int    `json:"ready" example:"3"`
	Desired   int    `json:"desired" example:"3"`
	Name      string `json:"name,omitempty" example:"meshnet"`
	Namespace string `json:"namespace,omitempty" example:"meshnet"`
	Message   string `json:"message,omitempty"`
	// stock, fork (KubeNDT Meshnet) or not recognised, from the DaemonSet's image.
	Flavour string `json:"flavour,omitempty" example:"fork"`
	Image   string `json:"image,omitempty" example:"ghcr.io/emigcm98/meshnet:v1.0.0"`
	// The fork's release, or the commit of one of its development builds.
	Version string `json:"version,omitempty" example:"1.0.0"`
	Commit  string `json:"commit,omitempty" example:"30ab7f0"`
	// supported, development, too-old, untested or unsupported.
	Support string `json:"support,omitempty" example:"supported"`
	URL     string `json:"url,omitempty" example:"https://github.com/emigcm98/meshnet-cni/tree/v1.0.0"`
	// Whose Topology CRD is installed: fork, stock, missing or unreadable.
	CRD string `json:"crd,omitempty" example:"fork"`
	// The images the Meshnet pods run, more than one during an upgrade.
	Images   []MeshnetImageDoc `json:"images,omitempty"`
	Warnings []string          `json:"warnings,omitempty"`
	// How KubeNDT keeps the links of a lab here: fork when the daemon does it
	// live (the fork's daemon and CRD on every node), stock for its own passes.
	Path string `json:"path,omitempty" example:"fork"`
	// Whether a link may have a kind on this cluster: KubeNDT Meshnet keeping
	// the links, with a CRD whose link ends take a speed of their own.
	LinkKinds bool `json:"link_kinds,omitempty" example:"false"`
}

// MeshnetImageDoc is one image the Meshnet pods run and on how many nodes.
type MeshnetImageDoc struct {
	Image string `json:"image" example:"ghcr.io/emigcm98/meshnet:v1.0.0"`
	Nodes int    `json:"nodes" example:"3"`
}

// MeshnetPodDoc is the Meshnet pod of a node.
type MeshnetPodDoc struct {
	Name     string `json:"name" example:"meshnet-x7k2p"`
	Ready    bool   `json:"ready" example:"true"`
	Restarts int    `json:"restarts" example:"0"`
	Started  string `json:"started,omitempty" example:"2026-11-27T13:18:00Z"`
	Image    string `json:"image" example:"ghcr.io/emigcm98/meshnet:v1.0.0"`
	// stock, fork or not recognised, from the pod's image.
	Flavour string `json:"flavour" example:"fork"`
	Version string `json:"version,omitempty" example:"1.0.0"`
	Commit  string `json:"commit,omitempty" example:"30ab7f0"`
	URL     string `json:"url,omitempty" example:"https://github.com/emigcm98/meshnet-cni/tree/v1.0.0"`
	// Set when the pod runs another image than its DaemonSet asks for.
	Outdated bool `json:"outdated,omitempty" example:"false"`
}

// ClusterStatusResponse is returned by GET /cluster/status.
type ClusterStatusResponse struct {
	Nodes   []ClusterNodeInfo `json:"nodes"`
	Ready   int               `json:"ready" example:"1"`
	Total   int               `json:"total" example:"1"`
	Meshnet MeshnetStatusDoc  `json:"meshnet"`
	// Cluster-wide weighted averages computed as sum(usage)/sum(capacity)
	// across nodes that report metrics. Zero when metrics-server is
	// unavailable or no node reports metrics.
	AvgCPUPercentage    float64 `json:"avg_cpu_percentage" example:"5.28"`
	AvgMemoryPercentage float64 `json:"avg_memory_percentage" example:"27.77"`
}

// NodeAddressDoc is one address reported by the Kubernetes node object.
type NodeAddressDoc struct {
	Type    string `json:"type" example:"InternalIP"`
	Address string `json:"address" example:"10.0.0.5"`
}

// NodeConditionDoc is one condition reported by the Kubernetes node object.
type NodeConditionDoc struct {
	Type           string `json:"type" example:"Ready"`
	Status         string `json:"status" example:"True"`
	Reason         string `json:"reason" example:"KubeletReady"`
	Message        string `json:"message" example:"kubelet is posting ready status"`
	LastTransition string `json:"last_transition" example:"2026-04-28T12:05:00Z"`
}

// NodeTaintDoc is one taint applied to the node.
type NodeTaintDoc struct {
	Key       string `json:"key" example:"node-role.kubernetes.io/control-plane"`
	Value     string `json:"value,omitempty" example:""`
	Effect    string `json:"effect" example:"NoSchedule"`
	TimeAdded string `json:"time_added,omitempty" example:"2026-04-28T12:00:00Z"`
}

// NodeResourceQuantityDoc holds capacity/allocatable values in canonical units.
type NodeResourceQuantityDoc struct {
	CPUMilli    int64 `json:"cpu_milli" example:"6000"`
	MemoryBytes int64 `json:"memory_bytes" example:"7290974208"`
	Pods        int64 `json:"pods" example:"110"`
	StorageEph  int64 `json:"storage_ephemeral_bytes" example:"42949672960"`
}

// NodeOSInfoDoc describes the operating system reported by the kubelet.
type NodeOSInfoDoc struct {
	OperatingSystem string `json:"operating_system" example:"linux"`
	Architecture    string `json:"architecture" example:"amd64"`
	OSImage         string `json:"os_image" example:"Ubuntu 22.04.4 LTS"`
	KernelVersion   string `json:"kernel_version" example:"5.15.0-105-generic"`
}

// NodeVersionsInfoDoc describes the kubelet and container runtime versions.
type NodeVersionsInfoDoc struct {
	KubeletVersion          string `json:"kubelet_version" example:"v1.32.2"`
	ContainerRuntimeVersion string `json:"container_runtime_version" example:"containerd://1.7.20"`
}

// NodeDetailResponse is returned by GET /cluster/nodes/{name}. It exposes
// everything kubectl can derive about a node, pod CIDR, addresses, OS info,
// versions, conditions, taints, labels, annotations and (when metrics-server
// is reachable) the current resource usage.
type NodeDetailResponse struct {
	Name              string                  `json:"name" example:"k8s-worker-1"`
	Roles             []string                `json:"roles" example:"worker"`
	Status            string                  `json:"status" example:"Ready"`
	CreationTimestamp string                  `json:"creation_timestamp" example:"2026-04-28T12:00:00Z"`
	PodCIDR           string                  `json:"pod_cidr" example:"10.244.1.0/24"`
	PodCIDRs          []string                `json:"pod_cidrs" example:"10.244.1.0/24"`
	Addresses         []NodeAddressDoc        `json:"addresses"`
	OSInfo            NodeOSInfoDoc           `json:"os_info"`
	Versions          NodeVersionsInfoDoc     `json:"versions"`
	Capacity          NodeResourceQuantityDoc `json:"capacity"`
	Allocatable       NodeResourceQuantityDoc `json:"allocatable"`
	Conditions        []NodeConditionDoc      `json:"conditions"`
	Taints            []NodeTaintDoc          `json:"taints"`
	Labels            map[string]string       `json:"labels"`
	Annotations       map[string]string       `json:"annotations"`
	CPUMilliUsage     int64                   `json:"cpu_milli_usage" example:"423"`
	MemoryBytesUsage  int64                   `json:"memory_bytes_usage" example:"4633038848"`
	CPUPercentage     float64                 `json:"cpu_percentage" example:"5.28"`
	MemoryPercentage  float64                 `json:"memory_percentage" example:"27.77"`
	Meshnet           string                  `json:"meshnet" example:"running"`
	// False for a node the scheduler keeps lab pods off.
	Schedulable bool `json:"schedulable" example:"true"`
	// The node's Meshnet pod, when it has one.
	MeshnetPod *MeshnetPodDoc `json:"meshnet_pod,omitempty"`
	// The largest MTU a link from this node to another carries without
	// fragmenting, where KubeNDT Meshnet publishes it.
	VXLANMTU int `json:"vxlan_mtu,omitempty" example:"1450"`
	// The pods the node runs, to read against allocatable.pods.
	Pods int `json:"pods,omitempty" example:"41"`
	// How much of each of the node's pod ranges is taken, absent where the
	// cluster's network gives addresses from a pool of its own.
	PodRanges []PodRangeDoc `json:"pod_ranges,omitempty"`
}

// PodRangeDoc is one pod range of a node and the addresses taken of it.
type PodRangeDoc struct {
	CIDR string `json:"cidr" example:"10.244.1.0/24"`
	// Absent for an IPv6 range.
	Addresses int `json:"addresses,omitempty" example:"254"`
	Used      int `json:"used" example:"37"`
}

// ─── System ──────────────────────────────────────────────────────────────────

// HealthResponse is returned by GET /healthz.
type HealthResponse struct {
	Status     string `json:"status" example:"ok"`
	Service    string `json:"service" example:"kubendt-backend"`
	Version    string `json:"version" example:"0.1.0-pre"`
	Commit     string `json:"commit" example:"abc1234"`
	BuildDate  string `json:"build_date" example:"2026-04-28T12:00:00Z"`
	ServerTime string `json:"server_time" example:"2026-04-28T12:05:00Z"`
}

// ReadinessResponse is returned by GET /readyz.
type ReadinessResponse struct {
	Status     string            `json:"status" example:"ready"`
	Checks     map[string]string `json:"checks" swaggertype:"object,string" example:"database:ok,kubernetes:ok"`
	ServerTime string            `json:"server_time" example:"2026-04-28T12:05:00Z"`
}

// VersionResponse is returned by GET /version.
type VersionResponse struct {
	Service   string `json:"service" example:"kubendt-backend"`
	Version   string `json:"version" example:"0.1.0-pre"`
	Commit    string `json:"commit" example:"abc1234"`
	BuildDate string `json:"build_date" example:"2026-04-28T12:00:00Z"`
}

// ─── Kubeconfig ───────────────────────────────────────────────────────────────

// KubeConfigInfo is returned by GET /kube/config and POST /kube/config.
type KubeConfigInfo struct {
	Configured bool `json:"configured" example:"true"`
	// Mode is "kubeconfig", whose contexts the owner may switch between, or
	// "in-cluster", a backend on its cluster's ServiceAccount, fixed.
	Mode           string   `json:"mode" example:"kubeconfig" enums:"kubeconfig,in-cluster"`
	Path           string   `json:"path" example:"/home/user/.kube/config"`
	CurrentContext string   `json:"current_context" example:"my-cluster"`
	Contexts       []string `json:"contexts" example:"[\"my-cluster\",\"staging\"]"`
	// ContextClusterIDs maps each context name to its cluster's canonical ID
	// (the kube-system namespace UID). Contexts whose cluster is currently
	// unreachable are omitted.
	ContextClusterIDs map[string]string `json:"context_cluster_ids"`
	// ClusterID is the active cluster's, empty while it cannot be reached.
	ClusterID string `json:"cluster_id" example:"123cf645-4b94-488d-be6c-1ba407365fe3"`
}

// NamespaceOperationLockInfo describes an in-progress operation on a namespace.
type NamespaceOperationLockInfo struct {
	Namespace     string `json:"namespace" example:"open5gs"`
	OperationType string `json:"operationType" example:"deploy-network"`
	StartedAt     string `json:"startedAt" example:"2026-07-08T07:07:11Z"`
}

// NamespaceOperationResponse is returned by GET /namespaces/operation/{namespace}.
// operation_lock is null when no operation is running, edit_lock when nobody
// is editing the lab.
type NamespaceOperationResponse struct {
	OperationLock *NamespaceOperationLockInfo `json:"operation_lock"`
	EditLock      *NamespaceEditInfo          `json:"edit_lock"`
}

// NamespaceEditInfo says who is editing a lab. By is empty when nobody signs in.
type NamespaceEditInfo struct {
	By        string `json:"by" example:"alice"`
	StartedAt string `json:"started_at" example:"2026-12-28T10:32:00Z"`
	// MayEnd says whether the caller may end it without its id.
	MayEnd bool `json:"may_end" example:"false"`
}

// EditOpenedResponse is returned by POST /namespaces/edit/{namespace}. The id
// goes in the X-Kubendt-Edit header of what the edit changes.
type EditOpenedResponse struct {
	ID               string `json:"id" example:"9f1c2ab04e7d4b1c8a53e60d7f21c94b"`
	By               string `json:"by" example:"alice"`
	StartedAt        string `json:"started_at" example:"2026-12-28T10:32:00Z"`
	ExpiresInSeconds int    `json:"expires_in_seconds" example:"180"`
}

// EditKeptResponse is returned by PUT /namespaces/edit/{namespace}.
type EditKeptResponse struct {
	ExpiresInSeconds int `json:"expires_in_seconds" example:"180"`
}

// EditEndedResponse is returned by DELETE /namespaces/edit/{namespace}. Ended
// is false when there was no such edit in course.
type EditEndedResponse struct {
	Ended bool `json:"ended" example:"true"`
}

// BeingEditedResponse is the 409 of a request that would change a lab someone
// else is editing. A request of an edit that is over gets the code EDIT_LOST,
// with neither name nor time.
type BeingEditedResponse struct {
	Error     string `json:"error" example:"'alice' is editing this lab, what changes it waits until the edit ends"`
	Code      string `json:"code" example:"BEING_EDITED"`
	EditedBy  string `json:"edited_by" example:"alice"`
	StartedAt string `json:"started_at" example:"2026-12-28T10:32:00Z"`
}

// SetContextRequest is the body for POST /kube/context.
type SetContextRequest struct {
	Context string `json:"context" example:"my-cluster"`
	// Password is the owner's of the cluster switched to, needed when the
	// context is on another cluster than the active one.
	Password string `json:"password,omitempty" example:"its-admin-password"`
}

// SetKubeContextResponse is returned by POST /kube/context.
type SetKubeContextResponse struct {
	CurrentContext string `json:"current_context" example:"my-cluster"`
	ClusterID      string `json:"cluster_id" example:"123cf645-4b94-488d-be6c-1ba407365fe3"`
	// ClusterChanged is true when the context is on another cluster: the
	// accounts and settings are that cluster's, and the owner is signed in there.
	ClusterChanged bool `json:"cluster_changed" example:"false"`
}

// NamespaceOperationConflictResponse is returned when an operation lock already exists.
type NamespaceOperationConflictResponse struct {
	Error            string `json:"error" example:"Namespace 'prueba' already has an operation in progress"`
	CurrentOperation string `json:"current_operation,omitempty" example:"modify-network"`
	StartedAt        string `json:"started_at,omitempty" example:"2026-03-17T16:40:12Z"`
}

// ─── Namespace / simple requests ─────────────────────────────────────────────

// CreateNamespaceRequest is the body for POST /namespaces/. The name alone
// makes a namespace with nobody else in it and every option as it comes.
type CreateNamespaceRequest struct {
	Namespace string `json:"namespace" example:"prueba"`
	// Guests are the accounts let in from the start, each with its level.
	Guests map[string]string `json:"guests,omitempty" example:"bob:editor,carol:viewer"`
	// Configuration false turns configuring through KubeNDT off in it.
	Configuration *bool `json:"configuration,omitempty" example:"false"`
	// External says whether its nodes may link to the external network, for
	// an admin to send. Left out it is what KUBENDT_EXTERNAL_LINKS says.
	External *bool `json:"external,omitempty" example:"true"`
}

// ─── Auth ─────────────────────────────────────────────────────────────────────

// LoginRequest is the body for POST /auth/login. No username is the owner
// account, admin.
type LoginRequest struct {
	Username string `json:"username,omitempty" example:"alice"`
	Password string `json:"password" example:"admin123"`
}

// LoginResponse is returned on a successful login.
type LoginResponse struct {
	Authenticated       bool     `json:"authenticated" example:"true"`
	Identity            string   `json:"identity" example:"admin"`
	Username            string   `json:"username" example:"admin"`
	Role                string   `json:"role" example:"owner"`
	Roles               []string `json:"roles" example:"owner"`
	MustChangePassword  bool     `json:"must_change_password" example:"false"`
	CanCreateNamespaces bool     `json:"can_create_namespaces" example:"true"`
}

// AuthStatus is returned by GET /auth/me.
type AuthStatus struct {
	Enabled             bool     `json:"enabled" example:"true"`
	Authenticated       bool     `json:"authenticated" example:"true"`
	Identity            string   `json:"identity" example:"admin"`
	Username            string   `json:"username" example:"admin"`
	Role                string   `json:"role" example:"owner"`
	Roles               []string `json:"roles" example:"owner"`
	MustChangePassword  bool     `json:"must_change_password" example:"false"`
	CanCreateNamespaces bool     `json:"can_create_namespaces" example:"true"`
	// True while the backend waits for a cluster whose API has not answered
	// since it started: nobody can sign in until it does.
	ClusterWaiting bool `json:"cluster_waiting,omitempty" example:"false"`
	// How the account signs in: local with a password here, oidc with the provider.
	Source string `json:"source,omitempty" example:"local" enums:"local,oidc"`
	// The provider: the one the login page may offer, before signing in, or the one the account signed in with.
	SSO *AuthSSO `json:"sso,omitempty"`
}

// AuthSSO is the provider a sign-in may go through.
type AuthSSO struct {
	Name string `json:"name" example:"authentik"`
}

// ChangePasswordRequest is the body for PUT /auth/password.
type ChangePasswordRequest struct {
	CurrentPassword string `json:"current_password" example:"admin123"`
	NewPassword     string `json:"new_password" example:"a-longer-one"`
}

// UserDoc is an account as the API shows it, never its hash.
type UserDoc struct {
	Username            string `json:"username" example:"alice"`
	Role                string `json:"role" example:"user"`
	Disabled            bool   `json:"disabled" example:"false"`
	MustChangePassword  bool   `json:"must_change_password" example:"true"`
	CanCreateNamespaces bool   `json:"can_create_namespaces" example:"false"`
	QuotaNamespaces     int    `json:"quota_namespaces" example:"0"`
	QuotaPods           int    `json:"quota_pods" example:"0"`
	QuotaPodsPerNS      int    `json:"quota_pods_per_namespace" example:"0"`
	Source              string `json:"source" example:"local"`
	CreatedAt           int64  `json:"created_at" example:"1782905018"`
}

// UserListResponse is returned by GET /users.
type UserListResponse struct {
	Users []UserDoc `json:"users"`
	// SSO is there when sign-in with a provider is set up.
	SSO *UsersSSO `json:"sso,omitempty"`
}

// UsersSSO is the provider as the accounts' page needs it.
type UsersSSO struct {
	Name string `json:"name" example:"authentik"`
	// RolesFromProvider says the provider's groups decide who is an admin.
	RolesFromProvider bool `json:"roles_from_provider" example:"false"`
}

// CreateUserRequest is the body for POST /users. Without a password one is
// generated and returned once; the role is user when absent.
type CreateUserRequest struct {
	Username            string `json:"username" example:"alice"`
	Password            string `json:"password,omitempty" example:"first-one"`
	Role                string `json:"role,omitempty" example:"user"`
	CanCreateNamespaces bool   `json:"can_create_namespaces,omitempty" example:"false"`
	QuotaNamespaces     int    `json:"quota_namespaces,omitempty" example:"0"`
	QuotaPods           int    `json:"quota_pods,omitempty" example:"0"`
	QuotaPodsPerNS      int    `json:"quota_pods_per_namespace,omitempty" example:"0"`
	// oidc makes an account that signs in with the provider and has no password, a user while the provider's groups decide roles.
	Source string `json:"source,omitempty" example:"local" enums:"local,oidc"`
}

// UserResponse is returned by POST /users and PUT /users/{name}; the
// password only when it was generated.
type UserResponse struct {
	User     UserDoc `json:"user"`
	Password string  `json:"password,omitempty" example:"3f9c2a1b7d4e0f6a"`
}

// UserPatchRequest is the body for PUT /users/{name}; an absent field is
// left alone.
type UserPatchRequest struct {
	Role                *string `json:"role,omitempty" example:"admin"`
	Disabled            *bool   `json:"disabled,omitempty" example:"true"`
	CanCreateNamespaces *bool   `json:"can_create_namespaces,omitempty" example:"true"`
	QuotaNamespaces     *int    `json:"quota_namespaces,omitempty" example:"3"`
	QuotaPods           *int    `json:"quota_pods,omitempty" example:"40"`
	QuotaPodsPerNS      *int    `json:"quota_pods_per_namespace,omitempty" example:"20"`
	// local or oidc: moves the account between a password here and the provider. Its password, its sessions and its API tokens go.
	Source *string `json:"source,omitempty" example:"oidc" enums:"local,oidc"`
}

// QuotaDoc is the limits an account is under, zero for none.
type QuotaDoc struct {
	Namespaces       int `json:"namespaces" example:"3"`
	Pods             int `json:"pods" example:"40"`
	PodsPerNamespace int `json:"pods_per_namespace" example:"20"`
}

// QuotaUsageDoc is what an account owns today.
type QuotaUsageDoc struct {
	Namespaces int `json:"namespaces" example:"1"`
	Pods       int `json:"pods" example:"9"`
}

// QuotaResponse is returned by GET /auth/quota.
type QuotaResponse struct {
	Username string        `json:"username" example:"alice"`
	Quota    QuotaDoc      `json:"quota"`
	Usage    QuotaUsageDoc `json:"usage"`
}

// DeleteUserResponse is returned by DELETE /users/{name}.
type DeleteUserResponse struct {
	Message           string `json:"message" example:"user deleted"`
	NamespacesOwned   int    `json:"namespaces_owned" example:"2"`
	NamespacesGuestOf int    `json:"namespaces_guest_of" example:"1"`
	ReassignedTo      string `json:"reassigned_to" example:"alice"`
}

// NamespaceAccessDoc is who may do what in a namespace.
type NamespaceAccessDoc struct {
	Namespace string            `json:"namespace" example:"lab"`
	Owner     string            `json:"owner" example:"alice"`
	Guests    map[string]string `json:"guests" example:"bob:editor,carol:viewer"`
	// External says whether its nodes may link to the external network.
	External bool `json:"external" example:"true"`
	// Configuration says whether its nodes are configured through KubeNDT.
	Configuration bool `json:"configuration" example:"true"`
	// Registries names the private registries it may use.
	Registries []string `json:"registries" example:"lab-images"`
}

// NamespaceConfigurationRequest is the body for PUT /namespaces/configuration/{namespace}.
type NamespaceConfigurationRequest struct {
	Configuration *bool `json:"configuration" example:"false"`
}

// NamespaceConfigurationResponse is what it is left at.
type NamespaceConfigurationResponse struct {
	Namespace     string `json:"namespace" example:"lab"`
	Configuration bool   `json:"configuration" example:"false"`
}

// NamespaceExternalRequest is the body for PUT /namespaces/external/{namespace}.
type NamespaceExternalRequest struct {
	External *bool `json:"external" example:"false"`
}

// NamespaceExternalResponse is what it is left at.
type NamespaceExternalResponse struct {
	Namespace string `json:"namespace" example:"lab"`
	External  bool   `json:"external" example:"false"`
}

// NamespaceAccessRequest is the body for PUT /namespaces/access/{namespace}.
type NamespaceAccessRequest struct {
	Owner  string            `json:"owner" example:"alice"`
	Guests map[string]string `json:"guests" example:"bob:editor,carol:viewer"`
}

// AccountNamespaceDoc is a namespace an account is in, as owner or guest.
type AccountNamespaceDoc struct {
	Namespace string `json:"namespace" example:"lab"`
	Owner     string `json:"owner" example:"alice"`
	Level     string `json:"level" example:"editor"`
}

// UserNamespacesResponse is returned by GET /users/{name}/namespaces.
type UserNamespacesResponse struct {
	Username   string                `json:"username" example:"bob"`
	Namespaces []AccountNamespaceDoc `json:"namespaces"`
}

// ResetPasswordRequest is the body for POST /users/{name}/password; empty
// means a generated one.
type ResetPasswordRequest struct {
	Password string `json:"password,omitempty" example:"a-new-one"`
}

// ResetPasswordResponse returns the generated password once, when there was one.
type ResetPasswordResponse struct {
	Message  string `json:"message" example:"password reset"`
	Password string `json:"password,omitempty" example:"3f9c2a1b7d4e0f6a"`
}

// CreateTokenRequest is the body for POST /auth/tokens.
type CreateTokenRequest struct {
	Name string `json:"name" example:"ci-pipeline"`
	// Days until the token expires; 0 or omitted means it never expires.
	ExpiresInDays int `json:"expires_in_days,omitempty" example:"30"`
}

// CreateTokenResponse returns the freshly minted token (shown only once).
type CreateTokenResponse struct {
	Name  string `json:"name" example:"ci-pipeline"`
	Token string `json:"token" example:"kdt_9f3a...."`
}

// APIToken is the metadata of an API token (never its secret).
type APIToken struct {
	ID         int64  `json:"id" example:"1795166265369580"`
	Name       string `json:"name" example:"ci-pipeline"`
	User       string `json:"user" example:"admin"`
	CreatedAt  int64  `json:"created_at" example:"1782905018"`
	LastUsedAt int64  `json:"last_used_at,omitempty" example:"1782905090"`
	ExpiresAt  int64  `json:"expires_at,omitempty" example:"0"`
}

// APITokenList is returned by GET /auth/tokens.
type APITokenList struct {
	Tokens []APIToken `json:"tokens"`
}

// ─── Trace (traceroute / metrics) ────────────────────────────────────────────

// TraceMetricsDoc holds one hop's mtr stats, metrics mode only. Times in
// milliseconds, loss in percent.
type TraceMetricsDoc struct {
	Loss  float64 `json:"loss" example:"0"`
	Avg   float64 `json:"avg" example:"1.45"`
	Best  float64 `json:"best" example:"1.2"`
	Worst float64 `json:"worst" example:"2.05"`
	Last  float64 `json:"last" example:"1.4"`
	StDev float64 `json:"stdev" example:"0.32"`
	Gmean float64 `json:"gmean" example:"1.42"`
	Sent  int     `json:"sent" example:"5"`
}

// TraceHopDoc is one hop of a trace/metrics report, resolved to a topology node.
type TraceHopDoc struct {
	TTL   int     `json:"ttl" example:"1"`
	IP    string  `json:"ip,omitempty" example:"192.168.10.1"`
	RTT   float64 `json:"rtt,omitempty" example:"1.4"`
	Node  string  `json:"node,omitempty" example:"upf-0"`
	Iface string  `json:"iface,omitempty" example:"ogstun"`
	// Kind is "l3" for a resolved node, "external" for a real IP outside the
	// topology, or "timeout" for no reply.
	Kind string `json:"kind" example:"l3"`
	// Unreachable holds the ICMP flag ("!N", "!H") when a router dropped the
	// probe, empty otherwise.
	Unreachable string   `json:"unreachable,omitempty" example:"!N"`
	Path        []string `json:"path,omitempty" example:"ue-0,upf-0"`
	// Legs are the cables of the path, one per step, none for a tunnel.
	Legs []TraceLegDoc `json:"legs,omitempty"`
	// Segment is "link" for a topology path (maybe through switches) or "tunnel"
	// for an overlay jump like GTP-U.
	Segment string           `json:"segment,omitempty" example:"tunnel"`
	Metrics *TraceMetricsDoc `json:"metrics,omitempty"`
}

// TraceLegDoc is one cable of a hop's path, with the interface at each end.
// Estimated says no hop answered for it: it ends on a router that stayed
// silent, or other cables join the same two nodes and nothing told which.
type TraceLegDoc struct {
	From      string `json:"from" example:"r2-0"`
	To        string `json:"to" example:"upf-0"`
	FromIface string `json:"fromIface,omitempty" example:"eth2"`
	ToIface   string `json:"toIface,omitempty" example:"eth1"`
	Estimated bool   `json:"estimated,omitempty" example:"true"`
}

// TraceReportResponse is returned by GET /trace/run/:namespace/:podName.
type TraceReportResponse struct {
	Source      string        `json:"source" example:"ue-0"`
	Destination string        `json:"destination" example:"8.8.8.8"`
	Method      string        `json:"method" example:"icmp"`
	Mode        string        `json:"mode" example:"trace"`
	Cycles      int           `json:"cycles,omitempty" example:"5"`
	Outcome     string        `json:"outcome" example:"delivered"`
	StartedAt   string        `json:"startedAt" example:"2026-07-15T14:30:00Z"`
	FinishedAt  string        `json:"finishedAt" example:"2026-07-15T14:30:05Z"`
	Hops        []TraceHopDoc `json:"hops"`
}

// InspectionColumn is one field of an inspection row.
type InspectionColumn struct {
	Name        string `json:"name" example:"distance"`
	Label       string `json:"label" example:"AD"`
	Description string `json:"description,omitempty" example:"Administrative distance"`
}

// InspectionInfo describes one inspection a driver offers.
type InspectionInfo struct {
	ID         string             `json:"id" example:"ospf_neighbors"`
	Label      string             `json:"label" example:"OSPF neighbors"`
	Capability string             `json:"capability" example:"OSPFCapable"`
	Columns    []InspectionColumn `json:"columns"`
}

// PodInspectionsResponse lists the inspections a pod's driver offers.
type PodInspectionsResponse struct {
	Inspections []InspectionInfo `json:"inspections"`
}

// PodInspectionResponse is one inspection read live from a pod.
type PodInspectionResponse struct {
	What       string              `json:"what" example:"ospf_neighbors"`
	Label      string              `json:"label" example:"OSPF neighbors"`
	Capability string              `json:"capability" example:"OSPFCapable"`
	Columns    []InspectionColumn  `json:"columns"`
	Rows       []map[string]string `json:"rows"`
	// Note says why the rows are empty when the node cannot answer, the
	// daemon behind the read not running for instance.
	Note string `json:"note,omitempty" example:"bgpd is not running on this node"`
}

// StateObjectDoc is one row of the state browser.
type StateObjectDoc struct {
	Kind            string            `json:"kind" example:"ConfigMap"`
	Name            string            `json:"name" example:"kubendt-internal-history-r1-0"`
	Namespace       string            `json:"namespace,omitempty" example:"lab"`
	Role            string            `json:"role" example:"history"`
	Node            string            `json:"node,omitempty" example:"r1"`
	Detail          string            `json:"detail,omitempty" example:"r1-0, 3 operations"`
	Size            int               `json:"size" example:"1240"`
	CreatedAt       string            `json:"created_at,omitempty" example:"2026-11-20T07:30:00Z"`
	ResourceVersion string            `json:"resource_version" example:"184512"`
	Labels          map[string]string `json:"labels,omitempty"`
	// Why the object is left over and may be deleted, absent for one that belongs.
	Orphan string `json:"orphan,omitempty" example:"no node of the lab has the pod r3-0"`
}

// NamespaceStateDoc is a namespace of the state browser with its objects.
type NamespaceStateDoc struct {
	Name    string           `json:"name" example:"lab"`
	Role    string           `json:"role" example:"lab"`
	Objects []StateObjectDoc `json:"objects"`
}

// ClusterStateResponseDoc is returned by GET /state.
type ClusterStateResponseDoc struct {
	Namespaces []NamespaceStateDoc `json:"namespaces"`
}

// NamespaceStateResponseDoc is returned by GET /state/:namespace.
type NamespaceStateResponseDoc struct {
	Namespace string           `json:"namespace" example:"lab"`
	Role      string           `json:"role" example:"lab"`
	Objects   []StateObjectDoc `json:"objects"`
}

// StateObjectResponseDoc is returned by GET /state/:namespace/:kind/:name.
type StateObjectResponseDoc struct {
	Namespace string                 `json:"namespace" example:"lab"`
	Kind      string                 `json:"kind" example:"configmap"`
	Name      string                 `json:"name" example:"kubendt-internal-layout"`
	Object    map[string]interface{} `json:"object"`
	YAML      string                 `json:"yaml" example:"apiVersion: v1\nkind: ConfigMap\n..."`
}

// StateOrphanDeletedDoc is returned by DELETE /state/:namespace/:kind/:name.
type StateOrphanDeletedDoc struct {
	Deleted StateObjectDoc `json:"deleted"`
}

// SettingDoc is one setting the portal may change.
type SettingDoc struct {
	Key     string   `json:"key" example:"KUBENDT_LINK_MTU"`
	Group   string   `json:"group" example:"labs" enums:"passwords,signin,quotas,resources,labs,backend"`
	Label   string   `json:"label" example:"Link MTU"`
	Hint    string   `json:"hint,omitempty" example:"Every link of a lab deployed from now on."`
	Unit    string   `json:"unit,omitempty" example:"bytes"`
	Default string   `json:"default" example:"1450"`
	Options []string `json:"options,omitempty"`
	// Env is the environment's value, Saved the portal's when there is one.
	Env    string  `json:"env" example:""`
	Saved  *string `json:"saved" example:"1400"`
	Value  string  `json:"value" example:"1400"`
	Source string  `json:"source" example:"saved" enums:"saved,environment,default"`
	// A secret lists no value from anywhere, only whether it has one.
	Secret bool `json:"secret,omitempty" example:"false"`
	Set    bool `json:"set,omitempty" example:"false"`
	// Text says the value is free text and not a number.
	Text bool `json:"text,omitempty" example:"false"`
}

// SettingsResponse is returned by GET and PUT /settings.
type SettingsResponse struct {
	Settings []SettingDoc `json:"settings"`
	// Editable says whether the asking account may save, the owner alone.
	Editable bool `json:"editable" example:"true"`
}

// SaveSettingsRequest is the body of PUT /settings: a value saves it, null
// drops it so the environment rules again.
type SaveSettingsRequest struct {
	Values map[string]*string `json:"values" swaggertype:"object,string" example:"KUBENDT_LINK_MTU:1400"`
}

// LinkKindDoc is one kind a link may have.
type LinkKindDoc struct {
	Name  string `json:"name" example:"fastethernet"`
	Label string `json:"label" example:"FastEthernet"`
	// The speed in kbit/s, 0 for a kind without one (radio, wifi).
	RateKbit int `json:"rateKbit" example:"100000"`
	// The same in tc units, absent without one.
	Rate string `json:"rate,omitempty" example:"100000kbit"`
	// How the graph draws it: solid, serial, wireless or wifi.
	Stroke string `json:"stroke" example:"solid"`
}

// LinkKindsResponse is the answer of GET /network/link-kinds.
// NodeIconDoc is one drawing of the catalogue.
type NodeIconDoc struct {
	Name  string `json:"name" example:"desktop"`
	Label string `json:"label" example:"Desktop PC"`
}

// NodeIconsResponse is returned by GET /network/node-icons.
type NodeIconsResponse struct {
	Icons []NodeIconDoc `json:"icons"`
	// The icon of a node that names none, by its type.
	ByType map[string]string `json:"by_type" example:"host:server,router:router,switch:switch"`
}

// NodeIconRequest is the body of PUT /network/node-icon: one of the names of
// GET /network/node-icons, or empty for the icon of the node's type.
type NodeIconRequest struct {
	Icon string `json:"icon" example:"firewall"`
}

type LinkKindsResponse struct {
	Kinds []LinkKindDoc `json:"kinds"`
	// Whether this cluster takes a kind on a link.
	Supported bool `json:"supported" example:"false"`
}
