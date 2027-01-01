package main

// KubeNDT API, Swagger annotation stubs.
// These stub functions exist solely to carry swaggo annotations;
// they are never called at runtime.

import "kubendt/types"

// @title           KubeNDT API
// @version         1.0
// @description     REST API for KubeNDT.
// @BasePath        /

// ─── System ──────────────────────────────────────────────────────────────────

// swaggerHealthz godoc
//
//	@Summary      Liveness check
//	@Description  Returns basic service/process health and build metadata.
//	@Tags         system
//	@Produce      json
//	@Success      200  {object}  types.HealthResponse
//	@Router       /healthz [get]
func swaggerHealthz() {}

// swaggerReadyz godoc
//
//	@Summary      Readiness check
//	@Description  Returns readiness state for backend dependencies such as database and Kubernetes clients. checks.kubernetes is ok, no_kubeconfig (503) or unreachable: a cluster whose API does not answer leaves the status at 200 with state degraded, so the backend keeps serving the UI that says so.
//	@Tags         system
//	@Produce      json
//	@Success      200  {object}  types.ReadinessResponse
//	@Failure      503  {object}  types.ReadinessResponse
//	@Router       /readyz [get]
func swaggerReadyz() {}

// swaggerVersion godoc
//
//	@Summary      Service version
//	@Description  Returns service name and build metadata.
//	@Tags         system
//	@Produce      json
//	@Success      200  {object}  types.VersionResponse
//	@Router       /version [get]
func swaggerVersion() {}

// ─── Namespaces ──────────────────────────────────────────────────────────────

// swaggerListNamespaces godoc
//
//	@Summary      List namespaces
//	@Description  Returns the namespaces labelled kubendt/enabled=true that the account may see, each with its owner, guests, the account's level and the size of its lab.
//	@Tags         namespaces
//	@Produce      json
//	@Success      200  {object}  types.NamespacesListResponse
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /namespaces/ [get]
func swaggerListNamespaces() {}

// swaggerCreateNamespace godoc
//
//	@Summary      Create namespace
//	@Description  Creates a new Kubernetes namespace and labels it for KubeNDT, owned by the account that asks. It may name the guests it starts with, as `PUT /namespaces/access` takes them, and its options: `configuration` false turns configuring through KubeNDT off, and `external`, which only an admin may send, sets its external network.
//	@Tags         namespaces
//	@Accept       json
//	@Produce      json
//	@Param        body  body      types.CreateNamespaceRequest  true  "Namespace to create"
//	@Success      200   {object}  types.MessageResponse
//	@Failure      400   {object}  types.ErrorResponse
//	@Failure      403   {object}  types.ErrorResponse  "Over the account's quota, or `external` sent by an account that is no admin"
//	@Failure      409   {object}  types.ErrorResponse  "Namespace name already exists (empty or with resources)"
//	@Failure      500   {object}  types.ErrorResponse
//	@Router       /namespaces/ [post]
func swaggerCreateNamespace() {}

// swaggerDeleteNamespace godoc
//
//	@Summary      Delete namespace
//	@Description  Deletes a KubeNDT namespace and all resources inside it.
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.MessageResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /namespaces/{namespace} [delete]
func swaggerDeleteNamespace() {}

// swaggerGetInterfacesInNamespace godoc
//
//	@Summary      Get interfaces for all pods in a namespace
//	@Description  Returns IP, MAC, and NAT configuration for every pod in the namespace.
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  map[string]types.PodInterfaceInfo
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /namespaces/ips/{namespace} [get]
func swaggerGetInterfacesInNamespace() {}

// swaggerGetNamespaceSummary godoc
//
//	@Summary      Get namespace summary
//	@Description  Returns an aggregated operational summary of the namespace: topology status, node/pod counts, type and driver distribution, persisted operation stats, and active namespace lock (if any).
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.NamespaceSummaryResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /namespaces/summary/{namespace} [get]
func swaggerGetNamespaceSummary() {}

// swaggerGetNamespaceOperation godoc
//
//	@Summary      Get in-progress operation
//	@Description  Returns the active operation lock (deploy/modify/clear) of the namespace and who is editing the lab, each null when there is none. Polled by the UI to reflect a running operation after a reload or navigation.
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.NamespaceOperationResponse
//	@Router       /namespaces/operation/{namespace} [get]
func swaggerGetNamespaceOperation() {}

// swaggerOpenEdit godoc
//
//	@Summary      Start editing the lab
//	@Description  While an edit is in course, what others send to change the lab is refused with 409 and the code BEING_EDITED: deploy, modify, configure, clear, restart, traffic control, exposed ports, files, layout, history and the deletion of the namespace. Reading, shells, captures, traces and throughput tests go on. The answer's id goes in the X-Kubendt-Edit header of the edit's own requests. An edit that is not kept for three minutes is over.
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.EditOpenedResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.BeingEditedResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /namespaces/edit/{namespace} [post]
func swaggerOpenEdit() {}

// swaggerKeepEdit godoc
//
//	@Summary      Keep an edit going
//	@Description  Gives the edit three more minutes. An edit that is over, because it lapsed or someone ended it, returns 409 with the code EDIT_LOST, as any request that carries its id does.
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace       path      string  true  "Namespace name"
//	@Param        X-Kubendt-Edit  header    string  true  "Id of the edit"
//	@Success      200             {object}  types.EditKeptResponse
//	@Failure      400             {object}  types.ErrorResponse
//	@Failure      403             {object}  types.ErrorResponse
//	@Failure      409             {object}  types.BeingEditedResponse
//	@Failure      500             {object}  types.ErrorResponse
//	@Router       /namespaces/edit/{namespace} [put]
func swaggerKeepEdit() {}

// swaggerEndEdit godoc
//
//	@Summary      End an edit
//	@Description  With the X-Kubendt-Edit header, ends that edit and no other. Without it, ends whichever is in course, for who opened it, the namespace's owner or an admin.
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace       path      string  true   "Namespace name"
//	@Param        X-Kubendt-Edit  header    string  false  "Id of the edit"
//	@Success      200             {object}  types.EditEndedResponse
//	@Failure      403             {object}  types.ErrorResponse
//	@Failure      500             {object}  types.ErrorResponse
//	@Router       /namespaces/edit/{namespace} [delete]
func swaggerEndEdit() {}

// ─── Pods ─────────────────────────────────────────────────────────────────────

// swaggerListPods godoc
//
//	@Summary      List pods
//	@Description  Lists all KubeNDT-managed pods (StatefulSets) in a namespace.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.PodsListResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/{namespace} [get]
func swaggerListPods() {}

// swaggerExposePodPort godoc
//
//	@Summary      Open a port of a pod on the workers
//	@Description  Makes a NodePort Service for one port of the pod, on a port the cluster picks, so a browser or a client outside the cluster reaches it at any worker's address. The port has no login: KUBENDT_EXPOSE_PORTS says who may open one (admins by default, `EXPOSE_REFUSED` otherwise) and KUBENDT_QUOTA_EXPOSED_PORTS how many a namespace may hold (`QUOTA_EXCEEDED`). Opening a port that is already open answers it again.
//	@Tags         pods
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string            true  "Namespace name"
//	@Param        podName    path      string            true  "Pod name"
//	@Param        request    body      types.ExposeSpec  true  "Port and protocol"
//	@Success      200        {object}  types.ExposedPort
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/expose/{namespace}/{podName} [post]
func swaggerExposePodPort() {}

// swaggerUnexposePodPort godoc
//
//	@Summary      Close a port of a pod opened on the workers
//	@Description  Deletes the Service that opened the port. A port that is not open is no error.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true   "Namespace name"
//	@Param        podName    path      string  true   "Pod name"
//	@Param        port       path      int     true   "The pod's port"
//	@Param        protocol   query     string  false  "tcp (default) or udp"
//	@Success      200        {object}  types.MessageResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/expose/{namespace}/{podName}/{port} [delete]
func swaggerUnexposePodPort() {}

// swaggerRestartPod godoc
//
//	@Summary      Restart pod
//	@Description  Restarts a pod by deleting it (the StatefulSet controller recreates it),
//	@Description  waits for it to reach Running state, then replays all persisted driver
//	@Description  operations from its history. The response includes a took_time breakdown
//	@Description  separating pod_restart (time until Running) from replay (re-execution of
//	@Description  persisted actions). A pod is restarted by one request at a time: a second
//	@Description  one on the same pod answers 409 until the first ends.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        podName    path      string  true  "Pod name"
//	@Success      200        {object}  types.RestartPodResponseDoc
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.NamespaceOperationConflictResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/restart/{namespace}/{podName} [patch]
func swaggerRestartPod() {}

// swaggerGetInterfacesFromPod godoc
//
//	@Summary      Get interfaces from a pod
//	@Description  Returns interface list (name, MAC, IPv4) for a single pod. By
//	@Description  default the result is scoped to the interfaces declared in the
//	@Description  pod's topology (its link endpoints), excluding the reserved CNI
//	@Description  management interface, loopback and kernel pseudo-interfaces. Use
//	@Description  scope=all for the full set including the management interface.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true   "Namespace name"
//	@Param        podName    path      string  true   "Pod name"
//	@Param        intf       query     string  false  "Return only this interface"
//	@Param        scope      query     string  false  "Interface scope: topology (default) or all"  Enums(topology, all)
//	@Success      200        {object}  types.PodInterfacesResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/ips/{namespace}/{podName} [get]
func swaggerGetInterfacesFromPod() {}

// swaggerShowQdisc godoc
//
//	@Summary      Show Qdisc (TC) info
//	@Description  Returns the traffic control state of a pod interface, read with `tc -j qdisc show` and normalized (times in ms, percentages, rates in kbit/mbit, sizes in bytes). `shaped` is false on the kernel default qdisc.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        podName    path      string  true  "Pod name"
//	@Param        interface  path      string  true  "Interface name (e.g. eth1)"
//	@Success      200        {object}  types.QdiscResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/tc/{namespace}/{podName}/{interface} [get]
func swaggerShowQdisc() {}

// swaggerShowPodQdiscs godoc
//
//	@Summary      Show Qdisc (TC) info for every interface
//	@Description  Returns the traffic control state of every interface of a pod (loopback and kernel pseudo-interfaces excluded), read with one exec. Each entry has the same shape as the single-interface endpoint.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        podName    path      string  true  "Pod name"
//	@Success      200        {object}  types.PodQdiscsResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/tc/{namespace}/{podName} [get]
func swaggerShowPodQdiscs() {}

// swaggerGetPodMetrics godoc
//
//	@Summary      Get pod CPU/RAM metrics
//	@Description  Returns real-time CPU (millicores) and memory (bytes/MiB) usage for a single pod via the Kubernetes metrics-server API. Returns HTTP 503 with {"available": false} when metrics-server is not installed or not yet ready.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        podName    path      string  true  "Pod name"
//	@Success      200        {object}  types.PodMetricsResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      503        {object}  types.PodMetricsUnavailableResponse
//	@Router       /pods/metrics/{namespace}/{podName} [get]
func swaggerGetPodMetrics() {}

// swaggerGetNamespaceMetrics godoc
//
//	@Summary      Get namespace CPU/RAM metrics
//	@Description  Returns real-time CPU (millicores) and memory (bytes/MiB) usage for every pod in a namespace, both per-pod and aggregated over the namespace, via the Kubernetes metrics-server API. Returns HTTP 503 with {"available": false} when metrics-server is not installed or not yet ready.
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.NamespaceMetricsResponse
//	@Failure      503        {object}  types.PodMetricsUnavailableResponse
//	@Router       /namespaces/metrics/{namespace} [get]
func swaggerGetNamespaceMetrics() {}

// ─── Network ──────────────────────────────────────────────────────────────────

// swaggerDeployNetwork godoc
//
//	@Summary      Deploy network topology
//	@Description  Deploys a full network topology (nodes + links) into a namespace. In links, use the reserved name "external" for either node or peerNode to create a host uplink (external network connection), refused with the code `EXTERNAL_REFUSED` where an admin turned it off. Both ends of a link cannot be "external" simultaneously. An optional layout (positions and annotations, what the export writes) is applied once the pods are up: what it brings replaces that part of the namespace's layout, what it leaves out stays. An optional placement, pack or spread, prefers one worker for the whole namespace or a different one per pod; it is kept on the namespace, a later modify follows it and get-network returns it.
//	@Tags         network
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string                true   "Namespace name"
//	@Param        force      query     bool                  false  "Deploy even if the Meshnet CNI is not detected. Without it a missing Meshnet returns 412 and nothing is deployed."
//	@Param        body       body      types.DeployRequest   true   "Topology definition, with an optional layout"
//	@Success      200        {object}  types.DeployNetworkResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.NamespaceOperationConflictResponse
//	@Failure      412        {object}  types.MeshnetGateResponse
//	@Failure      500        {object}  types.DeployFailedResponse  "rolledBack says the namespace was left clean, pod_logs why a pod did not hold up"
//	@Router       /network/deploy-network/{namespace} [post]
func swaggerDeployNetwork() {}

// swaggerClearTopology godoc
//
//	@Summary      Clear namespace topology
//	@Description  Deletes all topology resources in a namespace without deleting the namespace itself. The graph's layout and the namespace files stay unless asked.
//	@Tags         network
//	@Produce      json
//	@Param        namespace        path   string  true   "Namespace name"
//	@Param        deletePositions  query  bool    false  "Also delete the graph's layout, positions and annotations."
//	@Param        deleteFiles      query  bool    false  "Also delete the namespace files (file manager)."
//	@Success      200        {object}  types.ClearTopologyResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.NamespaceOperationConflictResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/clear-topology/{namespace} [delete]
func swaggerClearTopology() {}

// swaggerModifyNetwork godoc
//
//	@Summary      Modify network topology
//	@Description  Adds or removes nodes, links and graph annotations in an existing topology, changes nodes and links in place (update) and places nodes with positions merged per pod. Any change (add, delete, update or scale) returns 412 when the Meshnet CNI is not detected, since it restarts or creates pods that need rewiring. Bypass with force=true. Only clearing a topology is exempt.
//	@Tags         network
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string                true   "Namespace name"
//	@Param        force      query     bool                  false  "Apply the change even if the Meshnet CNI is not detected."
//	@Param        body       body      types.NetworkModifyRequestDoc   true  "What to add, delete, update and scale"
//	@Success      200        {object}  types.ModifyNetworkResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.NamespaceOperationConflictResponse
//	@Failure      412        {object}  types.MeshnetGateResponse
//	@Failure      500        {object}  types.ModifyFailedResponse
//	@Router       /network/modify-network/{namespace} [post]
func swaggerModifyNetwork() {}

// swaggerDiffNetwork godoc
//
//	@Summary      Compare the lab with a topology
//	@Description  Takes a topology as the deploy does and answers the modify request that turns the lab into it, with what that request does to each pod. Nothing is changed. A topology the modify would refuse is refused with the same error, and a namespace with an operation in progress returns 409. The graph's layout is compared only when the topology carries one. On a namespace with no topology it is checked as a deploy would and answered with deploy set.
//	@Tags         network
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string               true  "Namespace name"
//	@Param        body       body      types.DeployRequest  true  "The topology wanted"
//	@Success      200        {object}  types.DiffNetworkResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.NamespaceOperationConflictResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/diff-network/{namespace} [post]
func swaggerDiffNetwork() {}

// swaggerUndoConf godoc
//
//	@Summary      Plan the removal of applied configuration
//	@Description  Takes rows of the namespace's histories, each by its pod and id, and answers how they are taken away from their nodes. `configure` is the request for `POST /network/configure` with the action that undoes each row, a pod's last row first. A row that the undo of another asked row takes has no action of its own and says `with` that row. A row nothing undoes, as a MAC or a custom command, is in `forget` and its pod in `restart`: deleted from the history with `DELETE /drivers/history/namespace/{namespace}/pod/{podName}/{id}` and the pod restarted, its replay puts back all but that row. A row sent with `restart` goes that way though an action undoes it, for an undo the node refuses. `takes` is what leaves without being asked, as the interfaces of a routing process. Nothing is run or changed. In a namespace with configuring turned off it answers 403 with the code `CONFIGURATION_OFF`.
//	@Tags         network
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string                    true  "Namespace name"
//	@Param        body       body      types.UndoConfRequestDoc  true  "The rows to take away"
//	@Success      200        {object}  types.UndoConfResponseDoc
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Router       /network/undo-conf/{namespace} [post]
func swaggerUndoConf() {}

// swaggerGetLinks godoc
//
//	@Summary      Get link realization
//	@Description  Lists every link in the namespace as it exists on the cluster, with the worker behind each endpoint and how Meshnet realized it: veth when both pods share a worker, vxlan across workers, external for host uplinks, pending while an endpoint is not scheduled yet.
//	@Tags         network
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.LinksStatusResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/links/{namespace} [get]
func swaggerGetLinks() {}

// swaggerGetLinkKinds godoc
//
//	@Summary      List link kinds
//	@Description  The kinds a link may have (`links[].kind` of a topology): what the cable is, the speed it gives the link in both directions under whatever shaping its ends carry, and how the graph draws it. `supported` says whether this cluster takes them, which needs KubeNDT Meshnet with a CRD whose link ends take a speed of their own; elsewhere a deploy or a modify that names a kind answers 400 with reason `LINK_KIND_UNSUPPORTED`.
//	@Tags         network
//	@Produce      json
//	@Success      200  {object}  types.LinkKindsResponse
//	@Router       /network/link-kinds [get]
func swaggerGetLinkKinds() {}

// swaggerGetNodeIcons godoc
//
//	@Summary      List node icons
//	@Description  The drawings a node may name in `nodes[].icon` of a topology, and the one each node type is drawn with when it names none. A deploy or a modify that names another answers 400.
//	@Tags         network
//	@Produce      json
//	@Success      200  {object}  types.NodeIconsResponse
//	@Router       /network/node-icons [get]
func swaggerGetNodeIcons() {}

// swaggerPutNodeIcon godoc
//
//	@Summary      Change a node's icon
//	@Description  Gives a node of a running lab another icon, one of `GET /network/node-icons`, or its type's again with an empty one. Every replica of the node takes it and no pod is recreated.
//	@Tags         network
//	@Accept       json
//	@Param        namespace  path      string                 true  "Namespace name"
//	@Param        node       path      string                 true  "Node name, as in the topology"
//	@Param        body       body      types.NodeIconRequest  true  "The icon"
//	@Success      204        "No Content"
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/node-icon/{namespace}/{node} [put]
func swaggerPutNodeIcon() {}

// swaggerGetNetwork godoc
//
//	@Summary      Get network topology
//	@Description  Returns the current network topology deployed in a namespace, as a file the deploy takes back. A node carries what its topology gave, not what its driver filled in (the start command, the readiness probe, the devices, the privileges).
//	@Tags         network
//	@Produce      json
//	@Param        namespace  path      string  true   "Namespace name"
//	@Param        layout     query     bool    false  "Include the graph's layout (positions and annotations) so the file replicates the scenario with its picture."
//	@Success      200        {object}  types.NetworkTopologyResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/get-network/{namespace} [get]
func swaggerGetNetwork() {}

// swaggerSaveNodePositions godoc
//
//	@Summary      Save node positions
//	@Description  Persists visual positions of nodes in the topology graph.
//	@Tags         network
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string                    true  "Namespace name"
//	@Param        body       body      map[string]types.NodePosition  true  "Node name to {x, y}, the map itself as the body"
//	@Success      204        "No Content"
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/positions/{namespace} [post]
func swaggerSaveNodePositions() {}

// swaggerGetLayout godoc
//
//	@Summary      Get the graph layout
//	@Description  The namespace's node positions and annotations, one document kept in the namespace as the ConfigMap kubendt-internal-layout.
//	@Tags         network
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.Layout
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/layout/{namespace} [get]
func swaggerGetLayout() {}

// swaggerPutLayout godoc
//
//	@Summary      Save the graph layout
//	@Description  Replaces the namespace's node positions and annotations with the document given.
//	@Tags         network
//	@Accept       json
//	@Param        namespace  path      string        true  "Namespace name"
//	@Param        body       body      types.Layout  true  "The whole layout"
//	@Success      204        "No Content"
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/layout/{namespace} [put]
func swaggerPutLayout() {}

// swaggerGetNodePositions godoc
//
//	@Summary      Get node positions
//	@Description  Returns the saved visual positions for nodes in a namespace.
//	@Tags         network
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  map[string]types.NodePosition  "Node name to {x, y}, the map itself"
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/positions/{namespace} [get]
func swaggerGetNodePositions() {}

// swaggerConfigureNetwork godoc
//
//	@Summary      Configure network (drivers)
//	@Description  Applies driver-based configuration actions (routes, bridges, NAT, TC, etc.) to pods concurrently. A `links` section shapes links by one end: the peer comes from the topology, `symmetric` repeats the shaping on the peer's interface, `reverse` puts a different one there, `remove` clears both ends. Each entry expands to add_qdisc or del_qdisc actions on the two interfaces. Each action can include options: {"persist_history": false, "capture_output": true}. The response includes a sequential_equivalent time (sum of per-pod durations) and a speedup factor vs the concurrent wall time. In a namespace with configuring turned off, a request with any action but `link_up`, `link_down`, `add_qdisc` and `del_qdisc` answers 403 with the code `CONFIGURATION_OFF` and nothing of it is applied.
//	@Tags         network
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string                         true  "Namespace name"
//	@Param        body       body      types.ConfigureNetworkRequest  true  "Configuration request"
//	@Success      200        {object}  types.ConfigureNetworkResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      403        {object}  types.ErrorResponse  "Configuring is turned off in the namespace"
//	@Failure      409        {object}  types.NamespaceOperationConflictResponse  "A target pod is being restarted or recovered"
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/configure/{namespace} [post]
func swaggerConfigureNetwork() {}

// ─── Files ────────────────────────────────────────────────────────────────────

// swaggerListFiles godoc
//
//	@Summary      List files
//	@Description  Lists files and directories in the namespace's file storage.
//	@Tags         files
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        path       query     string  false "Sub-path to list (default: root)"
//	@Success      200        {object}  types.FilesListResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /files/{namespace} [get]
func swaggerListFiles() {}

// swaggerGetFileContent godoc
//
//	@Summary      Get file content
//	@Description  Returns the raw content of a file stored for the namespace.
//	@Tags         files
//	@Produce      plain
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        filename   path      string  true  "File path (relative to namespace root)"
//	@Success      200        {string}  string  "File content"
//	@Failure      403        {object}  types.ErrorResponse  "A sensitive file, for an account that may only view the lab (SENSITIVE_FILE)"
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /files/{namespace}/{filename} [get]
func swaggerGetFileContent() {}

// swaggerUploadFile godoc
//
//	@Summary      Upload file
//	@Description  Uploads a file to the namespace's file storage (multipart/form-data).
//	@Tags         files
//	@Accept       multipart/form-data
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        file       formData  file    true  "File to upload"
//	@Param        path       formData  string  false "Target sub-path"
//	@Success      200        {object}  types.MessageResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.ErrorResponse  "The name is another file's in the cluster (FILE_NAME_TAKEN)"
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /files/{namespace}/ [post]
func swaggerUploadFile() {}

// swaggerUpdateFileContent godoc
//
//	@Summary      Update file content
//	@Description  Overwrites the content of an existing file.
//	@Tags         files
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        filename   path      string  true  "File path"
//	@Param        body       body      types.UpdateFileContentRequest  true  "New file content payload"
//	@Success      200        {object}  types.MessageResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /files/{namespace}/{filename} [put]
func swaggerUpdateFileContent() {}

// swaggerDeleteFile godoc
//
//	@Summary      Delete file
//	@Description  Deletes a file from namespace storage.
//	@Tags         files
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        filename   path      string  true  "File path"
//	@Success      200        {object}  types.MessageResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /files/{namespace}/{filename} [delete]
func swaggerDeleteFile() {}

// swaggerDeleteAllNamespaceFiles godoc
//
//	@Summary      Delete all namespace files
//	@Description  Permanently removes every file and folder inside the namespace file-manager directory, then recreates the empty directory.
//	@Tags         files
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.MessageResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /files/{namespace} [delete]
func swaggerDeleteAllNamespaceFiles() {}

// swaggerCreateFolder godoc
//
//	@Summary      Create folder
//	@Description  Creates a new directory inside namespace file storage.
//	@Tags         files
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string                     true  "Namespace name"
//	@Param        body       body      types.CreateFolderRequest  true  "Folder path to create"
//	@Success      200        {object}  types.MessageResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.ErrorResponse  "The name is another folder's in the cluster (FILE_NAME_TAKEN)"
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /file-ops/{namespace}/folder [post]
func swaggerCreateFolder() {}

// swaggerImportArchive godoc
//
//	@Summary      Import archive
//	@Description  Imports a .zip or .tar.gz archive into namespace file storage.
//	@Tags         files
//	@Accept       multipart/form-data
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        file       formData  file    true  "Archive file (.zip or .tar.gz)"
//	@Param        path       formData  string  false "Target extraction sub-path"
//	@Success      200        {object}  types.ImportArchiveResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /file-ops/{namespace}/import [post]
func swaggerImportArchive() {}

// swaggerRenameFile godoc
//
//	@Summary      Rename / move file
//	@Description  Renames or moves a file within namespace storage.
//	@Tags         files
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path      string                    true  "Namespace name"
//	@Param        body       body      types.RenameFileRequest   true  "Old and new paths"
//	@Success      200        {object}  types.MessageResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.ErrorResponse  "The new name is another file's in the cluster (FILE_NAME_TAKEN)"
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /file-ops/{namespace}/rename [post]
func swaggerRenameFile() {}

// swaggerExportArchive godoc
//
//	@Summary      Export as archive
//	@Description  Downloads all files for a namespace as an archive. The format is chosen with the `format` query param. The files marked sensitive are left out for an account that may only view the lab.
//	@Tags         files
//	@Produce      application/zip
//	@Produce      application/gzip
//	@Param        namespace  path      string  true   "Namespace name"
//	@Param        format     query     string  false  "Archive format"  Enums(zip, tar.gz)  default(zip)
//	@Success      200        {file}    binary  "Archive download"
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /file-ops/{namespace}/export [get]
func swaggerExportArchive() {}

// ─── State browser ────────────────────────────────────────────────────────────

// swaggerGetClusterState godoc
//
//	@Summary      Cluster state
//	@Description  Every object KubeNDT creates or uses, per lab namespace and in the system namespace, each told for what it is to the platform.
//	@Tags         state
//	@Produce      json
//	@Success      200  {object}  types.ClusterStateResponseDoc
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /state [get]
func swaggerGetClusterState() {}

// swaggerGetNamespaceState godoc
//
//	@Summary      Namespace state
//	@Description  The objects of one namespace, a lab or the system one, with the role each plays for KubeNDT. For the namespace's owner and the admins; the system namespace for admins alone.
//	@Tags         state
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.NamespaceStateResponseDoc
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /state/{namespace} [get]
func swaggerGetNamespaceState() {}

// swaggerGetStateObject godoc
//
//	@Summary      One object
//	@Description  An object as the API server holds it, without managed fields and with a Secret's values replaced by their sizes, as a document and as YAML.
//	@Tags         state
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        kind       path      string  true  "namespace, statefulset, pod, topology, configmap, secret or lease"
//	@Param        name       path      string  true  "Object name"
//	@Success      200        {object}  types.StateObjectResponseDoc
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /state/{namespace}/{kind}/{name} [get]
func swaggerGetStateObject() {}

// swaggerDeleteStateOrphan godoc
//
//	@Summary      Delete an orphan
//	@Description  Removes an object the listing marks with `orphan`: a Topology or a history of a pod no node of the lab has, an expired lock or claim, a layout kept for a deleted namespace. The object is judged again before it goes. For the owner account alone.
//	@Tags         state
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        kind       path      string  true  "topology, configmap or lease"
//	@Param        name       path      string  true  "Object name"
//	@Success      200        {object}  types.StateOrphanDeletedDoc
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      409        {object}  types.ErrorResponse  "Not an orphan, changed meanwhile, or an operation in progress"
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /state/{namespace}/{kind}/{name} [delete]
func swaggerDeleteStateOrphan() {}

// ─── Drivers ──────────────────────────────────────────────────────────────────

// swaggerGetDrivers godoc
//
//	@Summary      List available drivers
//	@Description  Returns all registered KubeNDT drivers (e.g. linux-switch, ovs-switch, frr-router).
//	@Tags         drivers
//	@Produce      json
//	@Success      200  {object}  types.DriversListResponse
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /drivers/ [get]
func swaggerGetDrivers() {}

// swaggerGetDriver godoc
//
//	@Summary      Get a single driver
//	@Description  Returns the full info (type, executor, capabilities with their actions and inspections, interface-name constraints, images tried, tools, shells and deprecated aliases) for one registered driver. Same per-item shape used by `GET /drivers/`.
//	@Tags         drivers
//	@Produce      json
//	@Param        driver  path      string  true  "Driver name"
//	@Success      200     {object}  types.DriverInfo
//	@Failure      404     {object}  types.ErrorResponse
//	@Failure      500     {object}  types.ErrorResponse
//	@Router       /drivers/{driver} [get]
func swaggerGetDriver() {}

// swaggerGetNamespaceDriverOperationHistory godoc
//
//	@Summary      List persisted driver history by namespace
//	@Description  Returns all persisted driver operations for the namespace across all pods in execution order (oldest first). Each entry includes action payload, execution timestamp, pod name, and equivalent shell commands reconstructed from current driver capabilities when available. An account that may only view the lab gets the actions' secrets masked.
//	@Tags         drivers
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.NamespaceDriverHistoryResponseDoc
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /drivers/history/{namespace} [get]
func swaggerGetNamespaceDriverOperationHistory() {}

// swaggerGetPodDriverOperationHistory godoc
//
//	@Summary      List persisted driver history by pod
//	@Description  Returns persisted driver operations for a resolved pod in a namespace (supports base name and indexed pod name). Entries are ordered by insertion time and include action payload, timestamp, and reconstructed equivalent shell commands.
//	@Tags         drivers
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        podName    path      string  true  "Pod reference (e.g. router1 or router1-0)"
//	@Success      200        {object}  types.PodDriverHistoryResponseDoc
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /drivers/history/{namespace}/{podName} [get]
func swaggerGetPodDriverOperationHistory() {}

// swaggerDeleteDriverOperationHistory godoc
//
//	@Summary      Delete one persisted driver operation by ID
//	@Description  Removes a single persisted driver operation from history by its ID alone, wherever it is. An ID that the histories of two pods hold, as ones written before v1.24 may, is a 409 with the code `HISTORY_ID_AMBIGUOUS` and nothing is deleted: the operation is deleted by its pod.
//	@Tags         drivers
//	@Produce      json
//	@Param        id   path      int  true  "Operation ID"
//	@Success      200  {object}  types.DeleteDriverHistoryByIDResponseDoc
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Failure      409  {object}  types.ErrorResponse
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /drivers/history/{id} [delete]
func swaggerDeleteDriverOperationHistory() {}

// swaggerDeletePodDriverOperationHistoryEntry godoc
//
//	@Summary      Delete one persisted driver operation of a pod
//	@Description  Removes a single operation from the history of a pod, by the pod and the operation's ID there. The node keeps what the operation set until it is restarted.
//	@Tags         drivers
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        podName    path      string  true  "Pod name"
//	@Param        id         path      int     true  "Operation ID"
//	@Success      200        {object}  types.DeleteDriverHistoryByIDResponseDoc
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /drivers/history/namespace/{namespace}/pod/{podName}/{id} [delete]
func swaggerDeletePodDriverOperationHistoryEntry() {}

// swaggerDeletePodDriverOperationHistory godoc
//
//	@Summary      Delete persisted driver history for one pod
//	@Description  Deletes all persisted driver operations for one resolved pod in a namespace (supports base name and indexed pod name).
//	@Tags         drivers
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        podName    path      string  true  "Pod reference (e.g. router1 or router1-0)"
//	@Success      200        {object}  types.DeletePodDriverHistoryResponseDoc
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /drivers/history/namespace/{namespace}/pod/{podName} [delete]
func swaggerDeletePodDriverOperationHistory() {}

// swaggerDeleteNamespaceDriverOperationHistory godoc
//
//	@Summary      Delete persisted driver history for a namespace
//	@Description  Deletes all persisted driver operations across all pods in the namespace.
//	@Tags         drivers
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.DeleteNamespaceDriverHistoryResponseDoc
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /drivers/history/namespace/{namespace} [delete]
func swaggerDeleteNamespaceDriverOperationHistory() {}

// ─── Cluster ─────────────────────────────────────────────────────────────────

// swaggerGetClusterStatus godoc
//
//	@Summary      Get cluster status
//	@Description  Returns connection status and node info for the Kubernetes cluster.
//	@Tags         cluster
//	@Produce      json
//	@Success      200  {object}  types.ClusterStatusResponse
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /cluster/status [get]
func swaggerGetClusterStatus() {}

// swaggerGetClusterNodeDetail godoc
//
//	@Summary      Get a node's detailed info
//	@Description  Returns the full kubectl-derivable view of a single node: pod CIDR, addresses, OS info, kubelet/runtime versions, capacity vs allocatable, conditions, taints, labels and annotations. Live usage is included when metrics-server is reachable.
//	@Tags         cluster
//	@Produce      json
//	@Param        name  path      string  true  "Node name"
//	@Success      200   {object}  types.NodeDetailResponse
//	@Failure      404   {object}  types.ErrorResponse
//	@Failure      500   {object}  types.ErrorResponse
//	@Router       /cluster/nodes/{name} [get]
func swaggerGetClusterNodeDetail() {}

// swaggerGetBackendLogs godoc
//
//	@Summary      Read the backend's log
//	@Description  The backend's log as it keeps it in memory since it started, the newest 5000 lines, each with its level. With `after`, only what came after that line, which is how a reader follows it. `instance` changes when the backend restarts, and `first` above the reader's last line plus one means lines were dropped in between. Nothing below `KUBENDT_LOG_LEVEL` is logged. Admins only.
//	@Tags         cluster
//	@Produce      json
//	@Param        after  query     int  false  "Number of the last line already read"
//	@Param        limit  query     int  false  "At most this many lines, the newest"
//	@Success      200    {object}  applog.Snapshot
//	@Failure      400    {object}  types.ErrorResponse
//	@Failure      403    {object}  types.ErrorResponse
//	@Router       /backend/logs [get]
func swaggerGetBackendLogs() {}

// ─── Kubeconfig ───────────────────────────────────────────────────────────────

// swaggerGetKubeConfigInfo godoc
//
//	@Summary      Get kubeconfig info
//	@Description  How the backend reaches its cluster (mode "kubeconfig" or "in-cluster"), the active cluster's ID, and the kubeconfig's contexts with the cluster ID of each one that answers.
//	@Tags         kubeconfig
//	@Produce      json
//	@Success      200  {object}  types.KubeConfigInfo
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /kube/config [get]
func swaggerGetKubeConfigInfo() {}

// swaggerSetKubeContext godoc
//
//	@Summary      Switch to another context of the kubeconfig
//	@Description  The owner's alone, and only with a kubeconfig: a backend running in its cluster answers 409 IN_CLUSTER. A context on the same cluster only changes the credentials. One on another cluster is that cluster's KubeNDT: it takes its owner's password (PASSWORD_REQUIRED, INVALID_CREDENTIALS, 429 under the login's limits), waits for no running operation (OPERATION_RUNNING) and no open shell, logs, capture, trace or throughput socket on this backend (STREAMS_OPEN), then takes that cluster's accounts, tokens, sessions and settings and signs the owner in there with a new session cookie. Where KubeNDT never ran, the owner's own password is checked and carried over. The kubeconfig is never written, so a restart comes back to the configured context.
//	@Tags         kubeconfig
//	@Accept       json
//	@Produce      json
//	@Param        body  body      types.SetContextRequest  true  "The context, and the owner password of its cluster when it is another one"
//	@Success      200   {object}  types.SetKubeContextResponse
//	@Failure      400   {object}  types.ErrorResponse
//	@Failure      401   {object}  types.ErrorResponse
//	@Failure      403   {object}  types.ErrorResponse
//	@Failure      409   {object}  types.ErrorResponse
//	@Failure      429   {object}  types.ErrorResponse
//	@Failure      500   {object}  types.ErrorResponse
//	@Failure      502   {object}  types.ErrorResponse
//	@Router       /kube/context [post]
func swaggerSetKubeContext() {}

// ─── Shell (WebSocket) ────────────────────────────────────────────────────────

// swaggerInteractiveShellWebSocket godoc
//
//	@Summary      Interactive shell (WebSocket)
//	@Description  Opens a WebSocket connection providing an interactive shell inside a pod. Query parameter `mode` picks the shell: `auto` (default, the serial console when the node has one, else the pod shell), `sh`, `serial`, `toolbox` (a shell in the node's toolbox, with the network tools its image may lack, on any node that is not a VM), or a mode the node's driver declares (`vtysh` on FRR, `vyos` on VyOS); the pod listing's `shells` field says which a node offers.
//	@Tags         shell
//	@Param        namespace  path  string  true  "Namespace name"
//	@Param        podName    path  string  true  "Pod name"
//	@Param        mode       query string  false "Shell mode: auto, sh, serial, toolbox, or one the driver declares" default(auto)
//	@Router       /shell/ws/{namespace}/{podName} [get]
func swaggerInteractiveShellWebSocket() {}

// ─── Capture (WebSocket + pcap) ────────────────────────────────────────────────

// swaggerCaptureWebSocket godoc
//
//	@Summary      Live packet capture (WebSocket)
//	@Description  Runs tshark in the pod's toolbox (an ephemeral container sharing its network namespace) and streams a live capture of one interface. Control frames are JSON ({type:"meta"|"status"|"error"}); every other text frame is one packet row as tab-separated Wireshark columns (No, Time, Source, Destination, Protocol, Length, Info). Closing the socket stops the capture. Optional `filter` is a BPF capture filter; optional `container` reuses an existing capture container on reconnect.
//	@Tags         capture
//	@Param        namespace  path   string  true   "Namespace name"
//	@Param        podName    path   string  true   "Pod name"
//	@Param        interface  path   string  true   "Interface to capture (e.g. eth1)"
//	@Param        filter     query  string  false  "BPF capture filter"
//	@Param        container  query  string  false  "Toolbox to reuse, the one holding the previous run's pcap"
//	@Router       /capture/ws/{namespace}/{podName}/{interface} [get]
func swaggerCaptureWebSocket() {}

// swaggerDownloadCapturePcap godoc
//
//	@Summary      Download capture pcap
//	@Description  Streams the pcap a capture run wrote, as a file download. Without `frames` it returns the whole capture; with `frames` (a comma list of numbers/ranges, e.g. 1-5,9,12-20) it returns only those packets (used to export the current display filter).
//	@Tags         capture
//	@Produce      application/octet-stream
//	@Param        namespace  path   string  true   "Namespace name"
//	@Param        podName    path   string  true   "Pod name"
//	@Param        container  path   string  true   "Toolbox that holds the pcap"
//	@Param        pcap       query  string  true   "Capture run id"
//	@Param        frames     query  string  false  "Frame numbers/ranges to export (e.g. 1-5,9,12-20)"
//	@Success      200  {file}    binary
//	@Failure      400  {object}  types.ErrorResponse
//	@Router       /capture/pcap/{namespace}/{podName}/{container} [get]
func swaggerDownloadCapturePcap() {}

// swaggerClearCapture godoc
//
//	@Summary      Clear capture pcap
//	@Description  Empties a stopped capture's pcap so a later export starts fresh.
//	@Tags         capture
//	@Produce      json
//	@Param        namespace  path   string  true  "Namespace name"
//	@Param        podName    path   string  true  "Pod name"
//	@Param        container  path   string  true  "Toolbox that holds the pcap"
//	@Param        pcap       query  string  true  "Capture run id"
//	@Success      200  {object}  types.MessageResponse
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /capture/clear/{namespace}/{podName}/{container} [post]
func swaggerClearCapture() {}

// swaggerGetCapturePacketDetail godoc
//
//	@Summary      Packet dissection
//	@Description  Re-dissects a single packet from a capture's pcap into a full JSON protocol tree (Wireshark's own dissection via tshark -T json).
//	@Tags         capture
//	@Produce      json
//	@Param        namespace  path   string  true  "Namespace name"
//	@Param        podName    path   string  true  "Pod name"
//	@Param        container  path   string  true  "Toolbox that holds the pcap"
//	@Param        num        path   int     true  "Frame number"
//	@Param        pcap       query  string  true  "Capture run id"
//	@Success      200  {string}  string  "Wireshark JSON dissection"
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /capture/packet/{namespace}/{podName}/{container}/{num} [get]
func swaggerGetCapturePacketDetail() {}

// ─── Auth ────────────────────────────────────────────────────────────────────

// swaggerLogin godoc
//
//	@Summary      Log in
//	@Description  Exchanges an account's password for an HttpOnly session cookie. No username is the owner account, admin. Failed attempts are counted per client address and per account; past the limit the answer is 429 with Retry-After.
//	@Tags         auth
//	@Accept       json
//	@Produce      json
//	@Param        body  body  types.LoginRequest  true  "Username and password"
//	@Success      200  {object}  types.LoginResponse
//	@Failure      401  {object}  types.ErrorResponse
//	@Failure      429  {object}  types.ErrorResponse  "code RATE_LIMITED"
//	@Failure      503  {object}  types.ErrorResponse  "code CLUSTER_UNREACHABLE: the backend started on a cluster that has not answered yet, and the accounts live there"
//	@Router       /auth/login [post]
func swaggerLogin() {}

// swaggerLogout godoc
//
//	@Summary      Log out
//	@Description  Revokes the current session and clears the cookie.
//	@Tags         auth
//	@Produce      json
//	@Success      200  {object}  types.AuthStatus
//	@Router       /auth/logout [post]
func swaggerLogout() {}

// swaggerAuthMe godoc
//
//	@Summary      Current auth state
//	@Description  Reports whether auth is enabled and whether the caller is authenticated.
//	@Tags         auth
//	@Produce      json
//	@Success      200  {object}  types.AuthStatus
//	@Router       /auth/me [get]
func swaggerAuthMe() {}

// swaggerSSOStart godoc
//
//	@Summary      Sign in with the provider
//	@Description  Sends the browser to the OpenID Connect provider the settings name. It comes back to /auth/sso/callback, gets the session cookie a password gives and is sent to the UI, with ?sso=<code> when the sign-in did not go through.
//	@Tags         auth
//	@Param        return  query  string  false  "The UI's origin when it is not the backend's own host; one of CORS_ALLOWED_ORIGINS or it is ignored"
//	@Success      302
//	@Router       /auth/sso/start [get]
func swaggerSSOStart() {}

// swaggerSSOCallback godoc
//
//	@Summary      The provider's answer to a sign-in
//	@Description  Where the provider sends the browser back with its code. The address registered in the provider as the redirect URI.
//	@Tags         auth
//	@Param        code   query  string  false  "The provider's code"
//	@Param        state  query  string  false  "The state this sign-in started with"
//	@Success      302
//	@Router       /auth/sso/callback [get]
func swaggerSSOCallback() {}

// swaggerChangePassword godoc
//
//	@Summary      Change one's password
//	@Description  The current password must match; the account's other sessions end and a forced change is cleared. A session or the password itself, never an API token. The new one meets the policy: a minimum length (KUBENDT_PASSWORD_MIN_LENGTH, eight by default), not the current one, not the account's name.
//	@Tags         auth
//	@Accept       json
//	@Produce      json
//	@Param        body  body  types.ChangePasswordRequest  true  "Current and new password"
//	@Success      200  {object}  types.MessageResponse
//	@Failure      400  {object}  types.ErrorResponse  "code WEAK_PASSWORD"
//	@Failure      401  {object}  types.ErrorResponse
//	@Router       /auth/password [put]
func swaggerChangePassword() {}

// swaggerAuthQuota godoc
//
//	@Summary      The account's quota
//	@Description  The limits the account is under (namespaces owned, pods across them, pods in any one), zero for none, and what it owns today.
//	@Tags         auth
//	@Produce      json
//	@Success      200  {object}  types.QuotaResponse
//	@Router       /auth/quota [get]
func swaggerAuthQuota() {}

// swaggerListSettings godoc
//
//	@Summary      List the settings
//	@Description  The environment's settings the portal may change, each with its value and where it comes from: saved from the portal, the environment or the default. Admins read them; editable says whether the asking account may save.
//	@Tags         settings
//	@Produce      json
//	@Success      200  {object}  types.SettingsResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Router       /settings [get]
func swaggerListSettings() {}

// swaggerSaveSettings godoc
//
//	@Summary      Save settings
//	@Description  The owner's alone (403 OWNER_ONLY for an admin). A value is saved and wins over the environment; null drops it so the environment rules again. Every value is checked first and nothing is saved when one is refused (400 INVALID_SETTING with its key).
//	@Tags         settings
//	@Accept       json
//	@Produce      json
//	@Param        body  body      types.SaveSettingsRequest  true  "Settings to change"
//	@Success      200   {object}  types.SettingsResponse
//	@Failure      400   {object}  types.ErrorResponse
//	@Failure      403   {object}  types.ErrorResponse
//	@Router       /settings [put]
func swaggerSaveSettings() {}

// swaggerListRegistries godoc
//
//	@Summary      List the private registries
//	@Description  Every private registry with who may use it and the labs that do. None is asked for this. An admin's, over a session or the password. The password is never answered.
//	@Tags         registries
//	@Produce      json
//	@Success      200  {object}  types.RegistriesResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /registries [get]
func swaggerListRegistries() {}

// swaggerCreateRegistry godoc
//
//	@Summary      Add a private registry
//	@Description  Its credential is tried first and one the registry refuses is not saved (400 REGISTRY_CREDENTIALS). A registry the backend cannot reach is saved and check says so, since the workers may reach it. A name or an address already there answers 409. The address may be a part of a registry, and an image belongs to the longest address that fits it.
//	@Tags         registries
//	@Accept       json
//	@Produce      json
//	@Param        body  body      types.CreateRegistryRequest  true  "The registry"
//	@Success      201   {object}  types.RegistryResponse
//	@Failure      400   {object}  types.ErrorResponse
//	@Failure      403   {object}  types.ErrorResponse
//	@Failure      409   {object}  types.ErrorResponse
//	@Failure      500   {object}  types.ErrorResponse
//	@Router       /registries [post]
func swaggerCreateRegistry() {}

// swaggerUpdateRegistry godoc
//
//	@Summary      Change a private registry
//	@Description  Its credential, its images or who may use it. A new credential is tried first (400 REGISTRY_CREDENTIALS) and reaches the labs that use the registry at once. Another username needs its password. Access taken away stops new nodes, and what runs goes on.
//	@Tags         registries
//	@Accept       json
//	@Produce      json
//	@Param        name  path      string                       true  "Registry name"
//	@Param        body  body      types.UpdateRegistryRequest  true  "What to change"
//	@Success      200   {object}  types.RegistryResponse
//	@Failure      400   {object}  types.ErrorResponse
//	@Failure      403   {object}  types.ErrorResponse
//	@Failure      404   {object}  types.ErrorResponse
//	@Failure      500   {object}  types.ErrorResponse
//	@Router       /registries/{name} [put]
func swaggerUpdateRegistry() {}

// swaggerDeleteRegistry godoc
//
//	@Summary      Delete a private registry
//	@Description  The labs that use it keep its credential until they are cleared, and are answered. No new node may use it.
//	@Tags         registries
//	@Produce      json
//	@Param        name  path      string  true  "Registry name"
//	@Success      200   {object}  types.DeleteRegistryResponse
//	@Failure      403   {object}  types.ErrorResponse
//	@Failure      404   {object}  types.ErrorResponse
//	@Failure      500   {object}  types.ErrorResponse
//	@Router       /registries/{name} [delete]
func swaggerDeleteRegistry() {}

// swaggerRegistryImages godoc
//
//	@Summary      Read a private registry's images
//	@Description  Whether the registry takes the credential kept, and its images with the drivers tried with each. The names the drivers know are looked for under its address, and the ones named by hand are added. Read from the backend, which may not reach what the workers do. An answer is kept a minute, a refusal fifteen, unless fresh is asked.
//	@Tags         registries
//	@Produce      json
//	@Param        name   path      string   true   "Registry name"
//	@Param        fresh  query     boolean  false  "Ask the registry again"
//	@Success      200    {object}  types.RegistryCheck
//	@Failure      403    {object}  types.ErrorResponse
//	@Failure      404    {object}  types.ErrorResponse
//	@Failure      500    {object}  types.ErrorResponse
//	@Router       /registries/{name}/images [get]
func swaggerRegistryImages() {}

// swaggerNamespaceImages godoc
//
//	@Summary      List the private images a namespace may use
//	@Description  The images of the private registries the namespace may use, each with the drivers tried with it, as the registries answered within the last minute. A node with an image of any other private registry is refused (403 REGISTRY_REFUSED).
//	@Tags         network
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.NamespaceImagesResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/images/{namespace} [get]
func swaggerNamespaceImages() {}

// swaggerImage godoc
//
//	@Summary      Look an image up
//	@Description  What an image is and whether its registry has it, from its name or the address of its page on Docker Hub, Quay, GitHub and others. Only the well-known public registries and the private ones the namespace may use are asked. Any other image is answered unknown. One built on site (`localhost/...`) is on no registry: `workers` names the workers that report having it and the ones that do not, as far as they say, since each lists only its largest images. `built` and `terms` are what its driver says of it.
//	@Tags         network
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        image      query     string  true  "Image, or the address of its page"
//	@Success      200        {object}  types.ImageLookup
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      403        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/image/{namespace} [get]
func swaggerImage() {}

// swaggerListUsers godoc
//
//	@Summary      List accounts
//	@Description  Every account with its role, standing, flags and quotas, never a hash. Admins and the owner, over a session or the password.
//	@Tags         users
//	@Produce      json
//	@Success      200  {object}  types.UserListResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Router       /users [get]
func swaggerListUsers() {}

// swaggerCreateUser godoc
//
//	@Summary      Create an account
//	@Description  A new account with a role, user by default; only the owner creates admins. Without a password one is generated and returned once. The account changes its password at its first login.
//	@Tags         users
//	@Accept       json
//	@Produce      json
//	@Param        body  body  types.CreateUserRequest  true  "The account"
//	@Success      201  {object}  types.UserResponse
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      409  {object}  types.ErrorResponse
//	@Router       /users [post]
func swaggerCreateUser() {}

// swaggerUpdateUser godoc
//
//	@Summary      Update an account
//	@Description  Role, standing, flags, quotas or how it signs in. An admin changes plain users only and never a role; the owner changes anyone but its own standing. Disabling ends the account's sessions. Moving it between a password and the provider ends its sessions and revokes its API tokens. The role of an account that signs in with the provider is not changed while the provider's groups decide it (409 ROLE_FROM_PROVIDER).
//	@Tags         users
//	@Accept       json
//	@Produce      json
//	@Param        name  path  string  true  "Username"
//	@Param        body  body  types.UserPatchRequest  true  "What changes"
//	@Success      200  {object}  types.UserResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Failure      409  {object}  types.ErrorResponse
//	@Router       /users/{name} [put]
func swaggerUpdateUser() {}

// swaggerDeleteUser godoc
//
//	@Summary      Delete an account
//	@Description  Removes the account and its API tokens. The namespaces it owned pass to reassign_to, or to the admins alone when nobody is named, and it leaves every guest list. The owner stays.
//	@Tags         users
//	@Produce      json
//	@Param        name         path   string  true   "Username"
//	@Param        reassign_to  query  string  false  "The account its namespaces go to"
//	@Success      200  {object}  types.DeleteUserResponse
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /users/{name} [delete]
func swaggerDeleteUser() {}

// swaggerGetNamespaceAccess godoc
//
//	@Summary      Who may do what in a namespace
//	@Description  The owner and the guests with their level, viewer, operator or editor, and the options of the lab: whether its nodes may link to the external network, whether they are configured through KubeNDT, and the private registries it may use, by name.
//	@Tags         namespaces
//	@Produce      json
//	@Param        namespace  path  string  true  "Namespace name"
//	@Success      200  {object}  types.NamespaceAccessDoc
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /namespaces/access/{namespace} [get]
func swaggerGetNamespaceAccess() {}

// swaggerPutNamespaceAccess godoc
//
//	@Summary      Set who may do what in a namespace
//	@Description  The owner and the whole guest list, every account named existing; the owner is nobody's guest. The namespace's owner or an admin.
//	@Tags         namespaces
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path  string  true  "Namespace name"
//	@Param        body  body  types.NamespaceAccessRequest  true  "The owner and the guests"
//	@Success      200  {object}  types.NamespaceAccessDoc
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /namespaces/access/{namespace} [put]
func swaggerPutNamespaceAccess() {}

// swaggerPutNamespaceExternal godoc
//
//	@Summary      Turn the external network of a namespace on or off
//	@Description  Off, a deploy or a modify that adds a link to "external" answers 403 with the code `EXTERNAL_REFUSED`, whoever asks. The links it has already stay. Admins only. KUBENDT_EXTERNAL_LINKS says what a new namespace starts with.
//	@Tags         namespaces
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path  string  true  "Namespace name"
//	@Param        body  body  types.NamespaceExternalRequest  true  "Whether it is on"
//	@Success      200  {object}  types.NamespaceExternalResponse
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /namespaces/external/{namespace} [put]
func swaggerPutNamespaceExternal() {}

// swaggerPutNamespaceConfiguration godoc
//
//	@Summary      Turn configuring through KubeNDT on or off in a namespace
//	@Description  Off, `POST /network/configure` answers 403 with the code `CONFIGURATION_OFF` to a driver's action or a custom command, whoever asks, and so does `POST /network/undo-conf`. An interface taken down or brought up, the shaping of a link and its `links` section go on, as do deploy, modify and restart. What was applied before stays in the history and is put back by a restart. The namespace's owner or an admin.
//	@Tags         namespaces
//	@Accept       json
//	@Produce      json
//	@Param        namespace  path  string  true  "Namespace name"
//	@Param        body  body  types.NamespaceConfigurationRequest  true  "Whether it is on"
//	@Success      200  {object}  types.NamespaceConfigurationResponse
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /namespaces/configuration/{namespace} [put]
func swaggerPutNamespaceConfiguration() {}

// swaggerResetUserPassword godoc
//
//	@Summary      Reset an account's password
//	@Description  The given password or a generated one, returned once; the account changes it at its next login and its sessions end.
//	@Tags         users
//	@Accept       json
//	@Produce      json
//	@Param        name  path  string  true  "Username"
//	@Param        body  body  types.ResetPasswordRequest  false  "The password, or none for a generated one"
//	@Success      200  {object}  types.ResetPasswordResponse
//	@Failure      400  {object}  types.ErrorResponse  "code WEAK_PASSWORD"
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /users/{name}/password [post]
func swaggerResetUserPassword() {}

// swaggerUserNamespaces godoc
//
//	@Summary      An account's namespaces
//	@Description  The namespaces the account owns or is a guest of, with its level in each.
//	@Tags         users
//	@Produce      json
//	@Param        name  path  string  true  "Username"
//	@Success      200  {object}  types.UserNamespacesResponse
//	@Failure      403  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /users/{name}/namespaces [get]
func swaggerUserNamespaces() {}

// swaggerListAPITokens godoc
//
//	@Summary      List API tokens
//	@Description  Lists API token metadata (never the secrets). Requires a session or the admin password.
//	@Tags         auth
//	@Produce      json
//	@Param        all  query  boolean  false  "Also the tokens of the accounts one manages: the plain users' for an admin, everyone's for the owner"
//	@Success      200  {object}  types.APITokenList
//	@Router       /auth/tokens [get]
func swaggerListAPITokens() {}

// swaggerCreateAPIToken godoc
//
//	@Summary      Create an API token
//	@Description  Mints a long-lived bearer token (returned only once). Requires a session or the admin password (not another token).
//	@Tags         auth
//	@Accept       json
//	@Produce      json
//	@Param        body  body  types.CreateTokenRequest  true  "Token name"
//	@Success      201  {object}  types.CreateTokenResponse
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      409  {object}  types.ErrorResponse
//	@Router       /auth/tokens [post]
func swaggerCreateAPIToken() {}

// swaggerDeleteAPIToken godoc
//
//	@Summary      Revoke an API token
//	@Description  Revokes an API token by id. Requires a session or the admin password.
//	@Tags         auth
//	@Param        id  path  int  true  "Token id"
//	@Success      204  "No Content"
//	@Failure      404  {object}  types.ErrorResponse
//	@Router       /auth/tokens/{id} [delete]
func swaggerDeleteAPIToken() {}

// ─── Trace (traceroute / metrics) ────────────────────────────────────────────

// swaggerTraceReport godoc
//
//	@Summary      Traceroute / metrics report
//	@Description  Runs a traceroute (or mtr when metrics=1) from a source pod toward an IP or hostname and returns the whole result as one JSON document, each hop resolved to a topology node. Blocks until the probe finishes. The source node must be L3-capable. The probe runs in the pod's toolbox, so the pod image needs no traceroute of its own. A live animated version streams the same hops over WebSocket at /trace/ws/{namespace}/{podName}.
//	@Tags         trace
//	@Produce      json
//	@Param        namespace  path      string   true   "Namespace"
//	@Param        podName     path      string   true   "Source pod (base name or indexed pod name); must be L3-capable"
//	@Param        dest        query     string   true   "Destination IPv4 address or hostname"
//	@Param        method      query     string   false  "Probe method: icmp (default), udp or tcp"
//	@Param        metrics     query     integer  false  "Set 1 for metrics mode (mtr latency/loss) instead of a plain traceroute"
//	@Param        cycles      query     integer  false  "mtr probe rounds (metrics mode only; default 5)"
//	@Success      200  {object}  types.TraceReportResponse
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /trace/run/{namespace}/{podName} [get]
func swaggerTraceReport() {}

// ─── Iperf (throughput tests) ────────────────────────────────────────────────

// swaggerIperfReport godoc
//
//	@Summary      Throughput test report
//	@Description  Runs iperf3 from a source pod toward an address and returns the whole run as one JSON document: one entry per second and the end totals (bytes, bits per second, retransmissions for TCP, jitter and loss for UDP). By default the backend starts the server on the pod that owns the destination address, in its toolbox, on a port of its own; `server=none` uses a server the lab already runs at the destination (port 5201 unless `port` says otherwise) and `server=<pod>` names the pod to run it on. The source node must be L3-capable. A live version streams the same intervals over WebSocket at /iperf/ws/{namespace}/{podName}.
//	@Tags         iperf
//	@Produce      json
//	@Param        namespace  path      string   true   "Namespace"
//	@Param        podName    path      string   true   "Source pod (base name or indexed pod name); must be L3-capable"
//	@Param        dest       query     string   true   "Destination IPv4 address or hostname"
//	@Param        proto      query     string   false  "tcp (default) or udp"
//	@Param        duration   query     integer  false  "Seconds, 1 to 120 (default 10)"
//	@Param        bandwidth  query     string   false  "Offered rate in bits per second with an optional k, M or G, e.g. 10M (UDP default 1M, TCP unlimited)"
//	@Param        parallel   query     integer  false  "Parallel streams, 1 to 8 (default 1)"
//	@Param        reverse    query     integer  false  "Set 1 to have the server send and the client receive"
//	@Param        server     query     string   false  "auto (default), none, or the pod to run the server on"
//	@Param        port       query     integer  false  "Server port: the one to use with server=none (default 5201), or the one to listen on for a managed server"
//	@Success      200  {object}  types.IperfReportResponse
//	@Failure      400  {object}  types.ErrorResponse
//	@Failure      404  {object}  types.ErrorResponse
//	@Failure      500  {object}  types.ErrorResponse
//	@Router       /iperf/run/{namespace}/{podName} [get]
func swaggerIperfReport() {}

// ─── Type aliases used by Swagger (to force inclusion in generated docs) ─────

// Ensure referenced types appear in the generated OpenAPI schema.
var _ = types.DeployRequest{}
var _ = types.ConfigureNetworkRequest{}
var _ = types.NodeSpec{}
var _ = types.LinkSpec{}
var _ = types.MountSpec{}
var _ = types.DeviceSpec{}
var _ = types.PodConfig{}
var _ = types.ActionEntry{}
var _ = types.TCParamEntry{}
var _ = types.ErrorResponse{}
var _ = types.MessageResponse{}
var _ = types.DeleteDriverHistoryByIDResponseDoc{}
var _ = types.DeletePodDriverHistoryResponseDoc{}
var _ = types.DeleteNamespaceDriverHistoryResponseDoc{}
var _ = types.NamespaceInfo{}
var _ = types.NamespacesListResponse{}
var _ = types.PodInfo{}
var _ = types.PodsListResponse{}
var _ = types.ExposeSpec{}
var _ = types.ExposedPort{}
var _ = types.PodInterfaceEntry{}
var _ = types.PodInterfacesResponse{}
var _ = types.PodInterfaceInfo{}
var _ = types.QdiscState{}
var _ = types.PodQdiscsResponse{}
var _ = types.QdiscResponse{}
var _ = types.NetworkTopologyResponse{}
var _ = types.DeployNetworkResponse{}
var _ = types.ClearTopologyResponse{}
var _ = types.NetworkDeleteSpecDoc{}
var _ = types.NetworkModifyRequestDoc{}
var _ = types.ModifyNetworkResponse{}
var _ = types.ConfigureNetworkResponse{}
var _ = types.NodePosition{}
var _ = types.Layout{}
var _ = types.FileEntry{}
var _ = types.FilesListResponse{}
var _ = types.UpdateFileContentRequest{}
var _ = types.DriverInfo{}
var _ = types.DriversListResponse{}
var _ = types.CapabilityEntry{}
var _ = types.DriverOperationHistoryEntryDoc{}
var _ = types.NamespaceDriverHistoryResponseDoc{}
var _ = types.PodDriverHistoryResponseDoc{}
var _ = types.ClusterStatusResponse{}
var _ = types.MeshnetGateResponse{}
var _ = types.HealthResponse{}
var _ = types.ReadinessResponse{}
var _ = types.VersionResponse{}
var _ = types.KubeConfigInfo{}
var _ = types.SetContextRequest{}
var _ = types.SetKubeContextResponse{}
var _ = types.NamespaceOperationConflictResponse{}
var _ = types.CreateNamespaceRequest{}
var _ = types.CreateFolderRequest{}
var _ = types.RenameFileRequest{}
var _ = types.NamespaceSummaryResponse{}
var _ = types.NamespaceOperationResponse{}
var _ = types.EditOpenedResponse{}
var _ = types.PodMetricsResponse{}
var _ = types.PodMetricsUnavailableResponse{}

var _ = types.TraceReportResponse{}
var _ = types.TraceHopDoc{}
var _ = types.TraceMetricsDoc{}
var _ = types.SettingsResponse{}
var _ = types.SaveSettingsRequest{}

// swaggerExportNetworkConf godoc
//
//	@Summary      Export the applied network configuration
//	@Description  Returns the operations persisted for the pods of a namespace as a configure request (one target per pod, actions in the order they were applied), ready to be loaded again with POST /network/configure. An account that may only view the lab gets the actions' secrets masked.
//	@Tags         network
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Success      200        {object}  types.ConfigureNetworkRequest
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /network/export-conf/{namespace} [get]
func swaggerExportNetworkConf() {}

// swaggerInspectPod godoc
//
//	@Summary      Inspect a pod
//	@Description  Runs one live read of the pod's driver, named by `what` (routes, neighbors, nat_rules, firewall_rules, bridge_fdb, ospf_neighbors, ospf_interfaces, ospf6_neighbors, rip_routes, bgp_summary, isis_neighbors, as GET /drivers lists them per capability), and returns its rows with their columns. Without `what` it lists the inspections the pod's driver offers. Nothing of it goes to the history.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true   "Namespace name"
//	@Param        podName    path      string  true   "Pod name"
//	@Param        what       query     string  false  "Inspection ID; empty lists the available ones"
//	@Success      200        {object}  types.PodInspectionResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      404        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/inspect/{namespace}/{podName} [get]
func swaggerInspectPod() {}

// swaggerGetPodInterfaceCounters godoc
//
//	@Summary      Interface counters of a pod
//	@Description  Returns the kernel counters (bytes, packets, errors, drops, per direction) of every data interface of a pod, read from /proc/net/dev with one exec. `uptime_ms` is the node's clock read in that same exec and `pod_uid` the pod's, so two reads of one pod give exact rates whatever the exec took; `at` is when the read came back, in Unix milliseconds, to set pods side by side.
//	@Tags         pods
//	@Produce      json
//	@Param        namespace  path      string  true  "Namespace name"
//	@Param        podName    path      string  true  "Pod name"
//	@Success      200        {object}  types.PodCountersResponse
//	@Failure      400        {object}  types.ErrorResponse
//	@Failure      500        {object}  types.ErrorResponse
//	@Router       /pods/counters/{namespace}/{podName} [get]
func swaggerGetPodInterfaceCounters() {}

// swaggerGetPodLogs godoc
//
//	@Summary      Container log of a pod
//	@Description  Returns the log of one container of a pod as text, like kubectl logs, read from the kubelet through the API server (no exec). The main container by default. `tail` is 500 lines unless given, 0 reads everything. The same log can be followed over WebSocket at /pods/logstream/{namespace}/{podName} with the same query: a first text frame with the metadata (containers, restarts), one binary frame per line, and a final text frame when the stream ends.
//	@Tags         pods
//	@Produce      plain
//	@Param        namespace   path      string  true   "Namespace name"
//	@Param        podName     path      string  true   "Pod name"
//	@Param        container   query     string  false  "Container to read, the main one by default"
//	@Param        tail        query     int     false  "Lines from the end, 0 for the whole log"  default(500)
//	@Param        since       query     int     false  "Only lines newer than this many seconds"
//	@Param        timestamps  query     bool    false  "Prefix every line with its timestamp"
//	@Param        previous    query     bool    false  "Read the log of the previous instance of the container, after a restart"
//	@Success      200         {string}  string  "The log"
//	@Failure      400         {object}  types.ErrorResponse
//	@Failure      500         {object}  types.ErrorResponse
//	@Router       /pods/logs/{namespace}/{podName} [get]
func swaggerGetPodLogs() {}
