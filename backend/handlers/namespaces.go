package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"net/http"
	"time"

	"kubendt/applog"
	"kubendt/auth"
	"kubendt/helpers"
	"kubendt/kubeclient"
	"kubendt/types"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

// ListNamespaces lists the KubeNDT namespaces the account may see.
func ListNamespaces(c *gin.Context) {

	namespaces, err := kubeclient.Clientset.CoreV1().Namespaces().List(c.Request.Context(), metav1.ListOptions{
		LabelSelector: "kubendt/enabled=true",
	})
	if err != nil {
		applog.Errorf("Error fetching namespaces: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Without the cluster-wide lists each namespace is asked on its own, and
	// the counts are left out.
	sizes, err := helpers.LabSizes(c.Request.Context())
	if err != nil {
		applog.Warnf("Could not size the labs at once: %v", err)
	}

	// Admins see every namespace; an account sees the ones it owns or is a
	// guest of, with its level in each.
	p := PrincipalOf(c)
	namespaceList := []gin.H{}
	for _, namespace := range namespaces.Items {
		access := helpers.ParseNamespaceAccess(&namespace)
		level := helpers.LevelOf(access, p)
		if level == "" {
			continue
		}
		createdAt := namespace.CreationTimestamp.Time
		uptime := time.Since(createdAt)

		status := string(namespace.Status.Phase)
		if namespace.DeletionTimestamp != nil {
			status = "Terminating"
		}

		size := &helpers.LabSize{}
		if sizes != nil {
			if s := sizes[namespace.Name]; s != nil {
				size = s
			}
		} else if has, err := helpers.NamespaceHasTopology(namespace.Name); err != nil {
			applog.Warnf("Could not sync topology state for '%s': %v", namespace.Name, err)
		} else {
			size.HasTopology = has
		}

		namespaceList = append(namespaceList, gin.H{
			"name":      namespace.Name,
			"status":    status,
			"createdAt": createdAt.Format("2006-01-02 15:04:05"),
			"uptime": fmt.Sprintf("%d days, %d hours, %d minutes",
				int(uptime.Hours())/24, int(uptime.Hours())%24, int(uptime.Minutes())%60),
			"created":      createdAt.UTC().Format(time.RFC3339),
			"has_topology": size.HasTopology,
			"pods":         size.Pods,
			"links":        size.Links,
			"owner":        access.Owner,
			"guests":       access.Guests,
			"level":        level,
		})
	}

	c.JSON(http.StatusOK, gin.H{"namespaces": namespaceList})
}

// Names the frontend routes as pages of its own: a namespace called like
// one could never be opened. The list grows with the pages.
var reservedNamespaceNames = map[string]bool{"drivers": true, "users": true, "state": true, "cluster": true, "profile": true, "settings": true}

func CreateNamespace(c *gin.Context) {
	var request types.CreateNamespaceRequest

	if err := c.ShouldBindJSON(&request); err != nil {
		applog.Errorf("Invalid JSON in the request: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid JSON format"})
		return
	}

	namespace := request.Namespace
	if reservedNamespaceNames[namespace] {
		c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("'%s' is a page of the UI, choose another name", namespace)})
		return
	}

	// Its external network is an admin's to say, here as after.
	p := PrincipalOf(c)
	if request.External != nil && auth.Enabled() && (p == nil || !p.IsAdmin()) {
		c.JSON(http.StatusForbidden, gin.H{"error": "The external network of a namespace is an admin's to set.", "code": "FORBIDDEN"})
		return
	}
	owner := ""
	if p != nil {
		owner = p.Identity
		if err := helpers.CheckNamespaceQuota(owner); err != nil {
			if errors.Is(err, helpers.ErrQuotaExceeded) {
				c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "QUOTA_EXCEEDED"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	if request.Guests == nil {
		request.Guests = map[string]string{}
	}
	if guestsRefused(c, owner, request.Guests) {
		return
	}
	err := helpers.CreateNamespace(namespace, helpers.NamespaceStart{Owner: owner, Guests: request.Guests,
		External: request.External, Configuration: request.Configuration})
	if err != nil {
		switch {
		case errors.Is(err, helpers.ErrNamespaceHasResources):
			applog.Infof("Namespace '%s' already exists and contains resources", namespace)
			c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("Namespace '%s' already exists and contains resources. Choose a different name or open the existing one.", namespace)})
			return
		case errors.Is(err, helpers.ErrNamespaceExistsEmpty):
			applog.Infof("Namespace '%s' already exists (empty)", namespace)
			c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("Namespace '%s' already exists. Choose a different name.", namespace)})
			return
		default:
			applog.Errorf("Error creating or validating namespace '%s': %v", namespace, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Could not create or verify namespace %s", namespace)})
			return
		}
	}

	applog.Infof("Namespace '%s' created successfully", namespace)
	c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("Namespace %s created successfully", namespace)})
}

// DeleteNamespace elimina un namespace y todos sus recursos
func DeleteNamespace(c *gin.Context) {
	namespace := c.Param("namespace")

	deletePositions := c.Query("deletePositions") == "true"
	deleteFiles := c.Query("deleteFiles") == "true"

	err := helpers.DeleteNamespace(namespace, deletePositions, deleteFiles)
	if err != nil {
		switch {
		case strings.Contains(err.Error(), "not found"):
			applog.Errorf("Namespace '%s' does not exist", namespace)
			c.JSON(http.StatusNotFound, gin.H{"error": fmt.Sprintf("Namespace %s does not exist", namespace)})
			return
		case strings.Contains(err.Error(), "does not have the label"):
			applog.Warnf("Namespace '%s' cannot be deleted because it was not created by KubeNDT", namespace)
			c.JSON(http.StatusForbidden, gin.H{"error": fmt.Sprintf("Namespace %s cannot be deleted: it was not created by KubeNDT", namespace)})
			return
		case strings.Contains(err.Error(), "deleting positions"):
			applog.Warnf("Could not delete positions for '%s' in database", namespace)
		default:
			applog.Errorf("Error deleting namespace '%s': %v", namespace, err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Could not delete namespace %s", namespace)})
			return
		}
	}

	applog.Infof("Namespace '%s' deleted successfully", namespace)
	c.JSON(http.StatusOK, gin.H{"message": fmt.Sprintf("Namespace %s deleted successfully", namespace)})
}

func GetInterfacesInNamespace(c *gin.Context) {
	namespace := c.Param("namespace")
	interfaces, err := helpers.GetInterfacesInNamespace(namespace)
	if err != nil {
		applog.Errorf("Error fetching interfaces for namespace '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not retrieve interfaces information"})
		return
	}
	c.JSON(http.StatusOK, interfaces)
}

// GetNamespaceOperation returns the in-progress operation lock of a namespace
// and who is editing it, each null when there is none. It reads two Leases, so
// the UI can poll it to reflect a running deploy/modify/clear or another's edit
// without hitting the heavy topology endpoints.
func GetNamespaceOperation(c *gin.Context) {
	namespace := c.Param("namespace")
	lock, err := helpers.GetNamespaceOperationLock(namespace)
	if err != nil {
		applog.Warnf("Could not read operation lock for '%s': %v", namespace, err)
		lock = nil
	}
	c.JSON(http.StatusOK, gin.H{"operation_lock": lock, "edit_lock": editShown(c, namespace)})
}

func GetNamespaceSummary(c *gin.Context) {
	startedAt := time.Now()
	namespace := c.Param("namespace")

	if err := helpers.ValidateNamespaceEnabled(namespace); err != nil {
		applog.Errorf("Invalid namespace: %v", err)
		switch {
		case strings.Contains(err.Error(), "does not exist"):
			c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		case strings.Contains(err.Error(), "is not enabled for KubeNDT"):
			c.JSON(http.StatusForbidden, gin.H{"error": err.Error()})
		default:
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		}
		return
	}

	ctx := c.Request.Context()
	nsObj, err := kubeclient.Clientset.CoreV1().Namespaces().Get(ctx, namespace, metav1.GetOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Could not retrieve namespace '%s'", namespace)})
		return
	}

	podList, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not fetch pods"})
		return
	}

	stsList, err := kubeclient.Clientset.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not fetch statefulsets"})
		return
	}

	gvr := schema.GroupVersionResource{Group: "networkop.co.uk", Version: "v1beta1", Resource: "topologies"}
	topologyList, err := kubeclient.DynamicClient.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not fetch topologies"})
		return
	}

	links, err := helpers.BuildLinksFromTopologyCRDs(namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not build links from topologies"})
		return
	}

	hasTopology, err := helpers.NamespaceHasTopology(namespace)
	if err != nil {
		applog.Warnf("Could not read the topology state of '%s': %v", namespace, err)
		hasTopology = len(stsList.Items) > 0 || len(topologyList.Items) > 0
	}

	operationLock, err := helpers.GetNamespaceOperationLock(namespace)
	if err != nil {
		applog.Warnf("Could not read operation lock for '%s': %v", namespace, err)
	}

	history, err := helpers.ListDriverOperationsForNamespace(namespace)
	if err != nil {
		applog.Warnf("Could not read driver operation history for '%s': %v", namespace, err)
		history = nil
	}

	nodeTypeCounts := map[string]int{}
	driverCounts := map[string]int{}
	runtimeCounts := map[string]int{}
	replicasTotal := 0

	for _, sts := range stsList.Items {
		replicas := 1
		if sts.Spec.Replicas != nil {
			replicas = int(*sts.Spec.Replicas)
		}
		replicasTotal += replicas

		nodeType := sts.Spec.Template.Labels["kubendt/type"]
		if nodeType == "" {
			nodeType = "unknown"
		}
		nodeTypeCounts[nodeType] += replicas

		driver := sts.Spec.Template.Labels["kubendt/driver"]
		if driver == "" {
			driver = "unknown"
		}
		driverCounts[driver] += replicas

		// The summary counts "container" and "qemu", its own names since v1.1.
		runtime := "container"
		if helpers.IsGuestVM(sts.Spec.Template.Labels) {
			runtime = helpers.RuntimeLabelQEMU
		}
		runtimeCounts[runtime] += replicas
	}

	podPhaseCounts := map[string]int{}
	podsReady := 0
	podsRunning := 0
	podsRestarting := 0

	for _, pod := range podList.Items {
		phase := string(pod.Status.Phase)
		if phase == "" {
			phase = "Unknown"
		}
		podPhaseCounts[phase]++

		if pod.Status.Phase == "Running" {
			podsRunning++
		}

		ready := false
		for _, cond := range pod.Status.Conditions {
			if cond.Type == "Ready" && cond.Status == "True" {
				ready = true
				break
			}
		}
		if ready {
			podsReady++
		}

		restarting := false
		for _, cs := range pod.Status.ContainerStatuses {
			if cs.RestartCount > 0 {
				restarting = true
				break
			}
		}
		if restarting {
			podsRestarting++
		}
	}

	linkWithLocalhost := 0
	for _, l := range links {
		if l.Node == "external" || l.PeerNode == "external" {
			linkWithLocalhost++
		}
	}

	historyByAction := map[string]int{}
	historyByDriver := map[string]int{}
	historyByPod := map[string]int{}
	recentExecutedAt := ""
	for _, op := range history {
		historyByAction[op.ActionType]++
		historyByDriver[op.DriverType]++
		historyByPod[op.PodName]++
		if op.ExecutedAt > recentExecutedAt {
			recentExecutedAt = op.ExecutedAt
		}
	}

	namespaceStatus := string(nsObj.Status.Phase)
	if nsObj.DeletionTimestamp != nil {
		namespaceStatus = "Terminating"
	}

	age := time.Since(nsObj.CreationTimestamp.Time)
	took := time.Since(startedAt)

	response := gin.H{
		"namespace": gin.H{
			"name":       namespace,
			"status":     namespaceStatus,
			"created_at": nsObj.CreationTimestamp.Format(time.RFC3339),
			"age":        age.Round(time.Second).String(),
		},
		"topology": gin.H{
			"has_topology":      hasTopology,
			"statefulsets":      len(stsList.Items),
			"topology_crds":     len(topologyList.Items),
			"logical_links":     len(links),
			"links_to_external": linkWithLocalhost,
		},
		"nodes": gin.H{
			"total_replicas": replicasTotal,
			"by_type":        nodeTypeCounts,
		},
		"pods": gin.H{
			"total":        len(podList.Items),
			"running":      podsRunning,
			"ready":        podsReady,
			"restarting":   podsRestarting,
			"phase_counts": podPhaseCounts,
		},
		"drivers": gin.H{
			"by_driver": driverCounts,
		},
		"runtime": gin.H{
			"by_runtime": runtimeCounts,
		},
		"operations": gin.H{
			"total_persisted":   len(history),
			"by_action":         historyByAction,
			"by_driver":         historyByDriver,
			"pods_with_history": len(historyByPod),
			"last_executed_at":  recentExecutedAt,
		},
		"operation_lock": operationLock,
		"took_time":      took.Round(time.Millisecond).String(),
		"took_seconds":   took.Seconds(),
	}

	responseJSON, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not generate summary JSON"})
		return
	}

	c.Data(http.StatusOK, "application/json", responseJSON)
}
