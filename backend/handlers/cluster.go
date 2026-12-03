package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kubendt/applog"
	"kubendt/helpers"
	"kubendt/kubeclient"
	"kubendt/types"
	"net/http"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type NodeInfo struct {
	Name             string   `json:"name"`
	Roles            []string `json:"roles"`
	Status           string   `json:"status"`
	CPUCapacity      string   `json:"cpu_capacity"`
	MemoryCapacity   string   `json:"memory_capacity"`
	CPUUsage         string   `json:"cpu_usage"`
	MemoryUsage      string   `json:"memory_usage"`
	CPUPercentage    float64  `json:"cpu_percentage"`
	MemoryPercentage float64  `json:"memory_percentage"`
	KubeletVersion   string   `json:"kubelet_version"`
	// Meshnet is "running", "not-running" or "unknown" for this node.
	Meshnet string `json:"meshnet"`
	// Schedulable is false for a node the scheduler keeps lab pods off:
	// cordoned, or with a taint they do not tolerate, as a control plane has.
	Schedulable bool `json:"schedulable"`
	// VXLANMTU is the largest MTU a link from this node to another carries
	// without fragmenting, where KubeNDT Meshnet publishes it.
	VXLANMTU int `json:"vxlan_mtu,omitempty"`
	// Pods is how many pods the node runs and PodsAllowed how many its
	// kubelet takes. Pods is absent when the pods could not be listed.
	Pods        *int  `json:"pods,omitempty"`
	PodsAllowed int64 `json:"pods_allowed,omitempty"`
}

// MeshnetStatus reports whether the Meshnet CNI dataplane is running. The
// Topology CRD ships in the same install, so the DaemonSet is the signal that
// matters: without a ready pod on every node, KubeNDT's topology objects are
// created but the veth wiring never happens (a silent failure).
type MeshnetStatus struct {
	// State is one of: ok, degraded, missing, unknown.
	State string `json:"state"`
	// Ready and Desired are the DaemonSet's ready vs scheduled pod counts.
	Ready   int    `json:"ready"`
	Desired int    `json:"desired"`
	Name    string `json:"name,omitempty"`
	// Namespace where the meshnet DaemonSet was found (varies by install).
	Namespace string `json:"namespace,omitempty"`
	// Message carries a short reason for degraded/missing/unknown states.
	Message string `json:"message,omitempty"`
	// Flavour is "stock", "fork" (KubeNDT Meshnet) or "not recognised", from
	// the DaemonSet's image, with the fork's release in Version or the commit
	// of one of its development builds in Commit.
	Flavour string `json:"flavour,omitempty"`
	Image   string `json:"image,omitempty"`
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
	// Support is "supported", "development", "too-old", "untested" or
	// "unsupported" against the versions this KubeNDT works with.
	Support string `json:"support,omitempty"`
	URL     string `json:"url,omitempty"`
	// CRD is whose Topology CRD is installed: "fork", "stock", "missing" or
	// "unreadable". Only in the cluster status.
	CRD string `json:"crd,omitempty"`
	// Images are the images the Meshnet pods run and on how many nodes each,
	// more than one during an upgrade. Only in the cluster status.
	Images   []MeshnetImage `json:"images,omitempty"`
	Warnings []string       `json:"warnings,omitempty"`
	// Path is how this KubeNDT keeps the links of a lab on this cluster, "fork"
	// when the daemon does it live and "stock" for the passes it always ran.
	// Only in the cluster status.
	Path string `json:"path,omitempty"`
	// ReportsShaping says the CRD lets the daemon publish the shaping it
	// applied, so an operation can wait for it.
	ReportsShaping bool `json:"-"`
	// LinkKinds says a link may have a kind on this cluster: KubeNDT Meshnet
	// keeping the links, with a CRD whose link ends take a speed of their own.
	// Only in the cluster status.
	LinkKinds bool `json:"link_kinds,omitempty"`
}

type MeshnetImage struct {
	Image string `json:"image"`
	Nodes int    `json:"nodes"`
}

type ClusterStatusResponse struct {
	Nodes   []NodeInfo    `json:"nodes"`
	Ready   int           `json:"ready"`
	Total   int           `json:"total"`
	Meshnet MeshnetStatus `json:"meshnet"`
	// Aggregated cluster-wide percentages, weighted by node capacity so a
	// 2-CPU node at 50% does not weigh the same as an 8-CPU node at 50%.
	// Computed as sum(usage)/sum(capacity) across nodes that report metrics.
	// Null (zero in JSON) when metrics-server is unavailable.
	AvgCPUPercentage    float64 `json:"avg_cpu_percentage"`
	AvgMemoryPercentage float64 `json:"avg_memory_percentage"`
}

// nodeMetrics holds parsed CPU (millicores) and memory (bytes) usage for one node.
type nodeMetrics struct {
	cpuMilli int64
	memBytes int64
}

// fetchNodeMetrics calls the metrics-server API and returns a map of nodeName -> metrics.
// Returns nil (not an error) if metrics-server is unavailable.
func fetchNodeMetrics(ctx context.Context) map[string]nodeMetrics {
	rawBody, err := kubeclient.Clientset.RESTClient().Get().
		AbsPath("/apis/metrics.k8s.io/v1beta1/nodes").
		DoRaw(ctx)
	if err != nil {
		return nil
	}

	var resp struct {
		Items []struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Usage struct {
				CPU    string `json:"cpu"`
				Memory string `json:"memory"`
			} `json:"usage"`
		} `json:"items"`
	}
	if json.Unmarshal(rawBody, &resp) != nil {
		return nil
	}

	result := make(map[string]nodeMetrics, len(resp.Items))
	for _, item := range resp.Items {
		nm := nodeMetrics{}
		if q, err := resource.ParseQuantity(item.Usage.CPU); err == nil {
			nm.cpuMilli = q.MilliValue()
		}
		if q, err := resource.ParseQuantity(item.Usage.Memory); err == nil {
			nm.memBytes = q.Value()
		}
		result[item.Metadata.Name] = nm
	}
	return result
}

// detectMeshnet looks for the meshnet DaemonSet across all namespaces and
// reports its health. The DaemonSet name and namespace vary between installs
// (kube-system on older setups, a dedicated meshnet namespace on newer ones),
// so we match by name/label rather than assuming a location. Best-effort: a
// Forbidden or failed list returns "unknown" so we never paint a red "missing"
// badge just because the kubeconfig lacks cluster-wide read access.
func detectMeshnet(ctx context.Context) MeshnetStatus {
	dsList, err := kubeclient.Clientset.AppsV1().DaemonSets("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return MeshnetStatus{State: "unknown", Message: "could not list daemonsets: " + err.Error()}
	}

	for _, ds := range dsList.Items {
		isMeshnet := strings.Contains(strings.ToLower(ds.Name), "meshnet") ||
			ds.Labels["app"] == "meshnet" || ds.Labels["name"] == "meshnet"
		if !isMeshnet {
			continue
		}

		desired := int(ds.Status.DesiredNumberScheduled)
		ready := int(ds.Status.NumberReady)
		status := MeshnetStatus{
			Ready:     ready,
			Desired:   desired,
			Name:      ds.Name,
			Namespace: ds.Namespace,
		}
		if desired > 0 && ready == desired {
			status.State = "ok"
		} else {
			status.State = "degraded"
			status.Message = "dataplane not ready on every node"
		}
		if image := meshnetImage(ds.Spec.Template.Spec.Containers); image != "" {
			id := helpers.IdentifyMeshnet(image)
			status.Flavour, status.Image, status.Version, status.Commit = id.Flavour, id.Image, id.Version, id.Commit
			status.Support, status.URL = id.Support, id.URL
		}
		return status
	}

	return MeshnetStatus{State: "missing", Message: "no meshnet daemonset found in any namespace"}
}

// meshnetImage is the image of the container that runs the daemon.
func meshnetImage(containers []v1.Container) string {
	for _, c := range containers {
		if c.Name == "meshnet" {
			return c.Image
		}
	}
	if len(containers) > 0 {
		return containers[0].Image
	}
	return ""
}

// meshnetSupportWarning is what a deploy or a modify says of a Meshnet this
// KubeNDT was not made for. Nothing for a supported one or a development build.
func meshnetSupportWarning(m MeshnetStatus) *types.Warning {
	var detail string
	switch m.Support {
	case helpers.MeshnetTooOld:
		detail = "The cluster runs " + helpers.MeshnetForkName + " " + m.Version + ", older than this KubeNDT works with"
	case helpers.MeshnetUntested:
		detail = "The cluster runs " + helpers.MeshnetForkName + " " + m.Version + ", newer than this KubeNDT was tried with"
	case helpers.MeshnetUnsupported:
		detail = "The cluster runs a Meshnet this KubeNDT does not recognise (" + m.Image + ")"
	default:
		return nil
	}
	return &types.Warning{Kind: "meshnet_unsupported", Detail: detail + ": " + helpers.MeshnetSupportRange() + ". Links may not behave as expected."}
}

// meshnetNodeStates maps node name -> "running"/"not-running" by listing the
// meshnet pods in the DaemonSet's namespace (cheap, one small namespace). Lets
// the cluster status show meshnet health on each node card without a per-node
// round trip, and says which image runs on how many nodes. Empty on any error
// or when the namespace is empty.
func meshnetNodeStates(ctx context.Context, namespace string) (map[string]string, []MeshnetImage) {
	states := map[string]string{}
	if namespace == "" {
		return states, nil
	}
	pods, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return states, nil
	}
	perImage := map[string]int{}
	for _, p := range pods.Items {
		if !isMeshnetPod(&p) || p.Spec.NodeName == "" {
			continue
		}
		if podReady(&p) {
			states[p.Spec.NodeName] = "running"
		} else {
			states[p.Spec.NodeName] = "not-running"
		}
		if image := meshnetImage(p.Spec.Containers); image != "" {
			perImage[image]++
		}
	}
	images := make([]MeshnetImage, 0, len(perImage))
	for image, n := range perImage {
		images = append(images, MeshnetImage{Image: image, Nodes: n})
	}
	sort.Slice(images, func(i, j int) bool {
		if images[i].Nodes != images[j].Nodes {
			return images[i].Nodes > images[j].Nodes
		}
		return images[i].Image < images[j].Image
	})
	return states, images
}

// meshnetWarnings names what does not fit between the daemon, the images on
// the nodes and the Topology CRD. An unreadable CRD says nothing.
func meshnetWarnings(m MeshnetStatus) []string {
	var w []string
	if len(m.Images) > 1 {
		w = append(w, "The nodes run different Meshnet images, as in the middle of an upgrade.")
	}
	switch {
	case m.CRD == helpers.MeshnetCRDMissing:
		w = append(w, "The Topology CRD is not installed, so no link can be declared.")
	case m.Flavour == helpers.MeshnetFork && m.CRD == helpers.MeshnetCRDStock:
		w = append(w, helpers.MeshnetForkName+" runs with the stock Topology CRD, which drops its extra fields. Apply its CRD.")
	case m.Flavour == helpers.MeshnetStock && m.CRD == helpers.MeshnetCRDFork:
		w = append(w, "The stock Meshnet runs with the Topology CRD of "+helpers.MeshnetForkName+" and ignores its extra fields.")
	}
	return w
}

// nodeSchedulable says whether the scheduler would place a lab pod, which
// tolerates nothing, on the node. A pod pinned with nodeName skips it.
func nodeSchedulable(node *v1.Node) bool {
	if node.Spec.Unschedulable {
		return false
	}
	for _, t := range node.Spec.Taints {
		if t.Effect == v1.TaintEffectNoSchedule || t.Effect == v1.TaintEffectNoExecute {
			return false
		}
	}
	return true
}

// MeshnetPodInfo is the Meshnet pod of one node, for the node panel.
type MeshnetPodInfo struct {
	Name     string `json:"name"`
	Ready    bool   `json:"ready"`
	Restarts int    `json:"restarts"`
	Started  string `json:"started,omitempty"`
	Image    string `json:"image"`
	Flavour  string `json:"flavour"`
	Version  string `json:"version,omitempty"`
	Commit   string `json:"commit,omitempty"`
	URL      string `json:"url,omitempty"`
	// Outdated is set when the pod runs another image than its DaemonSet asks
	// for, as a node does in the middle of an upgrade.
	Outdated bool `json:"outdated,omitempty"`
}

func isMeshnetPod(p *v1.Pod) bool {
	return strings.Contains(strings.ToLower(p.Name), "meshnet") ||
		p.Labels["app"] == "meshnet" || p.Labels["name"] == "meshnet"
}

func podReady(p *v1.Pod) bool {
	for _, cond := range p.Status.Conditions {
		if cond.Type == v1.PodReady {
			return cond.Status == v1.ConditionTrue
		}
	}
	return false
}

// pickMeshnetPod is the Meshnet pod of a node, the one in the DaemonSet's
// namespace when there are several that look like it. The node is checked here
// too, a field selector is only a hint to the server.
func pickMeshnetPod(pods []v1.Pod, nodeName, namespace string) *v1.Pod {
	var first *v1.Pod
	for i := range pods {
		p := &pods[i]
		if p.Spec.NodeName != nodeName || !isMeshnetPod(p) {
			continue
		}
		if namespace == "" || p.Namespace == namespace {
			return p
		}
		if first == nil {
			first = p
		}
	}
	return first
}

// meshnetPodInfo describes a pod against the image its DaemonSet asks for,
// read from the spec, as the status image is the runtime's to rewrite.
func meshnetPodInfo(p *v1.Pod, daemonSetImage string) *MeshnetPodInfo {
	image := meshnetImage(p.Spec.Containers)
	id := helpers.IdentifyMeshnet(image)
	info := &MeshnetPodInfo{
		Name:     p.Name,
		Ready:    podReady(p),
		Image:    image,
		Flavour:  id.Flavour,
		Version:  id.Version,
		Commit:   id.Commit,
		URL:      id.URL,
		Outdated: daemonSetImage != "" && image != daemonSetImage,
	}
	for _, cs := range p.Status.ContainerStatuses {
		info.Restarts += int(cs.RestartCount)
	}
	if p.Status.StartTime != nil {
		info.Started = p.Status.StartTime.UTC().Format("2006-01-02T15:04:05Z")
	}
	return info
}

// meshnetOnNode reports whether a ready meshnet pod is running on one node and
// what it is, so the node panel can pinpoint which node a "degraded" cluster is
// missing its dataplane on. The state is "running", "not-running", or "unknown"
// when the pod list fails (e.g. RBAC), and the pod is nil when the node has none.
func meshnetOnNode(ctx context.Context, nodeName string, ds MeshnetStatus) (string, *MeshnetPodInfo) {
	pods, err := kubeclient.Clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{
		FieldSelector: "spec.nodeName=" + nodeName,
	})
	if err != nil {
		return "unknown", nil
	}
	p := pickMeshnetPod(pods.Items, nodeName, ds.Namespace)
	if p == nil {
		return "not-running", nil
	}
	info := meshnetPodInfo(p, ds.Image)
	if info.Ready {
		return "running", info
	}
	return "not-running", info
}

// fullMeshnetStatus is detectMeshnet with what the cluster status adds: the
// images the nodes run, the CRD, the mismatches and the path. The pods of the
// DaemonSet's namespace and the CRD are two more small reads, so a caller that
// only needs the gate keeps to detectMeshnet.
func fullMeshnetStatus(ctx context.Context) (MeshnetStatus, map[string]string) {
	m := detectMeshnet(ctx)
	var nodes map[string]string
	if m.State != "unknown" {
		nodes, m.Images = meshnetNodeStates(ctx, m.Namespace)
	}
	takesLinkRate := false
	if m.State == "ok" || m.State == "degraded" {
		m.CRD, m.ReportsShaping, takesLinkRate = helpers.MeshnetCRDFeatures(ctx)
		m.Warnings = meshnetWarnings(m)
	}
	m.Path = helpers.MeshnetPath(m.Flavour, m.Support, m.CRD, len(m.Images), m.State == "ok")
	// KUBENDT_MESHNET_PATH=stock keeps the stock path on a cluster that could
	// take the fork's, to compare the two or step back from a problem.
	if os.Getenv("KUBENDT_MESHNET_PATH") == helpers.MeshnetPathStock {
		m.Path = helpers.MeshnetPathStock
	}
	m.LinkKinds = helpers.LinkKindsDeclared && takesLinkRate && m.Path == helpers.MeshnetPathFork
	return m, nodes
}

// linkKindsRefused answers a request that names a link kind on a cluster
// whose Meshnet gives a link no speed of its own, and says whether it did.
func linkKindsRefused(c *gin.Context, m MeshnetStatus, links []types.LinkSpec) bool {
	asked := helpers.LinksWithKinds(links)
	if len(asked) == 0 {
		return false
	}
	// A kind that is not one, or on a link that takes none, is wrong on any
	// cluster: said first.
	if err := helpers.ValidateLinkKinds(links); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return true
	}
	if m.LinkKinds {
		return false
	}
	refuseLinkKinds(c, asked)
	return true
}

// refuseLinkKinds is the answer to kinds asked of a cluster that takes none.
func refuseLinkKinds(c *gin.Context, asked []string) {
	c.JSON(http.StatusBadRequest, gin.H{
		"error":  "link kinds need " + helpers.MeshnetForkName + " with a CRD that takes a link's own speed, which this cluster does not run: " + strings.Join(asked, ", "),
		"reason": helpers.LinkKindsUnsupported,
		"links":  asked,
	})
}

// GET /network/node-icons -> the drawings a node may name, and the one each
// node type is drawn with when it names none.
func GetNodeIcons(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"icons": helpers.NodeIcons(), "by_type": helpers.IconsOfTypes()})
}

// PUT /network/node-icon/:namespace/:node -> the icon a running node is
// drawn with, "" for its type's.
func PutNodeIcon(c *gin.Context) {
	var body types.NodeIconRequest
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON"})
		return
	}
	err := helpers.SetNodeIcon(c.Param("namespace"), c.Param("node"), body.Icon)
	switch {
	case errors.Is(err, helpers.ErrUnknownIcon):
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
	case errors.Is(err, helpers.ErrNoSuchNode):
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
	case err != nil:
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	default:
		c.Status(http.StatusNoContent)
	}
}

// GetLinkKinds lists the kinds a link may have and whether this cluster
// takes them.
func GetLinkKinds(c *gin.Context) {
	m, _ := fullMeshnetStatus(c.Request.Context())
	c.JSON(http.StatusOK, gin.H{"kinds": helpers.LinkKinds(), "supported": m.LinkKinds})
}

// placeShaping puts a lab's link shaping where the path keeps it: in the
// Topologies on KubeNDT Meshnet's path, moved there from the pods of a lab
// that had it in them, and back in the pods when the stock path is forced on
// a cluster that runs KubeNDT Meshnet. except gets it from its own replay.
// Returns the pods whose Topology gained a declaration.
func placeShaping(namespace string, m MeshnetStatus, except map[string]bool) ([]string, error) {
	switch {
	case m.Path == helpers.MeshnetPathFork:
		return helpers.MoveShapingToTopology(namespace, nil)
	case m.CRD == helpers.MeshnetCRDFork:
		return nil, helpers.ReturnShapingToPods(namespace, except)
	}
	return nil, nil
}

// awaitShaping waits for the daemon to show applied what the given pods
// declare, when the installed CRD lets it say so.
func awaitShaping(namespace string, m MeshnetStatus, written ...[]string) []helpers.ShapingUnapplied {
	if m.Path != helpers.MeshnetPathFork || !m.ReportsShaping {
		return nil
	}
	return helpers.AwaitShapingApplied(namespace, slices.Concat(written...))
}

func GetClusterStatus(c *gin.Context) {
	ctx := c.Request.Context()
	nodes, err := kubeclient.Clientset.CoreV1().Nodes().List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Error fetching nodes: " + err.Error()})
		return
	}

	// Fetch all node metrics in one call (nil if metrics-server unavailable)
	metricsMap := fetchNodeMetrics(ctx)

	// Meshnet health, both the cluster-wide badge and the per-node state.
	meshnet, meshnetNodes := fullMeshnetStatus(ctx)
	var nodeMTUs map[string]int
	if meshnet.Flavour == helpers.MeshnetFork {
		nodeMTUs = helpers.NodeLinkMTUs(meshnet.Namespace)
	}

	// One listing of the cluster's pods for every node's count, from the API
	// server's cache: the page asks again every few seconds.
	var podsOn map[string]int
	if pods, err := kubeclient.Clientset.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{ResourceVersion: "0"}); err == nil {
		podsOn = helpers.PodsPerNode(pods.Items)
	} else {
		applog.Warnf("Could not list the cluster's pods: %v", err)
	}

	nodeInfos := []NodeInfo{}
	readyCount := 0

	// Aggregates: sum of raw usage and capacity across nodes that report
	// metrics. Using raw bytes/millicores gives a precise weighted average
	// without any string parsing on the frontend.
	var sumCPUMilliUsed, sumCPUMilliCap int64
	var sumMemBytesUsed, sumMemBytesCap int64

	for _, node := range nodes.Items {
		// Roles
		roles := []string{}
		if _, ok := node.Labels["node-role.kubernetes.io/control-plane"]; ok {
			roles = append(roles, "control-plane")
		}
		if _, ok := node.Labels["node-role.kubernetes.io/master"]; ok {
			roles = append(roles, "master")
		}
		if len(roles) == 0 {
			roles = append(roles, "worker")
		}

		// Status
		status := "NotReady"
		for _, condition := range node.Status.Conditions {
			if condition.Type == "Ready" {
				if condition.Status == "True" {
					status = "Ready"
					readyCount++
				}
				break
			}
		}

		// Capacity
		cpuCapacity := node.Status.Capacity.Cpu().String()
		cpuCap := node.Status.Capacity.Cpu().MilliValue()
		memCap := node.Status.Capacity.Memory().Value()
		memCapGiB := float64(memCap) / (1024 * 1024 * 1024)
		kubeletVersion := node.Status.NodeInfo.KubeletVersion

		// Usage from metrics-server
		cpuUsageStr := "N/A"
		memUsageStr := "N/A"
		cpuPercentage := 0.0
		memPercentage := 0.0

		if metricsMap != nil {
			if nm, ok := metricsMap[node.Name]; ok {
				cpuUsageStr = strconv.FormatInt(nm.cpuMilli, 10) + "m"
				memUsageGiB := float64(nm.memBytes) / (1024 * 1024 * 1024)
				memUsageStr = strconv.FormatFloat(memUsageGiB, 'f', 2, 64) + "Gi"
				if cpuCap > 0 {
					cpuPercentage = float64(nm.cpuMilli) / float64(cpuCap) * 100
					sumCPUMilliUsed += nm.cpuMilli
					sumCPUMilliCap += cpuCap
				}
				if memCap > 0 {
					memPercentage = float64(nm.memBytes) / float64(memCap) * 100
					sumMemBytesUsed += nm.memBytes
					sumMemBytesCap += memCap
				}
			}
		}

		// Per-node meshnet: "unknown" when we couldn't check at all, otherwise
		// the pod's state, defaulting to "not-running" when no meshnet pod runs
		// on this node.
		nodeMeshnet := "not-running"
		if meshnet.State == "unknown" {
			nodeMeshnet = "unknown"
		} else if s, ok := meshnetNodes[node.Name]; ok {
			nodeMeshnet = s
		}

		var podCount *int
		if podsOn != nil {
			n := podsOn[node.Name]
			podCount = &n
		}

		nodeInfos = append(nodeInfos, NodeInfo{
			Name:             node.Name,
			Roles:            roles,
			Status:           status,
			CPUCapacity:      cpuCapacity,
			MemoryCapacity:   strconv.FormatFloat(memCapGiB, 'f', 2, 64) + "Gi",
			CPUUsage:         cpuUsageStr,
			MemoryUsage:      memUsageStr,
			CPUPercentage:    cpuPercentage,
			MemoryPercentage: memPercentage,
			KubeletVersion:   kubeletVersion,
			Meshnet:          nodeMeshnet,
			Schedulable:      nodeSchedulable(&node),
			VXLANMTU:         nodeMTUs[node.Name],
			Pods:             podCount,
			PodsAllowed:      node.Status.Allocatable.Pods().Value(),
		})
	}

	// The platform MTU above what a node that takes lab pods carries: the
	// links between workers fragment, which is worth a line before any lab.
	if platform, _, err := helpers.PlatformLinkMTU(); err == nil {
		var takers []string
		for _, n := range nodeInfos {
			if n.Schedulable {
				takers = append(takers, n.Name)
			}
		}
		if node, limit := helpers.PlatformMTUFragments(platform, nodeMTUs, takers); node != "" {
			meshnet.Warnings = append(meshnet.Warnings, fmt.Sprintf("Links between workers fragment: %s is %d and %s carries %d without fragmenting.", helpers.LinkMTUEnv, platform, node, limit))
		}
	}

	avgCPU := 0.0
	if sumCPUMilliCap > 0 {
		avgCPU = float64(sumCPUMilliUsed) / float64(sumCPUMilliCap) * 100
	}
	avgMem := 0.0
	if sumMemBytesCap > 0 {
		avgMem = float64(sumMemBytesUsed) / float64(sumMemBytesCap) * 100
	}

	c.JSON(http.StatusOK, ClusterStatusResponse{
		Nodes:               nodeInfos,
		Ready:               readyCount,
		Total:               len(nodes.Items),
		Meshnet:             meshnet,
		AvgCPUPercentage:    avgCPU,
		AvgMemoryPercentage: avgMem,
	})
}

// ─── Detailed single-node view ──────────────────────────────────────────────

type NodeAddress struct {
	Type    string `json:"type"`    // InternalIP / ExternalIP / Hostname / ...
	Address string `json:"address"` // 10.0.0.5 / k8s-worker1.local / ...
}

type NodeCondition struct {
	Type           string `json:"type"`            // Ready / MemoryPressure / DiskPressure / PIDPressure / NetworkUnavailable
	Status         string `json:"status"`          // True / False / Unknown
	Reason         string `json:"reason"`          // KubeletReady / ...
	Message        string `json:"message"`         // Human-readable explanation
	LastTransition string `json:"last_transition"` // RFC3339
}

type NodeTaint struct {
	Key       string `json:"key"`
	Value     string `json:"value,omitempty"`
	Effect    string `json:"effect"` // NoSchedule / PreferNoSchedule / NoExecute
	TimeAdded string `json:"time_added,omitempty"`
}

type NodeResourceQuantity struct {
	CPUMilli    int64 `json:"cpu_milli"`    // millicores
	MemoryBytes int64 `json:"memory_bytes"` // bytes
	Pods        int64 `json:"pods"`
	StorageEph  int64 `json:"storage_ephemeral_bytes"`
}

type NodeOSInfo struct {
	OperatingSystem string `json:"operating_system"` // linux
	Architecture    string `json:"architecture"`     // amd64
	OSImage         string `json:"os_image"`         // Ubuntu 22.04.4 LTS
	KernelVersion   string `json:"kernel_version"`   // 5.15.0-105-generic
}

type NodeVersionsInfo struct {
	KubeletVersion          string `json:"kubelet_version"`           // v1.32.2
	ContainerRuntimeVersion string `json:"container_runtime_version"` // containerd://1.7.20
}

type NodeDetailResponse struct {
	Name              string               `json:"name"`
	Roles             []string             `json:"roles"`
	Status            string               `json:"status"`
	CreationTimestamp string               `json:"creation_timestamp"`
	PodCIDR           string               `json:"pod_cidr"`
	PodCIDRs          []string             `json:"pod_cidrs"`
	Addresses         []NodeAddress        `json:"addresses"`
	OSInfo            NodeOSInfo           `json:"os_info"`
	Versions          NodeVersionsInfo     `json:"versions"`
	Capacity          NodeResourceQuantity `json:"capacity"`
	Allocatable       NodeResourceQuantity `json:"allocatable"`
	Conditions        []NodeCondition      `json:"conditions"`
	Taints            []NodeTaint          `json:"taints"`
	Labels            map[string]string    `json:"labels"`
	Annotations       map[string]string    `json:"annotations"`
	// Live usage, when metrics-server is available. Zero otherwise.
	CPUMilliUsage    int64   `json:"cpu_milli_usage"`
	MemoryBytesUsage int64   `json:"memory_bytes_usage"`
	CPUPercentage    float64 `json:"cpu_percentage"`
	MemoryPercentage float64 `json:"memory_percentage"`
	// Schedulable is false for a node the scheduler keeps lab pods off.
	Schedulable bool `json:"schedulable"`
	// Meshnet reports whether a ready meshnet pod runs on this node:
	// "running", "not-running" or "unknown".
	Meshnet string `json:"meshnet"`
	// MeshnetPod is that pod, when the node has one.
	MeshnetPod *MeshnetPodInfo `json:"meshnet_pod,omitempty"`
	// VXLANMTU is the largest MTU a link from this node to another carries
	// without fragmenting, where KubeNDT Meshnet publishes it.
	VXLANMTU int `json:"vxlan_mtu,omitempty"`
	// Pods is how many pods the node runs, to read against allocatable.pods.
	// Absent when the pods could not be listed.
	Pods *int `json:"pods,omitempty"`
	// PodRanges is how much of each of the node's pod ranges is taken, left
	// out where the cluster's network gives addresses from a pool of its own.
	PodRanges []helpers.PodRange `json:"pod_ranges,omitempty"`
}

func resourceQuantity(rl v1.ResourceList) NodeResourceQuantity {
	q := NodeResourceQuantity{}
	if v, ok := rl[v1.ResourceCPU]; ok {
		q.CPUMilli = v.MilliValue()
	}
	if v, ok := rl[v1.ResourceMemory]; ok {
		q.MemoryBytes = v.Value()
	}
	if v, ok := rl[v1.ResourcePods]; ok {
		q.Pods = v.Value()
	}
	if v, ok := rl[v1.ResourceEphemeralStorage]; ok {
		q.StorageEph = v.Value()
	}
	return q
}

// GetClusterNodeDetail returns the full kubectl-derivable view of a single
// node. No host-network introspection, that would require a privileged
// DaemonSet, intentionally out of scope here.
func GetClusterNodeDetail(c *gin.Context) {
	name := c.Param("name")
	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "node name is required"})
		return
	}

	ctx := c.Request.Context()
	node, err := kubeclient.Clientset.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "node not found: " + err.Error()})
		return
	}

	// Roles (mirror logic from GetClusterStatus so the panel is consistent)
	roles := []string{}
	if _, ok := node.Labels["node-role.kubernetes.io/control-plane"]; ok {
		roles = append(roles, "control-plane")
	}
	if _, ok := node.Labels["node-role.kubernetes.io/master"]; ok {
		roles = append(roles, "master")
	}
	if len(roles) == 0 {
		roles = append(roles, "worker")
	}

	// Status
	status := "NotReady"
	for _, cond := range node.Status.Conditions {
		if cond.Type == v1.NodeReady && cond.Status == v1.ConditionTrue {
			status = "Ready"
			break
		}
	}

	// Addresses
	addresses := []NodeAddress{}
	for _, a := range node.Status.Addresses {
		addresses = append(addresses, NodeAddress{
			Type:    string(a.Type),
			Address: a.Address,
		})
	}

	// Conditions
	conditions := []NodeCondition{}
	for _, c := range node.Status.Conditions {
		conditions = append(conditions, NodeCondition{
			Type:           string(c.Type),
			Status:         string(c.Status),
			Reason:         c.Reason,
			Message:        c.Message,
			LastTransition: c.LastTransitionTime.UTC().Format("2006-01-02T15:04:05Z"),
		})
	}

	// Taints
	taints := []NodeTaint{}
	for _, t := range node.Spec.Taints {
		nt := NodeTaint{
			Key:    t.Key,
			Value:  t.Value,
			Effect: string(t.Effect),
		}
		if t.TimeAdded != nil {
			nt.TimeAdded = t.TimeAdded.UTC().Format("2006-01-02T15:04:05Z")
		}
		taints = append(taints, nt)
	}

	// Live usage (best-effort, optional)
	var cpuMilliUsage, memBytesUsage int64
	var cpuPct, memPct float64
	if metricsMap := fetchNodeMetrics(ctx); metricsMap != nil {
		if nm, ok := metricsMap[node.Name]; ok {
			cpuMilliUsage = nm.cpuMilli
			memBytesUsage = nm.memBytes
			if cpuCap := node.Status.Capacity.Cpu().MilliValue(); cpuCap > 0 {
				cpuPct = float64(nm.cpuMilli) / float64(cpuCap) * 100
			}
			if memCap := node.Status.Capacity.Memory().Value(); memCap > 0 {
				memPct = float64(nm.memBytes) / float64(memCap) * 100
			}
		}
	}

	meshnetStatus := detectMeshnet(ctx)
	meshnetState, meshnetPod := meshnetOnNode(ctx, node.Name, meshnetStatus)
	vxlanMTU := 0
	if meshnetStatus.Flavour == helpers.MeshnetFork {
		vxlanMTU = helpers.NodeLinkMTUs(meshnetStatus.Namespace)[node.Name]
	}

	var podCount *int
	var podRanges []helpers.PodRange
	if pods, err := kubeclient.Clientset.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{FieldSelector: "spec.nodeName=" + node.Name}); err == nil {
		n, ranges := helpers.NodePodRanges(node.Spec.PodCIDRs, pods.Items)
		podCount, podRanges = &n, ranges
	} else {
		applog.Warnf("Could not list the pods of node %s: %v", node.Name, err)
	}

	resp := NodeDetailResponse{
		Name:              node.Name,
		Roles:             roles,
		Status:            status,
		CreationTimestamp: node.CreationTimestamp.UTC().Format("2006-01-02T15:04:05Z"),
		PodCIDR:           node.Spec.PodCIDR,
		PodCIDRs:          node.Spec.PodCIDRs,
		Addresses:         addresses,
		OSInfo: NodeOSInfo{
			OperatingSystem: node.Status.NodeInfo.OperatingSystem,
			Architecture:    node.Status.NodeInfo.Architecture,
			OSImage:         node.Status.NodeInfo.OSImage,
			KernelVersion:   node.Status.NodeInfo.KernelVersion,
		},
		Versions: NodeVersionsInfo{
			KubeletVersion:          node.Status.NodeInfo.KubeletVersion,
			ContainerRuntimeVersion: node.Status.NodeInfo.ContainerRuntimeVersion,
		},
		Capacity:         resourceQuantity(node.Status.Capacity),
		Allocatable:      resourceQuantity(node.Status.Allocatable),
		Conditions:       conditions,
		Taints:           taints,
		Labels:           node.Labels,
		Annotations:      node.Annotations,
		CPUMilliUsage:    cpuMilliUsage,
		MemoryBytesUsage: memBytesUsage,
		CPUPercentage:    cpuPct,
		MemoryPercentage: memPct,
		Schedulable:      nodeSchedulable(node),
		Meshnet:          meshnetState,
		MeshnetPod:       meshnetPod,
		VXLANMTU:         vxlanMTU,
		Pods:             podCount,
		PodRanges:        podRanges,
	}

	c.JSON(http.StatusOK, resp)
}
