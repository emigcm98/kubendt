package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	drivers_meta "kubendt/drivers/meta"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"kubendt/applog"
	"kubendt/helpers"
	"kubendt/kubeclient"
	"kubendt/types"

	"github.com/gin-gonic/gin"

	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func ListPods(c *gin.Context) {
	namespace := c.Param("namespace")

	pods, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(c.Request.Context(), metav1.ListOptions{})
	if err != nil {
		applog.Errorf("Error fetching pods: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// First, count replicas by baseName
	replicaCountMap := make(map[string]int)
	for _, pod := range pods.Items {
		parts := strings.Split(pod.Name, "-")
		if len(parts) >= 2 {
			base := strings.Join(parts[:len(parts)-1], "-")
			replicaCountMap[base]++
		}
	}

	// A backend whose role cannot list Services yet still lists the pods.
	exposed, err := helpers.ExposedPorts(namespace)
	if err != nil {
		applog.Debugf("%v", err)
	}

	var podList []map[string]interface{}
	for _, pod := range pods.Items {
		createdAt := pod.CreationTimestamp.Time
		uptime := time.Since(createdAt)

		status := string(pod.Status.Phase)
		if pod.DeletionTimestamp != nil {
			status = "Terminating"
		} else {
			_, detailedStatus := helpers.GetPodStatus(&pod)
			switch detailedStatus {
			case "running-not-ready", "container-not-ready":
				status = detailedStatus
			}
		}

		name := pod.Name
		baseName := name
		replicaIndex := 0
		replicaCount := 1

		parts := strings.Split(name, "-")
		if len(parts) >= 2 {
			base := strings.Join(parts[:len(parts)-1], "-")
			indexPart := parts[len(parts)-1]
			if idx, err := strconv.Atoi(indexPart); err == nil {
				baseName = base
				replicaIndex = idx
				replicaCount = replicaCountMap[base]
			}
		}

		podInfo := map[string]interface{}{
			"name":         name,
			"baseName":     baseName,
			"replicaIndex": replicaIndex,
			"replicaCount": replicaCount,
			"type":         pod.Labels["kubendt/type"],
			"driver":       pod.Labels["kubendt/driver"],
			// Whether this node has an IP stack to send from (trace, throughput).
			"l3capable": helpers.DriverIsL3Capable(pod.Labels["kubendt/driver"]),
			// The tools this node offers, from its driver; the menus show the
			// rest dimmed.
			"tools": helpers.PodTools(&pod),
			// The shells this node offers, mode and label, the pod shell first.
			"shells":  helpers.PodShells(&pod),
			"runtime": helpers.RuntimeOf(pod.Labels),
			// Whether a link added or removed reaches it running, or recreates it.
			"liveLinks": helpers.PodTakesLinksLive(&pod),
			"namespace": pod.Namespace,
			"image":     pod.Spec.Containers[0].Image,
			"node":      pod.Spec.NodeName,
			"status":    status,
			"createdAt": createdAt.Format("2006-01-02 15:04:05"),
			"uptime": fmt.Sprintf("%d days, %d hours, %d minutes",
				int(uptime.Hours())/24, int(uptime.Hours())%24, int(uptime.Minutes())%60),
		}
		// How its driver wants a link's interface named, when it says.
		if naming := interfaceNaming(helpers.DriverInterfaceNaming(pod.Labels["kubendt/driver"])); naming != nil {
			podInfo["ifaceNames"] = naming
		}
		// Whether its configuration is being put back, or could not be.
		switch state, _ := helpers.StampOf(&pod); state {
		case helpers.PodStampApplying:
			podInfo["recovery"] = "recovering"
		case helpers.PodStampFailed:
			podInfo["recovery"] = "failed"
			if why := pod.Annotations[helpers.RecoveryErrorAnnotation]; why != "" {
				podInfo["recoveryError"] = why
			}
		}
		if ports := exposed[name]; len(ports) > 0 {
			for i := range ports {
				ports[i].Host = pod.Status.HostIP
			}
			podInfo["exposed"] = ports
		}
		podList = append(podList, podInfo)
	}

	// exposePorts tells the panel whether this account may open one.
	c.JSON(http.StatusOK, gin.H{"pods": podList, "exposePorts": mayExpose(c) == nil && mayEdit(c, namespace)})
}

func RestartPod(c *gin.Context) {
	requestStart := time.Now()
	namespace := c.Param("namespace")
	podRef := c.Param("podName")
	podName, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		applog.Errorf("Invalid pod reference '%s': %v", podRef, err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// One hand at a time on a pod: a second Restart, or the recovery of a pod
	// Kubernetes recreated, waits for this one.
	claim, claimed, err := helpers.AcquirePodClaim(namespace, podName, "restart")
	if err != nil {
		applog.Errorf("Error claiming pod %s/%s: %v", namespace, podName, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not claim the pod for the restart"})
		return
	}
	if !claimed {
		c.JSON(http.StatusConflict, gin.H{
			"error":             fmt.Sprintf("Pod '%s' already has a %s in progress", podName, claim.OperationType),
			"current_operation": claim.OperationType,
			"started_at":        claim.StartedAt,
		})
		return
	}
	defer func() {
		if err := helpers.ReleasePodClaim(namespace, podName); err != nil {
			applog.Warnf("Could not release the claim on %s/%s: %v", namespace, podName, err)
		}
	}()

	nudgePodAndTopology := func(phase, target string) {
		if err := helpers.NudgePodReconcile(namespace, target); err != nil {
			applog.Warnf("Restart %s-heal: could not nudge Pod '%s': %v", phase, target, err)
		} else {
			applog.Debugf("Restart %s-heal: nudged Pod '%s'", phase, target)
		}

		if err := helpers.NudgeTopologyReconcile(namespace, target); err != nil {
			applog.Warnf("Restart %s-heal: could not nudge Topology '%s': %v", phase, target, err)
		} else {
			applog.Debugf("Restart %s-heal: nudged Topology '%s'", phase, target)
		}
	}

	// With KubeNDT Meshnet the neighbours keep their ends, and what they carry,
	// while the pod is gone, so nothing is done to them before or after.
	meshnet, _ := fullMeshnetStatus(c.Request.Context())
	forkPath := meshnet.Path == helpers.MeshnetPathFork

	startedAt := time.Now()

	// The daemon gives the new pod's ends what their Topology declares, so a
	// lab deployed before the declarations has them written first. On the
	// stock path forced on such a cluster the shaping goes back to the pods,
	// this one getting it from its replay.
	if _, err := placeShaping(namespace, meshnet, map[string]bool{podName: true}); err != nil {
		applog.Warnf("Restart: %v", err)
	}

	err = helpers.RestartPod(namespace, podName, forkPath)
	if err != nil {
		if errors.Is(err, helpers.ErrPodNotRestartable) {
			applog.Warnf("%v", err)
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error(), "code": "POD_NOT_RESTARTABLE"})
		} else if errors.Is(err, helpers.ErrPodNotFound) {
			applog.Warnf("%v", err)
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			applog.Errorf("Error restarting pod %s: %v", podName, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not restart pod"})
		}
		return
	}

	// RestartPod returns right after the delete call, so this is when the
	// old pod was asked to go.
	deleteIssued := time.Since(requestStart)
	untilDeleted := time.Since(startedAt)

	// What follows is the same whoever made the old pod go.
	rec, recErr := helpers.RecoverPod(namespace, podName, forkPath, requestStart)
	if recErr != nil {
		switch recErr.Stage {
		case helpers.RecoverStageWait:
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("pod %s restarted but was not Ready in time, so its configuration was not replayed; restart it again once it is Ready: %v", podName, recErr.Err)})
		case helpers.RecoverStageMTU:
			applog.Errorf("MTU pass after restarting %s/%s: %v", namespace, podName, recErr.Err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": recErr.Error()})
		default:
			applog.Errorf("Pod %s restarted but failed to replay persisted operations: %v", podName, recErr.Err)
			c.JSON(http.StatusInternalServerError, gin.H{
				"error":   "Pod restarted but failed to replay persisted driver operations",
				"details": recErr.Error(),
				"replay":  rec.Replay,
			})
		}
		return
	}
	waitDur, mtuDur, replayDur, peerReplayDur := rec.WaitDur, rec.MTUDur, rec.ReplayDur, rec.PeerReplayDur
	podRestartDur := untilDeleted + waitDur
	timelines, mtuPass, replayStats, peerStats := rec.Timelines, rec.MTUPass, rec.Replay, rec.Peers

	nudgePodAndTopology("soft", podName)

	applog.Infof("Pod %s restarted successfully in namespace %s", podName, namespace)
	c.JSON(http.StatusOK, gin.H{
		"message":             fmt.Sprintf("Pod %s restarted successfully", podName),
		"replayed_operations": replayStats.Replayed,
		"replay":              replayStats,
		"peer_replay":         peerStats,
		"meshnet_path":        meshnet.Path,
		"link_mtu":            mtuPass,
		"warnings":            mtuPass.Warnings,
		"took_time": gin.H{
			"total":       fmt.Sprintf("%.2fs", time.Since(startedAt).Seconds()),
			"pod_restart": fmt.Sprintf("%.2fs", podRestartDur.Seconds()),
			"replay":      fmt.Sprintf("%.2fs", replayDur.Seconds()),
			"peer_replay": fmt.Sprintf("%.2fs", peerReplayDur.Seconds()),
		},
		"timeline": helpers.BuildOperationTimeline(requestStart, timelines,
			map[string]int64{podName: deleteIssued.Milliseconds()},
			types.BackendPhasesMs{
				Prepare:    helpers.MsPtr(deleteIssued),
				WaitReady:  helpers.MsPtr(waitDur),
				Replay:     helpers.MsPtr(replayDur),
				PeerReplay: helpers.MsPtr(peerReplayDur),
				MTU:        helpers.MsPtr(mtuDur),
			}),
	})
}

func GetInterfacesFromPod(c *gin.Context) {
	podRef := c.Param("podName")
	namespace := c.Param("namespace")
	requestedIntf := strings.TrimSpace(c.Query("intf"))
	pod, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		applog.Errorf("Invalid pod reference '%s': %v", podRef, err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Full-list requests are topology-scoped by default: the result is restricted
	// to the interfaces declared in the pod's Topology CRD (its link endpoints),
	// dropping the primary CNI iface, loopback and config-created devices like OVS
	// bridges. Use ?scope=all for the raw kernel list. Single-interface lookups
	// (?intf=) are never scoped (and never read the CRD). Fail open: if the
	// topology set can't be read, return the full list rather than nothing.
	topoScope := requestedIntf == "" && c.Query("scope") != "all"
	var topoSet map[string]bool
	if topoScope {
		if s, terr := helpers.GetTopologyInterfaceSetForPod(namespace, pod); terr != nil {
			applog.Warnf("scope=topology: could not read Topology interfaces for %s/%s: %v (returning all)", namespace, pod, terr)
			topoScope = false
		} else {
			topoSet = s
		}
	}
	filterScope := func(list []map[string]string) []map[string]string {
		if !topoScope || topoSet == nil {
			return list
		}
		out := make([]map[string]string, 0, len(list))
		for _, it := range list {
			if topoSet[it["interface"]] {
				out = append(out, it)
			}
		}
		return out
	}

	// Use driver-aware interface inspection when the driver supports it.
	// This gives guest-level interface names, IPs, and MACs instead of the pod-level
	// "ip a" view. Falls back to the standard path if the driver doesn't implement
	// EffectiveInterfaceInspector or if the inspection fails.
	if drv, drvErr := helpers.GetDriverForPod(namespace, pod); drvErr == nil {
		if requestedIntf != "" {
			if singleInspector, ok := drv.(drivers_meta.EffectiveSingleInterfaceInspector); ok {
				entry, inspErr := singleInspector.GetEffectiveInterface(namespace, pod, requestedIntf)
				if inspErr != nil {
					applog.Warnf("EffectiveSingleInterfaceInspector failed for %s/%s intf=%s: %v, falling back", namespace, pod, requestedIntf, inspErr)
				} else {
					c.JSON(http.StatusOK, gin.H{"interfaces": []map[string]string{entry}})
					return
				}
			}
		}

		if inspector, ok := drv.(drivers_meta.EffectiveInterfaceInspector); ok {
			result, inspErr := inspector.GetEffectiveInterfaces(namespace, pod)
			if inspErr != nil {
				applog.Warnf("EffectiveInterfaceInspector failed for %s/%s: %v, falling back to ip a", namespace, pod, inspErr)
			} else {
				if requestedIntf != "" {
					filtered := make([]map[string]string, 0, 1)
					for _, it := range result {
						if it["interface"] == requestedIntf {
							filtered = append(filtered, it)
							break
						}
					}
					c.JSON(http.StatusOK, gin.H{"interfaces": filtered})
					return
				}
				c.JSON(http.StatusOK, gin.H{"interfaces": filterScope(result)})
				return
			}
		}
	}

	result, err := helpers.GetInterfacesFromPod(pod, namespace)
	if err != nil {
		applog.Errorf("Error fetching pod interfaces '%s': %v", pod, err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error": fmt.Sprintf("Error fetching interfaces: %v", err),
		})
		return
	}

	if requestedIntf != "" {
		filtered := make([]map[string]string, 0, 1)
		for _, it := range result {
			if it["interface"] == requestedIntf {
				filtered = append(filtered, it)
				break
			}
		}
		result = filtered
	}

	c.JSON(http.StatusOK, gin.H{
		"interfaces": filterScope(result),
	})
}

func ShowQdisc(c *gin.Context) {
	namespace := c.Param("namespace")
	podRef := c.Param("podName")
	iface := c.Param("interface")
	podName, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	state, err := helpers.ReadQdisc(namespace, podName, iface)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"interface": iface,
		"tcparams":  state,
	})
}

// ShowPodQdiscs returns the shaping state of every interface of a pod with a
// single tc exec, for the views that show all of them at once.
func ShowPodQdiscs(c *gin.Context) {
	namespace := c.Param("namespace")
	podRef := c.Param("podName")
	podName, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	states, err := helpers.ReadPodQdiscs(namespace, podName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"pod":        podName,
		"interfaces": states,
	})
}

// GetPodInterfaceCounters returns the kernel counters of every data interface
// of a pod, read on demand by the panels that show traffic.
func GetPodInterfaceCounters(c *gin.Context) {
	namespace := c.Param("namespace")
	podName, err := helpers.ResolvePodReference(namespace, c.Param("podName"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	counters, err := helpers.ReadInterfaceCounters(namespace, podName)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, counters)
}

// GetPodMetrics returns CPU and memory usage for a single pod via the metrics-server API.
// Returns {"available": false} with HTTP 503 if metrics-server is not installed.
func GetPodMetrics(c *gin.Context) {
	namespace := c.Param("namespace")
	podRef := c.Param("podName")
	podName, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	rawBody, err := kubeclient.Clientset.RESTClient().Get().
		AbsPath(fmt.Sprintf("/apis/metrics.k8s.io/v1beta1/namespaces/%s/pods/%s", namespace, podName)).
		DoRaw(c.Request.Context())

	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"available": false,
			"error":     "metrics-server not available or not installed",
		})
		return
	}

	var metricsData map[string]interface{}
	if jsonErr := json.Unmarshal(rawBody, &metricsData); jsonErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"available": false, "error": "failed to parse metrics response"})
		return
	}

	containers, _ := metricsData["containers"].([]interface{})
	cpuMilli := int64(0)
	memBytes := int64(0)

	for _, ct := range containers {
		ctMap, ok := ct.(map[string]interface{})
		if !ok {
			continue
		}
		usage, ok := ctMap["usage"].(map[string]interface{})
		if !ok {
			continue
		}
		if cpuStr, ok := usage["cpu"].(string); ok {
			q, perr := resource.ParseQuantity(cpuStr)
			if perr == nil {
				cpuMilli += q.MilliValue()
			}
		}
		if memStr, ok := usage["memory"].(string); ok {
			q, perr := resource.ParseQuantity(memStr)
			if perr == nil {
				memBytes += q.Value()
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"available":    true,
		"pod":          podName,
		"cpu_milli":    cpuMilli,
		"memory_bytes": memBytes,
		"memory_mib":   memBytes / (1024 * 1024),
	})
}

// GetNamespaceMetrics returns CPU and memory usage for every pod in a namespace,
// both per-pod and aggregated, via the metrics-server API.
// Returns {"available": false} with HTTP 503 if metrics-server is not installed.
func GetNamespaceMetrics(c *gin.Context) {
	namespace := c.Param("namespace")

	rawBody, err := kubeclient.Clientset.RESTClient().Get().
		AbsPath(fmt.Sprintf("/apis/metrics.k8s.io/v1beta1/namespaces/%s/pods", namespace)).
		DoRaw(c.Request.Context())

	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{
			"available": false,
			"error":     "metrics-server not available or not installed",
		})
		return
	}

	var list struct {
		Items []map[string]interface{} `json:"items"`
	}
	if jsonErr := json.Unmarshal(rawBody, &list); jsonErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"available": false, "error": "failed to parse metrics response"})
		return
	}

	pods := make([]types.NamespacePodMetrics, 0, len(list.Items))
	var totalCPUMilli, totalMemBytes int64

	for _, item := range list.Items {
		podName := ""
		if meta, ok := item["metadata"].(map[string]interface{}); ok {
			if name, ok := meta["name"].(string); ok {
				podName = name
			}
		}

		containers, _ := item["containers"].([]interface{})
		var cpuMilli, memBytes int64
		for _, ct := range containers {
			ctMap, ok := ct.(map[string]interface{})
			if !ok {
				continue
			}
			usage, ok := ctMap["usage"].(map[string]interface{})
			if !ok {
				continue
			}
			if cpuStr, ok := usage["cpu"].(string); ok {
				if q, perr := resource.ParseQuantity(cpuStr); perr == nil {
					cpuMilli += q.MilliValue()
				}
			}
			if memStr, ok := usage["memory"].(string); ok {
				if q, perr := resource.ParseQuantity(memStr); perr == nil {
					memBytes += q.Value()
				}
			}
		}

		pods = append(pods, types.NamespacePodMetrics{
			Pod:         podName,
			CPUMilli:    cpuMilli,
			MemoryBytes: memBytes,
			MemoryMiB:   memBytes / (1024 * 1024),
		})
		totalCPUMilli += cpuMilli
		totalMemBytes += memBytes
	}

	// Deterministic ordering by pod name for stable output.
	sort.Slice(pods, func(i, j int) bool { return pods[i].Pod < pods[j].Pod })

	c.JSON(http.StatusOK, types.NamespaceMetricsResponse{
		Available:        true,
		Namespace:        namespace,
		PodCount:         len(pods),
		Pods:             pods,
		TotalCPUMilli:    totalCPUMilli,
		TotalMemoryBytes: totalMemBytes,
		TotalMemoryMiB:   totalMemBytes / (1024 * 1024),
	})
}
