package handlers

import (
	"encoding/json"
	"fmt"
	drivers_meta "kubendt/drivers/meta"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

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
		log.Printf("Error fetching pods: %v", err)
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
			"liveLinks": helpers.DriverTakesLinksLive(pod.Labels["kubendt/driver"], helpers.IsGuestVM(pod.Labels)),
			"namespace": pod.Namespace,
			"image":     pod.Spec.Containers[0].Image,
			"node":      pod.Spec.NodeName,
			"status":    status,
			"createdAt": createdAt.Format("2006-01-02 15:04:05"),
			"uptime": fmt.Sprintf("%d days, %d hours, %d minutes",
				int(uptime.Hours())/24, int(uptime.Hours())%24, int(uptime.Minutes())%60),
		}
		podList = append(podList, podInfo)
	}

	c.JSON(http.StatusOK, gin.H{"pods": podList})
}

func RestartPod(c *gin.Context) {
	requestStart := time.Now()
	namespace := c.Param("namespace")
	podRef := c.Param("podName")
	podName, err := helpers.ResolvePodReference(namespace, podRef)
	if err != nil {
		log.Printf("❌ Invalid pod reference '%s': %v", podRef, err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	nudgePodAndTopology := func(phase, target string) {
		if err := helpers.NudgePodReconcile(namespace, target); err != nil {
			log.Printf("⚠️ Restart %s-heal: could not nudge Pod '%s': %v", phase, target, err)
		} else {
			log.Printf("ℹ️ Restart %s-heal: nudged Pod '%s'", phase, target)
		}

		if err := helpers.NudgeTopologyReconcile(namespace, target); err != nil {
			log.Printf("⚠️ Restart %s-heal: could not nudge Topology '%s': %v", phase, target, err)
		} else {
			log.Printf("ℹ️ Restart %s-heal: nudged Topology '%s'", phase, target)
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
		log.Printf("⚠️ Restart: %v", err)
	}

	err = helpers.RestartPod(namespace, podName, forkPath)
	if err != nil {
		if strings.Contains(err.Error(), "no pertenece a un StatefulSet") {
			log.Printf("⚠️ %v", err)
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		} else if strings.Contains(err.Error(), "not found") {
			log.Printf("❌ %v", err)
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		} else {
			log.Printf("❌ Error restarting pod %s: %v", podName, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not restart pod"})
		}
		return
	}

	// RestartPod returns right after the delete call, so this is when the
	// old pod was asked to go.
	deleteIssued := time.Since(requestStart)
	waitAt := time.Now()

	// After manual restart, run only soft-heal nudges (no hard heal / extra restarts).
	timelines, waitErr := helpers.WaitForPodsReadyTimeline(namespace, []string{podName}, requestStart)
	if waitErr != nil {
		// A replay against a node still coming up fails and prunes the very
		// history it should restore, so it waits for the next restart. The
		// neighbours' ends were recreated with the pod whatever its state, so
		// they get their wiring back now, or a QEMU peer's links stay dead.
		log.Printf("⚠️ Pod '%s' restarted but not Ready in time, its configuration was not replayed: %v", podName, waitErr)
		if !forkPath {
			helpers.ReapplyPeerInterfaceState(namespace, []string{podName}, nil)
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("pod %s restarted but was not Ready in time, so its configuration was not replayed; restart it again once it is Ready: %v", podName, waitErr)})
		return
	}
	waitDur := time.Since(waitAt)
	podRestartDur := time.Since(startedAt)
	mtuAt := time.Now()

	// The pod and the ends its neighbours face came back at the kernel's
	// defaults and with one address per end: the pass writes the platform
	// MTU and the declared extra addresses before the replay, so a replayed
	// route or address action finds them in place. With KubeNDT Meshnet the
	// daemon gave them from the declarations, and the pass does the guests.
	mtuPass, mtuErr := helpers.LinkPass(namespace, nil, nil, forkPath)
	if mtuErr != nil {
		log.Printf("❌ MTU pass after restarting %s/%s: %v", namespace, podName, mtuErr)
		c.JSON(http.StatusInternalServerError, gin.H{"error": mtuErr.Error()})
		return
	}
	mtuDur := time.Since(mtuAt)
	replayAt := time.Now()

	replayStats, replayErr := helpers.ReplayDriverOperationsForPodWithStats(namespace, podName, helpers.DeclaredEndsOnPath(namespace, forkPath)[podName])
	if replayErr != nil {
		log.Printf("❌ Pod %s restarted but failed to replay persisted operations: %v", podName, replayErr)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":   "Pod restarted but failed to replay persisted driver operations",
			"details": replayErr.Error(),
			"replay":  replayStats,
		})
		return
	}
	replayDur := time.Since(replayAt)
	// On the stock Meshnet the neighbours' interfaces facing this pod were
	// recreated too. Timed apart from the pod's own replay: it is the
	// neighbours' recovery cost.
	peerReplayAt := time.Now()
	var peerStats helpers.PeerReplayStats
	if !forkPath {
		peerStats = helpers.ReapplyPeerInterfaceState(namespace, []string{podName}, nil)
	}
	peerReplayDur := time.Since(peerReplayAt)

	nudgePodAndTopology("soft", podName)

	log.Printf("✅ Pod %s restarted successfully in namespace %s", podName, namespace)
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
		log.Printf("❌ Invalid pod reference '%s': %v", podRef, err)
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
			log.Printf("⚠️ scope=topology: could not read Topology interfaces for %s/%s: %v (returning all)", namespace, pod, terr)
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
					log.Printf("⚠️ EffectiveSingleInterfaceInspector failed for %s/%s intf=%s: %v, falling back", namespace, pod, requestedIntf, inspErr)
				} else {
					c.JSON(http.StatusOK, gin.H{"interfaces": []map[string]string{entry}})
					return
				}
			}
		}

		if inspector, ok := drv.(drivers_meta.EffectiveInterfaceInspector); ok {
			result, inspErr := inspector.GetEffectiveInterfaces(namespace, pod)
			if inspErr != nil {
				log.Printf("⚠️ EffectiveInterfaceInspector failed for %s/%s: %v, falling back to ip a", namespace, pod, inspErr)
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
		log.Printf("❌ Error fetching pod interfaces '%s': %v", pod, err)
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
