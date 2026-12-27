package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"kubendt/applog"
	"kubendt/auth"
	"kubendt/helpers"
	"kubendt/kubeclient"
	"kubendt/types"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func writeOperationLockConflict(c *gin.Context, namespace string, lock *helpers.NamespaceOperationLock) {
	errorMessage := fmt.Sprintf("Namespace '%s' already has an operation in progress", namespace)
	payload := gin.H{"error": errorMessage}
	if lock != nil {
		payload["current_operation"] = lock.OperationType
		payload["started_at"] = lock.StartedAt
	}
	c.JSON(http.StatusConflict, payload)
}

// NetworkAddSpec is a modify's add: nodes and links as the deploy takes
// them, and annotations drawn on the graph, replacing one with the same id.
type NetworkAddSpec struct {
	Nodes       []types.NodeSpec   `json:"nodes"`
	Links       []types.LinkSpec   `json:"links"`
	Annotations []types.Annotation `json:"annotations"`
}

type NetworkDeleteSpec struct {
	Nodes       []string         `json:"nodes"`
	Links       []types.LinkSpec `json:"links"`
	Annotations []string         `json:"annotations"`
}

// Positions are merged per pod, which is how a new node gets its spot.
type NetworkModifyRequest struct {
	Add       NetworkAddSpec                `json:"add"`
	Delete    NetworkDeleteSpec             `json:"delete"`
	Scale     []types.ScaleSpec             `json:"scale"`
	Positions map[string]types.NodePosition `json:"positions"`
}

func ModifyNetwork(c *gin.Context) {
	startedAt := time.Now()
	var request NetworkModifyRequest
	namespace := c.Param("namespace")

	// Strict JSON decoding: reject unknown fields so typos surface immediately.
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		applog.Errorf("Invalid JSON in the modify request: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	hasAdd := len(request.Add.Nodes) > 0 || len(request.Add.Links) > 0
	hasDelete := len(request.Delete.Nodes) > 0 || len(request.Delete.Links) > 0
	hasScale := len(request.Scale) > 0
	hasLayout := len(request.Add.Annotations) > 0 || len(request.Delete.Annotations) > 0 || len(request.Positions) > 0
	if !hasAdd && !hasDelete && !hasScale && !hasLayout {
		c.JSON(http.StatusBadRequest, gin.H{"error": "network-modify requires 'add', 'delete', 'scale' and/or 'positions' with content"})
		return
	}
	if err := helpers.ValidateLayout(&types.Layout{Positions: request.Positions, Annotations: request.Add.Annotations}); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "layout: " + err.Error()})
		return
	}
	for i, id := range request.Delete.Annotations {
		if id == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("delete.annotations[%d]: an id is required", i)})
			return
		}
	}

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

	// Meshnet gate. Any topology change (add, delete or scale) creates or
	// restarts pods that the CNI has to wire, so without a running dataplane
	// they come up unwired or stuck in ContainerCreating. Only clearing a
	// topology and deleting the namespace are exempt (full teardown, no
	// rewiring). Only "missing" blocks; ?force=true overrides. A change to
	// the layout alone touches no pod, so it passes.
	var meshnetWarning *types.Warning
	meshnetPath := helpers.MeshnetPathStock
	var meshnet MeshnetStatus
	if hasAdd || hasDelete || hasScale {
		m, _ := fullMeshnetStatus(c.Request.Context())
		meshnet = m
		meshnetPath = m.Path
		if c.Query("force") != "true" {
			if m.State == "missing" {
				c.JSON(http.StatusPreconditionFailed, gin.H{
					"error":  "Meshnet CNI not detected in the cluster. Topology changes would leave pods unwired. Install Meshnet, clear the topology, or retry with force=true.",
					"reason": "meshnet_missing",
				})
				return
			}
			meshnetWarning = meshnetSupportWarning(m)
		}
	}
	forkPath := meshnetPath == helpers.MeshnetPathFork
	if linkKindsRefused(c, meshnet, request.Add.Links) {
		return
	}
	if !normalizeExpose(c, request.Add.Nodes) {
		return
	}

	// Driver-aware interface-name validation runs BEFORE we grab the operation
	// lock or sync namespace state. A request whose payload is malformed
	// shouldn't pay the cost of lock contention, ConfigMap reads or any other
	// "we own this namespace now" bookkeeping, those calls can take seconds
	// when the API server or SQLite is under pressure. Fetching existingNodes
	// here is a single StatefulSet List (cheap) and gets re-read after we hold
	// the lock so race conditions don't matter.
	var driverWarnings []types.Warning
	// A node is checked whether it comes with links or alone.
	if len(request.Add.Nodes) > 0 {
		dw, derr := helpers.ResolveDriversForNodes(request.Add.Nodes)
		if derr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": derr.Error()})
			return
		}
		driverWarnings = dw
		if err := helpers.ValidateNodeInputs(namespace, request.Add.Nodes); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if hasAdd && len(request.Add.Links) > 0 {
		preValStart := time.Now()
		preExistingNodes, err := helpers.GetExistingNodes(namespace)
		if err != nil {
			applog.Errorf("pre-validation: could not list existing nodes: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read existing nodes"})
			return
		}
		if err := helpers.ValidateLinkIPs(request.Add.Links); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		if err := helpers.ValidateLinkAttributes(request.Add.Links); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		validationNodes := make([]types.NodeSpec, 0, len(preExistingNodes)+len(request.Add.Nodes))
		validationNodes = append(validationNodes, preExistingNodes...)
		validationNodes = append(validationNodes, request.Add.Nodes...)
		if err := helpers.ValidateLinkInterfaceNamesForDrivers(request.Add.Links, validationNodes); err != nil {
			applog.Infof("modify pre-validation rejected request after %s: %v", time.Since(preValStart), err)
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	lock, acquired, err := helpers.AcquireNamespaceOperationLock(namespace, "modify-network")
	if err != nil {
		applog.Errorf("Error acquiring lock for namespace '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not acquire operation lock"})
		return
	}
	if !acquired {
		writeOperationLockConflict(c, namespace, lock)
		return
	}
	defer func() {
		if err := helpers.ReleaseNamespaceOperationLock(namespace); err != nil {
			applog.Warnf("Could not release lock for namespace '%s': %v", namespace, err)
		}
	}()

	hasTopology, err := helpers.NamespaceHasTopology(namespace)
	if err != nil {
		applog.Errorf("Error checking namespace topology state: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read topology state"})
		return
	}
	if !hasTopology {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No previous topology exists in the namespace"})
		return
	}

	existingNodes, err := helpers.GetExistingNodes(namespace)
	if err != nil {
		applog.Errorf("Error fetching existing nodes: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read existing nodes"})
		return
	}
	if len(existingNodes) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "No previous topology exists in the namespace"})
		return
	}
	// Track peer-restart pressure split by source phase: delete/scale-down need
	// every touched peer restarted (CNI DEL/ADD does VXLAN cleanup), while
	// add/scale-up only restart QEMU peers here (their NICs are fixed at launch).
	// That is the stock path; on the fork's only the QEMU ones are restarted.
	// A link between two pods that already exist is handled below, one
	// endpoint per link, once the QEMU restarts are known.
	peersToRestartAlways := make(map[string]struct{})
	peersToRestartIfQemu := make(map[string]struct{})
	// Pods created during this modify (scale-up + add.nodes). The unified
	// wait phase blocks on these alongside the restarted peers, so all the
	// k8s pod operations happen in parallel.
	newPodsToWait := make(map[string]struct{})
	deletedNodes := []string{}
	scaledUpPods := []string{}
	scaledDownPods := []string{}
	// Non-fatal incidents surfaced back to the caller (e.g. mount files that
	// don't exist in the namespace file manager, leading to skipped ConfigMaps).
	// The operation still succeeds; the frontend renders these in the success
	// modal so the user knows something they declared was not applied.
	warnings := append([]types.Warning{}, driverWarnings...)
	if meshnetWarning != nil {
		warnings = append(warnings, *meshnetWarning)
	}

	// Validate scale cross-section BEFORE touching anything, so user input
	// errors (overlap with add/delete, unknown nodes, etc.) surface fast.
	addNodeNames := make(map[string]struct{}, len(request.Add.Nodes))
	for _, n := range request.Add.Nodes {
		addNodeNames[n.Name] = struct{}{}
	}
	deleteNodeNames := make(map[string]struct{}, len(request.Delete.Nodes))
	for _, n := range request.Delete.Nodes {
		deleteNodeNames[n] = struct{}{}
	}
	scalePlans, err := helpers.BuildScalePlans(request.Scale, existingNodes, addNodeNames, deleteNodeNames)
	if err == nil && quotaExceeded(c, namespace, helpers.PodsAfterModify(existingNodes, deleteNodeNames, scalePlans, request.Add.Nodes)) {
		return
	}
	if err != nil {
		status := http.StatusInternalServerError
		if strings.HasPrefix(err.Error(), "VALIDATION:") {
			status = http.StatusBadRequest
			err = fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "VALIDATION:"))
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	// A new node's ports and the ones a new replica inherits are opened by
	// this request, so its account answers for them.
	opened := helpers.DeclaredPorts(request.Add.Nodes)
	for _, plan := range scalePlans {
		if grown := plan.NewReplicas - plan.CurrentReplicas; grown > 0 {
			opened += grown * len(plan.Node.Expose)
		}
	}
	if exposeRefused(c, namespace, opened) {
		return
	}
	// The last check, against the lab as this request leaves it. Nothing is
	// written before it, so a request it refuses changes nothing.
	if err := helpers.CheckModify(namespace, helpers.ModifyChange{
		DeleteNodes: request.Delete.Nodes, DeleteLinks: request.Delete.Links, Scale: scalePlans,
		AddNodes: request.Add.Nodes, AddLinks: request.Add.Links,
	}, existingNodes); err != nil {
		status := http.StatusInternalServerError
		if strings.HasPrefix(err.Error(), "VALIDATION:") {
			status = http.StatusBadRequest
			err = fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "VALIDATION:"))
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	var movedShaping []string
	if hasAdd || hasDelete || hasScale {
		var err error
		if movedShaping, err = placeShaping(namespace, meshnet, nil); err != nil {
			applog.Warnf("Modify: %v", err)
		}
	}

	scaleDowns, scaleUps := helpers.SplitScalePlans(scalePlans)

	// The links are read before the changes to tell afterwards which interfaces
	// went, so the pods forget what they carried.
	var linksBefore []types.LinkSpec
	trackRemoved := false
	// An add redoes a link a failed modify left at one end, which makes its
	// interface again, so it reads them too.
	// With every address of each end, which the attributes of a link or the
	// Topology object of a node that goes will no longer tell afterwards.
	if hasDelete || hasScale || (hasAdd && len(request.Add.Links) > 0) {
		if links, err := helpers.LinksWithEveryAddress(namespace); err != nil {
			applog.Warnf("Modify: could not read the links before the changes: %v", err)
		} else {
			linksBefore, trackRemoved = links, true
		}
	}

	// Phase 1, Delete (CRD-only; restarts deferred to the unified phase).
	if hasDelete {
		touchedPeers, deleted, err := helpers.ApplyDeleteOnExistingTopology(namespace, request.Delete.Nodes, request.Delete.Links, existingNodes)
		if err != nil {
			status := http.StatusInternalServerError
			if strings.HasPrefix(err.Error(), "VALIDATION:") {
				status = http.StatusBadRequest
				err = fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "VALIDATION:"))
			}
			c.JSON(status, gin.H{"error": err.Error()})
			return
		}
		for _, p := range touchedPeers {
			peersToRestartAlways[p] = struct{}{}
		}
		deletedNodes = deleted

		existingNodes, err = helpers.GetExistingNodes(namespace)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not re-read nodes after delete"})
			return
		}
	}

	// Phase 2a, Scale-down (CRD/sts-only; restarts deferred).
	if len(scaleDowns) > 0 {
		touched, orphans, err := helpers.ApplyScaleDowns(namespace, scaleDowns)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		for _, p := range touched {
			peersToRestartAlways[p] = struct{}{}
		}
		scaledDownPods = orphans

		existingNodes, err = helpers.GetExistingNodes(namespace)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not re-read nodes after scale-down"})
			return
		}
	}

	// Phase 2b, Scale-up. Pre-prepare add-link UIDs so the Topology CRDs
	// written here and the peer-side upsert in ApplyAdd share the same UID
	// before Meshnet CNI ADD fires.
	// preparedAddLinks stays every link the request adds. request.Add.Links
	// loses below the ones the scale-up writes, which the add phase must not
	// see again.
	preparedAddLinks := request.Add.Links
	if len(scaleUps) > 0 {
		// Effective topology view = existing nodes (with scaled replicas) + add.nodes.
		afterScale := helpers.ApplyEffectiveReplicasToNodes(existingNodes, scaleUps)
		allNodesAfter := make([]types.NodeSpec, 0, len(afterScale)+len(request.Add.Nodes))
		allNodesAfter = append(allNodesAfter, afterScale...)
		allNodesAfter = append(allNodesAfter, request.Add.Nodes...)

		if len(request.Add.Links) > 0 {
			prepared, err := helpers.PrepareUniqueLinkUIDs(namespace, request.Add.Links)
			if err != nil {
				status := http.StatusInternalServerError
				if strings.HasPrefix(err.Error(), "VALIDATION:") {
					status = http.StatusBadRequest
					err = fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "VALIDATION:"))
				}
				c.JSON(status, gin.H{"error": err.Error()})
				return
			}
			preparedAddLinks = prepared
			request.Add.Links = prepared // ApplyAdd will see UIDs already set → idempotent
		}

		newPods, touchedPeers, consumedUIDs, err := helpers.ApplyScaleUps(namespace, scaleUps, preparedAddLinks, allNodesAfter)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		scaledUpPods = newPods
		for _, p := range newPods {
			newPodsToWait[p] = struct{}{}
		}
		for _, p := range touchedPeers {
			peersToRestartIfQemu[p] = struct{}{}
		}

		// Drop links scale-up already wrote, otherwise the add-phase
		// validator sees the interface as already in use and rejects.
		if len(consumedUIDs) > 0 {
			filtered := make([]types.LinkSpec, 0, len(request.Add.Links))
			for _, link := range request.Add.Links {
				if link.UID != nil {
					if _, consumed := consumedUIDs[*link.UID]; consumed {
						continue
					}
				}
				filtered = append(filtered, link)
			}
			request.Add.Links = filtered
		}

		existingNodes, err = helpers.GetExistingNodes(namespace)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not re-read nodes after scale-up"})
			return
		}
	}

	if hasAdd {
		newAddPods, touchedPeers, addWarnings, err := helpers.ApplyAddToExistingTopology(namespace, types.DeployRequest{Nodes: request.Add.Nodes, Links: request.Add.Links}, existingNodes)
		if err != nil {
			status := http.StatusInternalServerError
			if strings.HasPrefix(err.Error(), "VALIDATION:") {
				status = http.StatusBadRequest
				err = fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "VALIDATION:"))
			}
			c.JSON(status, gin.H{"error": err.Error()})
			return
		}
		warnings = append(warnings, addWarnings...)
		for _, p := range newAddPods {
			newPodsToWait[p] = struct{}{}
		}
		for _, p := range touchedPeers {
			peersToRestartIfQemu[p] = struct{}{}
		}
	}

	// A pod forgets what it had on the interfaces that went. On the fork's path
	// nothing recreates it, so a configure of the same port would be refused as
	// already applied. On the stock path the replay after the restart would fail
	// on a bridge that lists a port that is gone and drop the whole operation,
	// the other ports with it.
	var removedEnds map[string]*helpers.RemovedEnds
	var addedEnds map[string][]string
	var forgotten map[string][]helpers.Forgotten
	if trackRemoved {
		if linksAfter, err := helpers.LinksWithEveryAddress(namespace); err != nil {
			applog.Warnf("Modify: could not read the links after the changes: %v", err)
		} else {
			removedEnds = helpers.RemovedLinkEnds(linksBefore, linksAfter)
			addedEnds = helpers.AddedLinkEnds(linksBefore, linksAfter)
			var forgetWarnings []types.Warning
			forgetWarnings, forgotten = helpers.ForgetRemovedInterfaces(namespace, removedEnds, helpers.KeptSubnetsByPod(linksBefore, linksAfter))
			warnings = append(warnings, forgetWarnings...)
		}
	}

	// The pods that keep running through a change of their links carry other
	// interfaces after it: their record is taken again on the way out, also
	// when the modify fails half way.
	if forkPath && (len(addedEnds) > 0 || len(removedEnds) > 0) {
		touched := map[string]map[string]bool{}
		for pod := range addedEnds {
			touched[pod] = nil
		}
		for pod := range removedEnds {
			touched[pod] = nil
		}
		defer helpers.RefreshLinksOf(namespace, touched)
	}

	// === Unified restart + wait + replay phase ===========================
	//
	// Every Apply* function above is CRD/sts-only now: it publishes the
	// topology changes and patches StatefulSets but does NOT trigger any
	// RestartPod or wait for Ready. We collect everything here so:
	//   - QEMU peers touched by several phases (e.g. scale-up adding a link
	//     to peer X, then add adding another link to X) are restarted ONCE,
	//     not once per phase.
	//   - Newly-created pods and restarted peers are waited on in parallel
	//     in a single WaitForPodsReadyByName call, no serial pile-up.
	// ─────────────────────────────────────────────────────────────────────

	finalNodes, err := helpers.GetExistingNodes(namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not re-read nodes before final restart phase"})
		return
	}
	isGuestByBase := make(map[string]bool, len(finalNodes))
	liveByBase := make(map[string]bool, len(finalNodes))
	for _, n := range finalNodes {
		isGuestByBase[n.Name] = n.IsGuest()
		liveByBase[n.Name] = helpers.DriverTakesLinksLive(n.Driver, n.IsGuest())
	}
	baseOf := func(podName string) string {
		if base, _, ok := helpers.SplitIndexedPodName(podName); ok {
			return base
		}
		return podName
	}
	isGuest := func(podName string) bool { return isGuestByBase[baseOf(podName)] }
	// On the fork's path the daemon redraws a running pod's links, so only a
	// node that binds its interfaces when it starts, as a guest does with
	// the ones it reads, is recreated. On the stock path a touched guest is.
	bindsAtStart := isGuest
	if forkPath {
		// A guest takes links live only on an image that can, which is
		// asked of the pod itself, once.
		liveByPod := map[string]bool{}
		bindsAtStart = func(podName string) bool {
			live, known := liveByBase[baseOf(podName)]
			if !known || !live {
				return known
			}
			if !isGuest(podName) {
				return false
			}
			if _, asked := liveByPod[podName]; !asked {
				liveByPod[podName] = helpers.PodNameTakesLinksLive(namespace, podName)
			}
			return !liveByPod[podName]
		}
	}

	// Build the effective restart set:
	//   - peersToRestartAlways → restart on the stock path, on the fork's
	//     only a node that binds its interfaces at start.
	//   - peersToRestartIfQemu → restart only a node that binds them at start.
	// "Always" wins on conflict.
	restartSet := make(map[string]struct{})
	for p := range peersToRestartAlways {
		if forkPath && !bindsAtStart(p) {
			continue
		}
		restartSet[p] = struct{}{}
	}
	for p := range peersToRestartIfQemu {
		if _, already := restartSet[p]; already {
			continue
		}
		if bindsAtStart(p) {
			restartSet[p] = struct{}{}
		}
	}
	// Don't restart pods that we just created (they're already coming up
	// fresh) or pods that were just deleted/scaled-down.
	for p := range newPodsToWait {
		delete(restartSet, p)
	}
	for _, p := range scaledDownPods {
		delete(restartSet, p)
	}
	// Meshnet wires a link only on a CNI ADD, so a link added between two pods
	// that already run never shows up by itself. Recreate one endpoint per such
	// link here, in the same restart phase as everything else, so the caller
	// sees it in restarted_pods and the timeline and the heal pass has nothing
	// left to do but verify.
	if hasAdd && len(request.Add.Links) > 0 {
		var endpoints []string
		if forkPath {
			endpoints = helpers.StartBoundEndpointsForNewLinks(request.Add.Links, finalNodes, newPodsToWait, restartSet, bindsAtStart)
		} else {
			alive, err := helpers.MeshnetAlive(namespace)
			if err != nil {
				applog.Warnf("Modify: could not read which pods Meshnet holds as alive: %v", err)
			}
			endpoints = helpers.EndpointsToRestartForNewLinks(request.Add.Links, finalNodes, newPodsToWait, restartSet, alive)
		}
		for _, p := range endpoints {
			restartSet[p] = struct{}{}
			applog.Infof("Modify: recreating %s to give it its new link(s)", p)
		}
	}
	if forkPath && len(removedEnds) > 0 {
		// The routes first: a guest may not let go of an interface one still names.
		warnings = append(warnings, helpers.ReleaseForgottenRoutes(namespace, forgotten, restartSet)...)
		warnings = append(warnings, helpers.ReleaseRemovedInterfaces(namespace, removedEnds, restartSet)...)
	}

	restartedPods := make([]string, 0, len(restartSet))
	for p := range restartSet {
		restartedPods = append(restartedPods, p)
	}
	sort.Strings(restartedPods)

	// Publish the updated per-pod expected-iface-count ConfigMap BEFORE we
	// start tearing down pods. The new pods spun up by the StatefulSet
	// controller (and the recreated ones from RestartPod) will mount the
	// latest values when their sandboxes are created, so each QEMU
	// entrypoint waits for exactly the number of dataplane interfaces it
	// is supposed to see post-modify.
	if err := helpers.UpdateIfaceCountsConfigMap(namespace, finalNodes); err != nil {
		applog.Warnf("Could not update iface counts ConfigMap: %v (entrypoints will fall back to fixed sleep)", err)
	}

	// Trigger restarts (RestartPod just disposes of the pod and returns;
	// the StatefulSet controller recreates it asynchronously).
	deleteIssued := make(map[string]int64, len(restartedPods))
	for _, pod := range restartedPods {
		if err := helpers.RestartPod(namespace, pod, forkPath); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("could not restart pod %s: %v", pod, err)})
			return
		}
		deleteIssued[pod] = time.Since(startedAt).Milliseconds()
	}

	// One global wait for everything that was created or restarted in this
	// modify call: scale-up pods + add.nodes pods + restarted peers, all
	// in parallel.
	waitSet := make(map[string]struct{}, len(newPodsToWait)+len(restartSet))
	for p := range newPodsToWait {
		waitSet[p] = struct{}{}
	}
	for p := range restartSet {
		waitSet[p] = struct{}{}
	}
	// Everything up to here (topology updates, peer cleanup, deletes) is
	// the backend's own preparation work.
	prepareDur := time.Since(startedAt)
	var timelines map[string]*types.PodTimeline
	var waitDur time.Duration
	if len(waitSet) > 0 {
		waitList := make([]string, 0, len(waitSet))
		for p := range waitSet {
			waitList = append(waitList, p)
		}
		sort.Strings(waitList)
		waitAt := time.Now()
		tls, waitErr := helpers.WaitForPodsReadyTimeline(namespace, waitList, startedAt)
		if waitErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": waitErr.Error()})
			return
		}
		timelines = tls
		waitDur = time.Since(waitAt)
	}

	// Replay persisted driver operations only on the peers we actually
	// restarted, new pods have no history yet. Their links come back with one
	// address per end, so the pass puts the declared extras (and the MTU)
	// on them first: a replayed route through one of those addresses would
	// fail and be dropped from the history otherwise.
	var replayDur, peerReplayDur *int64
	if len(restartedPods) > 0 {
		only := make(map[string]bool, len(restartedPods))
		for _, pod := range restartedPods {
			only[pod] = true
		}
		if _, err := helpers.LinkPass(namespace, nil, only, forkPath); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		replayAt := time.Now()
		if err := helpers.ReplayDriverOperationsForPods(namespace, restartedPods, helpers.DeclaredEndsOnPath(namespace, forkPath)); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("failed replaying persisted operations after restart: %v", err)})
			return
		}
		replayDur = helpers.MsPtr(time.Since(replayAt))
		// On the fork's path the neighbours kept their ends and what they carry.
		if !forkPath {
			peerReplayAt := time.Now()
			helpers.ReapplyPeerInterfaceState(namespace, restartedPods, nil)
			peerReplayDur = helpers.MsPtr(time.Since(peerReplayAt))
		}
	}
	// The pods this modify made carry their configuration from here on,
	// whatever the rest of it does. The ones it recreated were stamped by
	// their replay.
	stamped := make([]string, 0, len(waitSet))
	for p := range waitSet {
		stamped = append(stamped, p)
	}
	helpers.StampApplied(namespace, stamped)

	// Fast post-modify soft-heal: nudge Pod + Topology updates for impacted pods
	// and their direct peers, avoiding expensive global heal rounds.
	nudgedSet := make(map[string]struct{})
	for _, pod := range restartedPods {
		nudgedSet[pod] = struct{}{}
	}

	if len(restartedPods) > 0 {
		allLinks, err := helpers.BuildLinksFromTopologyCRDs(namespace)
		if err != nil {
			applog.Warnf("Modify soft-heal: could not build links from Topology CRDs: %v", err)
		} else {
			scoped := helpers.FilterLinksByPods(allLinks, restartedPods)
			for _, l := range scoped {
				if l.Node != "" && l.Node != "external" {
					nudgedSet[l.Node] = struct{}{}
				}
				if l.PeerNode != "" && l.PeerNode != "external" {
					nudgedSet[l.PeerNode] = struct{}{}
				}
			}
		}
	}

	if len(nudgedSet) > 0 {
		nudgedPods := make([]string, 0, len(nudgedSet))
		for pod := range nudgedSet {
			nudgedPods = append(nudgedPods, pod)
		}
		sort.Strings(nudgedPods)

		for _, pod := range nudgedPods {
			if err := helpers.NudgePodReconcile(namespace, pod); err != nil {
				applog.Warnf("Modify soft-heal: could not nudge Pod '%s': %v", pod, err)
			} else {
				applog.Debugf("Modify soft-heal: nudged Pod '%s'", pod)
			}

			if err := helpers.NudgeTopologyReconcile(namespace, pod); err != nil {
				applog.Warnf("Modify soft-heal: could not nudge Topology '%s': %v", pod, err)
			} else {
				applog.Debugf("Modify soft-heal: nudged Topology '%s'", pod)
			}
		}
	}

	modifyOpsDur := time.Since(startedAt)
	healAt := time.Now()

	// Post-modify heal pass over the new links. The endpoints that had to be
	// recreated were restarted above, so this normally just confirms that
	// every new interface is there and only repairs if Meshnet missed one.
	//
	// On the fork's path the daemon's own status is the check: the Topologies of
	// every pod the modify touched must show their links settled. When one does
	// not for a cause the daemon did not name, the heal pass below runs as on the
	// stock path, and the response says so.
	var healReads map[string]map[string]int
	var declaredAdd []string
	heal := !forkPath
	if forkPath {
		unsettled := helpers.AwaitForkLinks(namespace, helpers.ForkSettleSet(preparedAddLinks, finalNodes,
			[]map[string]struct{}{newPodsToWait, peersToRestartAlways, peersToRestartIfQemu},
			[]map[string]struct{}{restartSet, podSet(scaledDownPods)}), false)
		if len(unsettled) > 0 {
			heal = helpers.NeedsHeal(unsettled)
			warnings = append(warnings, types.Warning{Kind: "meshnet_links_unsettled", Detail: helpers.UnsettledDetail(unsettled, heal && len(preparedAddLinks) > 0)})
		}
		// The daemon has made the new interfaces. A running node with something
		// to do for one, a guest VM a NIC, does it now, before anything is
		// written on them. The pods made or recreated here started with theirs.
		if len(addedEnds) > 0 {
			started := make(map[string]struct{}, len(restartSet)+len(newPodsToWait))
			for p := range restartSet {
				started[p] = struct{}{}
			}
			for p := range newPodsToWait {
				started[p] = struct{}{}
			}
			warnings = append(warnings, helpers.AttachAddedInterfaces(namespace, addedEnds, started)...)
		}
	}
	if len(preparedAddLinks) > 0 {
		currentNodes, nodesErr := helpers.GetExistingNodes(namespace)
		if nodesErr != nil {
			applog.Warnf("Modify heal: could not get current nodes: %v", nodesErr)
		} else {
			if heal {
				applog.Infof("Modify: verifying %d new link(s)...", len(preparedAddLinks))
				var healErr error
				if healReads, healErr = helpers.HealMissingInterfaces(namespace, currentNodes, preparedAddLinks, 2, forkPath); healErr != nil {
					// The change is in, but not every new link has its two
					// ends: said, not only logged.
					applog.Warnf("Modify heal: %v", healErr)
					warnings = append(warnings, linksNotWired)
				}
			}
			if err := helpers.SaveLinkAttributes(namespace, preparedAddLinks, currentNodes); err != nil {
				applog.Warnf("Could not save link attributes in namespace '%s': %v", namespace, err)
			}
			// The new ends declare their MTU and their kind's speed first, so
			// their shaping goes into the Topology with the link pass below.
			if forkPath {
				var err error
				if declaredAdd, err = helpers.DeclareLinks(namespace, nil, nil); err != nil {
					applog.Warnf("Modify: %v", err)
				}
			}
			warnings = append(warnings, helpers.ApplyLinkAttributes(namespace, preparedAddLinks, currentNodes, helpers.DeclaredEndsOnPath(namespace, forkPath))...)
		}
	}

	healDur := time.Since(healAt)
	mtuAt := time.Now()

	// Every recreated pod came back with fresh interfaces at the kernel's
	// defaults, and so did the ends its neighbours face, so the whole
	// namespace is passed again; only what differs is written.
	mtuPass, mtuErr := helpers.LinkPass(namespace, healReads, nil, forkPath)
	if mtuErr != nil {
		applog.Errorf("MTU pass after modify in %s: %v", namespace, mtuErr)
		c.JSON(http.StatusInternalServerError, gin.H{"error": mtuErr.Error()})
		return
	}
	warnings = append(warnings, mtuPass.Warnings...)
	// What the pass and the move declared is waited for in the daemon's status.
	addsKinds := len(helpers.LinksWithKinds(preparedAddLinks)) > 0
	if !addsKinds {
		declaredAdd = nil
	}
	warnings = append(warnings, helpers.ShapingWarnings(awaitShaping(namespace, meshnet, movedShaping, mtuPass.Written, declaredAdd))...)
	if meshnet.LinkKinds && addsKinds {
		warnings = append(warnings, helpers.ShapingAboveLinks(namespace, helpers.LinkEnds(preparedAddLinks, finalNodes))...)
	}
	mtuDur := time.Since(mtuAt)

	// The layout step: shapes added or replaced by id, shapes removed and
	// positions merged per pod. A failure is a warning, the change is in.
	if hasLayout {
		if err := helpers.ModifyLayout(namespace, request.Add.Annotations, request.Delete.Annotations, request.Positions); err != nil {
			applog.Warnf("Could not update the layout of namespace '%s': %v", namespace, err)
			warnings = append(warnings, types.Warning{Kind: "layout_not_saved", Detail: err.Error()})
		}
	}

	// The ports of the pods that went are closed and the new pods get what
	// their nodes declare.
	helpers.PruneExposedPorts(namespace, finalNodes)
	if len(newPodsToWait) > 0 {
		newPods := make([]string, 0, len(newPodsToWait))
		for p := range newPodsToWait {
			newPods = append(newPods, p)
		}
		if err := helpers.ExposeDeclared(namespace, finalNodes, newPods); err != nil {
			applog.Warnf("Could not expose the ports of namespace '%s': %v", namespace, err)
			warnings = append(warnings, types.Warning{Kind: "ports_not_exposed", Detail: err.Error()})
		}
	}

	// A recreated or new node whose process ended restarts forever; the
	// modify is applied, the response says which node is not usable.
	if len(waitSet) > 0 {
		waited := make([]string, 0, len(waitSet))
		for p := range waitSet {
			waited = append(waited, p)
		}
		finished, crashed := helpers.ExitedPods(namespace, waited, startedAt)
		if len(finished) > 0 {
			exitErr := helpers.ExitedPodsError(finished)
			applog.Errorf("Modify in %s: %v", namespace, exitErr)
			c.JSON(http.StatusInternalServerError, gin.H{"error": exitErr.Error()})
			return
		}
		if len(crashed) > 0 {
			warnings = append(warnings, crashed...)
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "network-modify applied successfully",
		"took_time": gin.H{
			"total":             fmt.Sprintf("%.2fs", time.Since(startedAt).Seconds()),
			"modify_operations": fmt.Sprintf("%.2fs", modifyOpsDur.Seconds()),
			// Key kept for API compatibility, this is the heal pass or, on the
			// fork's path, the wait on the daemon's status (timeline.backend_ms.heal).
			"reconciliation": fmt.Sprintf("%.2fs", healDur.Seconds()),
		},
		"timeline": helpers.BuildOperationTimeline(startedAt, timelines, deleteIssued, types.BackendPhasesMs{
			Prepare:    helpers.MsPtr(prepareDur),
			WaitReady:  helpers.MsPtr(waitDur),
			Replay:     replayDur,
			PeerReplay: peerReplayDur,
			Heal:       helpers.MsPtr(healDur),
			MTU:        helpers.MsPtr(mtuDur),
		}),
		"link_mtu":         mtuPass,
		"meshnet_path":     meshnetPath,
		"deleted_nodes":    deletedNodes,
		"restarted_pods":   restartedPods,
		"scaled_up_pods":   scaledUpPods,
		"scaled_down_pods": scaledDownPods,
		"add_nodes_count":  len(request.Add.Nodes),
		"add_links_count":  len(preparedAddLinks),
		"del_nodes_count":  len(request.Delete.Nodes),
		"del_links_count":  len(request.Delete.Links),
		"scale_count":      len(request.Scale),
		"warnings":         warnings,
	})
}

// linksNotWired is what a deploy or a modify says when the heal pass ends
// with a link still lacking an interface: the operation is applied and the
// lab is not whole.
var linksNotWired = types.Warning{Kind: "links_not_wired", Detail: "not every link has its two interfaces after the heal pass; the backend's log names them, and a Restart of one of their nodes may wire them"}

// rolledBack is the answer of a deploy undone because of its pods, with the
// end of their logs when there is any.
func rolledBack(err error, podLogs []types.PodLogTail) gin.H {
	out := gin.H{"error": err.Error(), "rolledBack": true}
	if len(podLogs) > 0 {
		out["pod_logs"] = podLogs
	}
	return out
}

func podSet(pods []string) map[string]struct{} {
	set := make(map[string]struct{}, len(pods))
	for _, p := range pods {
		set[p] = struct{}{}
	}
	return set
}

func DeployNetwork(c *gin.Context) {
	startedAt := time.Now()
	var request types.DeployRequest
	namespace := c.Param("namespace")

	// 1. Parse json and detect nodes and links (strict: reject unknown fields)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		applog.Errorf("Invalid JSON in the request: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	if len(request.Nodes) < 1 {
		applog.Errorf("Invalid JSON: 'nodes' must have at least 1 entry.")
		c.JSON(http.StatusBadRequest, gin.H{
			"error": "'nodes' must have at least 1 entry.",
		})
		return
	}
	if request.Layout != nil {
		if err := helpers.ValidateLayout(request.Layout); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "layout: " + err.Error()})
			return
		}
	}

	// 2. Validate namespace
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

	// History older than the namespace object belongs to a same-named
	// namespace that was deleted behind our back. Drop it before it can make
	// configure skip actions or replay push a dead topology onto new pods.
	if purged, err := helpers.PurgeStaleDriverOperations(namespace); err != nil {
		applog.Warnf("Could not check for stale operation history in '%s': %v", namespace, err)
	} else if purged > 0 {
		applog.Infof("Dropped %d stale operation(s) recorded before namespace '%s' was created", purged, namespace)
	}

	// Meshnet gate: refuse to deploy when the CNI dataplane is missing, since
	// the Topology CRD would be created but its links never wired (a silent
	// failure). Only "missing" blocks. "degraded" (a pod restarting) and
	// "unknown" (no permission to check) are allowed through. Callers who know
	// better, or hit a false positive in detection, can override with
	// ?force=true. This runs for API clients too, not just the UI. The same
	// read says which path the links take, the stock one or the fork's.
	var meshnetWarning *types.Warning
	m, _ := fullMeshnetStatus(c.Request.Context())
	forkPath := m.Path == helpers.MeshnetPathFork
	if c.Query("force") != "true" {
		if m.State == "missing" {
			c.JSON(http.StatusPreconditionFailed, gin.H{
				"error":  "Meshnet CNI not detected in the cluster. Topology links would not be wired. Install Meshnet, or retry with force=true to deploy anyway.",
				"reason": "meshnet_missing",
			})
			return
		}
		meshnetWarning = meshnetSupportWarning(m)
	}
	if linkKindsRefused(c, m, request.Links) {
		return
	}

	lock, acquired, err := helpers.AcquireNamespaceOperationLock(namespace, "deploy-network")
	if err != nil {
		applog.Errorf("Error acquiring lock for namespace '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not acquire operation lock"})
		return
	}
	if !acquired {
		writeOperationLockConflict(c, namespace, lock)
		return
	}
	defer func() {
		if err := helpers.ReleaseNamespaceOperationLock(namespace); err != nil {
			applog.Warnf("Could not release lock for namespace '%s': %v", namespace, err)
		}
	}()

	hasTopology, err := helpers.NamespaceHasTopology(namespace)
	if err != nil {
		applog.Errorf("Error checking namespace topology state: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read topology state"})
		return
	}
	if hasTopology {
		c.JSON(http.StatusConflict, gin.H{"error": fmt.Sprintf("Namespace '%s' already has a deployed topology", namespace)})
		return
	}
	// The deploy makes and stamps every pod of the namespace, so there is
	// nothing in it for the recovery to adopt.
	helpers.EnsureRecoveryAdopted(namespace)

	// 3. Validate node basics: non-empty name, no duplicates within the
	// payload, valid type. Without the duplicate check, two nodes sharing
	// a name would both try to create the same Topology CRD / StatefulSet
	// and fail later with a confusing K8s "AlreadyExists" 500.
	seenNodeNames := make(map[string]struct{}, len(request.Nodes))
	for i, node := range request.Nodes {
		if strings.TrimSpace(node.Name) == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("nodes[%d]: name is required", i)})
			return
		}
		if _, dup := seenNodeNames[node.Name]; dup {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("nodes[%d]: duplicate node name '%s' in payload", i, node.Name)})
			return
		}
		seenNodeNames[node.Name] = struct{}{}

		if err := helpers.FillNodeType(&request.Nodes[i]); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}

	// 4a. Validate semantic constraints in links (the per-name validation is
	// done after driver resolution so driver-specific rules can layer in).
	for i, link := range request.Links {
		// Both endpoints cannot be "external", at least one must be a real pod
		if link.Node == "external" && link.PeerNode == "external" {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("link[%d]: both 'node' and 'peerNode' cannot be 'external'; at least one must be a real pod", i)})
			return
		}
		// Validate optional link name
		if err := helpers.ValidateLinkName(link.Name, i); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if err := helpers.ValidateLinkEnds(request.Links, request.Nodes); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 4. Validate that all drivers specified in nodes are known and can be used
	driverWarnings, err := helpers.ResolveDriversForNodes(request.Nodes)
	if err != nil {
		applog.Errorf("Driver resolution: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 4b. Validate interface names per link against the driver constraints of
	// each endpoint (Linux kernel rules apply for all; a driver adds its own, ethN on VyOS, Gi0-0-0-N on XRd).
	if err := helpers.ValidateLinkInterfaceNamesForDrivers(request.Links, request.Nodes); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 4c. Validate that peerLabel ↔ peerIntf is a 1:1 mapping for any link
	// touching "external". Without this, two pods on the same host iface
	// could be labelled differently (visually two networks, technically one
	// broadcast domain) or two host ifaces could share a label (visually
	// one network, technically two). The rule is checked against the live
	// namespace state plus the incoming payload together.
	if err := helpers.ValidateExternalLabelConsistency(namespace, request.Links); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 4d. Validate that no two links in the request claim the same pod
	// interface. Without this, an accidentally duplicated link entry
	// silently slips through (the CRD's spec.links is a flat list and the
	// second write either dedupes by upsert key or piles up an unusable
	// duplicate); either way the user is not told the payload was wrong.
	if err := helpers.ValidateInterfaceConflicts(namespace, request.Links, request.Nodes); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 4e. The platform MTU is a cluster setting; an unusable one would only
	// surface after the pods are Ready, so it is checked before anything exists.
	if _, _, err := helpers.PlatformLinkMTU(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 4f. Validate static node inputs (image present, env var names, mount
	// targets + file existence, device paths) and link L3 addresses before
	// creating any Kubernetes object.
	if err := helpers.ValidateNodeInputs(namespace, request.Nodes); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := helpers.ValidateLinkIPs(request.Links); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := helpers.ValidateLinkAttributes(request.Links); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// 5. Normalize the Replicas field
	for i, node := range request.Nodes {
		switch {
		case node.Replicas == 0:
			applog.Infof("Node '%s': 'replicas' not specified, defaulting to 1.", node.Name)
			request.Nodes[i].Replicas = 1
		case node.Replicas < 0:
			applog.Errorf("Node '%s': invalid replicas count (%d).", node.Name, node.Replicas)
			c.JSON(http.StatusBadRequest, gin.H{
				"error": fmt.Sprintf("Node '%s' has invalid replicas count (%d). Must be >= 1.", node.Name, node.Replicas),
			})
			return
		case node.Replicas > types.MaxReplicas:
			applog.Warnf("Node '%s': replicas %d exceed maximum (%d). Forcing to %d.", node.Name, node.Replicas, types.MaxReplicas, types.MaxReplicas)
			request.Nodes[i].Replicas = types.MaxReplicas
		}
		if err := helpers.NormalizeTerminationGracePeriod(&request.Nodes[i]); err != nil {
			applog.Errorf("%v", err)
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
	}
	if !normalizeExpose(c, request.Nodes) {
		return
	}

	// 5a. Placement constraints are checked against the cluster now. A bad
	// nodeName or selector would otherwise leave pods Pending until the
	// readiness wait times out and rolls everything back.
	if err := helpers.ValidateNodePlacement(request.Nodes); err != nil {
		applog.Errorf("%v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if quotaExceeded(c, namespace, helpers.PodsAfterModify(nil, nil, nil, request.Nodes)) {
		return
	}
	if exposeRefused(c, namespace, helpers.DeclaredPorts(request.Nodes)) {
		return
	}
	placement, err := helpers.ResolvePlacement(request.Placement)
	if err != nil {
		applog.Errorf("%v", err)
		status := http.StatusBadRequest
		if request.Placement == "" {
			status = http.StatusInternalServerError
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}

	// 5b. Ensure each link has a stable UID for this whole deploy request.
	// This avoids generating different UIDs per endpoint when creating per-pod Topology CRDs.
	request.Links = helpers.SanitizeLinksForQemuNodes(request.Links, request.Nodes)
	request.Links, err = helpers.PrepareUniqueLinkUIDs(namespace, request.Links)
	if err != nil {
		status := http.StatusInternalServerError
		if strings.HasPrefix(err.Error(), "VALIDATION:") {
			status = http.StatusBadRequest
			err = fmt.Errorf("%s", strings.TrimPrefix(err.Error(), "VALIDATION:"))
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}

	resourcesAt := time.Now()

	// From here on the deploy creates objects. A step the cluster refuses
	// takes them back and says why: left there, half a lab is what the next
	// deploy finds, and refuses.
	undo := func(err error) {
		applog.Errorf("Deploy of '%s' failed, rolling back created resources: %v", namespace, err)
		helpers.RollbackNamespaceTopology(namespace)
		c.JSON(http.StatusInternalServerError, rolledBack(err, nil))
	}

	// 6. Create topology for each real pod, with or without links
	for _, node := range request.Nodes {
		if err := helpers.CreateTopologyObject(namespace, node, request.Links, request.Nodes); err != nil {
			undo(err)
			return
		}
	}

	// 7. Create mounts
	// Pre-pass: any mount declaring sensitive=true upgrades the file flag in
	// namespace_file_meta. JSON can only mark sensitive, never unmark (see
	// MountSpec.Sensitive).
	for _, node := range request.Nodes {
		for _, mount := range node.Mounts {
			if mount.Sensitive {
				if err := helpers.SetFileSensitive(namespace, mount.File, true); err != nil {
					applog.Warnf("Could not mark file %q as sensitive: %v", mount.File, err)
				}
			}
		}
	}

	validMountsMap := make(map[string][]types.MountSpec)
	warnings := append(make([]types.Warning, 0), driverWarnings...)
	if meshnetWarning != nil {
		warnings = append(warnings, *meshnetWarning)
	}
	for _, node := range request.Nodes {
		for _, mount := range node.Mounts {
			_, _, err := helpers.CreateMountResourceForFile(namespace, mount.File)
			if err != nil {
				if errors.Is(err, helpers.ErrFileMissing) {
					applog.Warnf("File %s does not exist. Skipping ConfigMap creation: %v", mount.File, err)
					warnings = append(warnings, types.Warning{
						Node:   node.Name,
						Kind:   "mount_file_missing",
						File:   mount.File,
						Detail: fmt.Sprintf("File %q not found in namespace file manager. Mount skipped, the pod will start without it.", mount.File),
					})
					continue
				} else {
					undo(fmt.Errorf("could not prepare file %s for node %s: %w", mount.File, node.Name, err))
					return
				}

			} else {
				validMountsMap[node.Name] = append(validMountsMap[node.Name], mount)
			}
		}
	}

	// 7a. The links' attributes go on the Topologies, and on the fork's path
	// the MTU and the extra addresses are declared there before any pod is
	// made, so the daemon gives each end its own as it wires it.
	if err := helpers.SaveLinkAttributes(namespace, request.Links, request.Nodes); err != nil {
		applog.Warnf("Could not save link attributes in namespace '%s': %v", namespace, err)
	}
	var declaredFirst []string
	if forkPath {
		var err error
		if declaredFirst, err = helpers.DeclareLinks(namespace, nil, helpers.GuestPods(request.Nodes)); err != nil {
			warnings = append(warnings, types.Warning{Kind: "link_mtu_not_set", Detail: err.Error()})
		}
	}

	// 7b. Publish the per-pod expected dataplane interface count ConfigMap
	// BEFORE creating the StatefulSets so that kubelet, when it mounts the
	// volume for new pods, already sees the correct counts. QEMU entrypoint
	// reads its own pod's count and waits until that many interfaces are
	// present before snapshotting and launching QEMU, closing the race
	// where deletePeerVethsForPod could otherwise destroy a peer-side veth
	// during the entrypoint's settle window.
	if err := helpers.UpdateIfaceCountsConfigMap(namespace, request.Nodes); err != nil {
		applog.Warnf("Could not update iface counts ConfigMap: %v (entrypoints will fall back to fixed sleep)", err)
	}

	// 8. The placement goes on the namespace first, the pod templates read it
	// from there; then a StatefulSet for each node.
	if err := helpers.SetNamespacePlacement(namespace, placement); err != nil {
		undo(fmt.Errorf("could not set the placement of namespace '%s': %w", namespace, err))
		return
	}
	for _, node := range request.Nodes {
		mounts := validMountsMap[node.Name]
		if err := helpers.CreateNetworkStatefulSet(namespace, node, mounts, request.Links); err != nil {
			undo(err)
			return
		}
	}

	resourceCreationDur := time.Since(resourcesAt)
	nodeWaitAt := time.Now()

	// 9. Wait until all Pods are ready. The error is already user-facing and
	// specific (e.g. an image-pull failure names the pod, image and reason), so
	// surface it rather than a generic timeout message.
	timelines, waitErr := helpers.WaitForPodsReadyTimeline(namespace, helpers.PodNamesForNodes(request.Nodes), startedAt)
	if waitErr != nil {
		applog.Errorf("Pods did not become ready, rolling back created resources: %v", waitErr)
		// A fresh deploy that can't bring all pods up is unusable, so roll back
		// what was created and leave the namespace clean (positions and files
		// are kept so the user can fix the input and re-import). The end of
		// the logs of the pods that did not make it goes in the answer, the
		// rollback takes the pods away.
		podLogs := helpers.UnreadyPodLogs(namespace, helpers.PodNamesForNodes(request.Nodes))
		helpers.RollbackNamespaceTopology(namespace)
		c.JSON(http.StatusInternalServerError, rolledBack(waitErr, podLogs))
		return
	}
	applog.Infof("All nodes are in Running state.")

	// What the file's layout brings replaces that part of the namespace's,
	// so a scenario comes back with its picture and what the file leaves out
	// stays. A failure here is a warning, the lab is up.
	if request.Layout != nil {
		if err := helpers.MergeLayout(namespace, *request.Layout); err != nil {
			applog.Warnf("Could not save the layout of namespace '%s': %v", namespace, err)
			warnings = append(warnings, types.Warning{Kind: "layout_not_saved", Detail: err.Error()})
		}
	}

	// The ports the nodes declare open now that their pods are there. Like
	// the layout, a failure is a warning.
	if err := helpers.ExposeDeclared(namespace, request.Nodes, helpers.PodNamesForNodes(request.Nodes)); err != nil {
		applog.Warnf("Could not expose the ports of namespace '%s': %v", namespace, err)
		warnings = append(warnings, types.Warning{Kind: "ports_not_exposed", Detail: err.Error()})
	}

	nodeRunningDur := time.Since(nodeWaitAt)
	healAt := time.Now()

	// 10. Every link must be wired. On the fork's path the daemon's status
	// says so, every link shown and none failed or waiting for its peer. When
	// it does not settle for a cause the daemon did not name, and on the stock
	// path, the heal pass checks each pod and restarts what misses an
	// interface; it re-checks before restarting anything, so no settle delay
	// is needed. A failure the daemon names it keeps trying, a restart would
	// not change it.
	var healReads map[string]map[string]int
	heal := !forkPath
	if forkPath {
		if unsettled := helpers.AwaitForkLinks(namespace, helpers.PodNamesForNodes(request.Nodes), true); len(unsettled) > 0 {
			heal = helpers.NeedsHeal(unsettled)
			warnings = append(warnings, types.Warning{Kind: "meshnet_links_unsettled", Detail: helpers.UnsettledDetail(unsettled, heal)})
		}
	}
	if heal {
		if healReads, err = helpers.HealMissingInterfaces(namespace, request.Nodes, request.Links, 2, forkPath); err != nil {
			applog.Warnf("Heal pass ended with remaining issues: %v", err)
			warnings = append(warnings, linksNotWired)
		}
	}

	healDur := time.Since(healAt)
	mtuAt := time.Now()

	// 11. One MTU for every link, both pod ends and the guests, from what the
	// heal pass just read; on the fork's path the guests alone, the rest was
	// declared. A value the operator set that the substrate cannot carry
	// makes the deploy unusable, so it is rolled back like a pod that never
	// got Ready.
	mtuPass, mtuErr := helpers.LinkPass(namespace, healReads, nil, forkPath)
	if mtuErr != nil {
		applog.Errorf("MTU pass failed, rolling back created resources: %v", mtuErr)
		helpers.RollbackNamespaceTopology(namespace)
		c.JSON(http.StatusInternalServerError, gin.H{
			"error":      mtuErr.Error(),
			"rolledBack": true,
		})
		return
	}
	warnings = append(warnings, mtuPass.Warnings...)
	mtuDur := time.Since(mtuAt)

	// A node whose process ended was Ready for an instant and restarts
	// forever: as unusable as a pod that never got Ready, rolled back alike.
	finished, crashed := helpers.ExitedPods(namespace, helpers.PodNamesForNodes(request.Nodes), startedAt)
	if len(finished) > 0 {
		exitErr := helpers.ExitedPodsError(finished)
		applog.Errorf("%v, rolling back created resources", exitErr)
		podLogs := helpers.UnreadyPodLogs(namespace, helpers.PodNamesForNodes(request.Nodes))
		helpers.RollbackNamespaceTopology(namespace)
		c.JSON(http.StatusInternalServerError, rolledBack(exitErr, podLogs))
		return
	}
	if len(crashed) > 0 {
		warnings = append(warnings, crashed...)
	}

	// 12. The shaping declared on the links, on both ends, persisted like any
	// operation so a restart replays it. On KubeNDT Meshnet's path it goes
	// into the Topologies from the history.
	warnings = append(warnings, helpers.ApplyLinkAttributes(namespace, request.Links, request.Nodes, helpers.DeclaredEndsOnPath(namespace, forkPath))...)
	if forkPath {
		written, err := helpers.DeclareLinks(namespace, nil, helpers.GuestPods(request.Nodes))
		if err != nil {
			warnings = append(warnings, types.Warning{Kind: "shaping_not_declared", Detail: err.Error()})
		}
		// The speed of a link's kind went in before the pods were made.
		withKinds := len(helpers.LinksWithKinds(request.Links)) > 0
		if !withKinds {
			declaredFirst = nil
		}
		warnings = append(warnings, helpers.ShapingWarnings(awaitShaping(namespace, m, written, declaredFirst))...)
		if m.LinkKinds && withKinds {
			warnings = append(warnings, helpers.ShapingAboveLinks(namespace, nil)...)
		}
	}

	// Every pod of the deploy carries what was asked of it, the ones the heal
	// pass recreated by their replay already.
	helpers.StampApplied(namespace, helpers.PodNamesForNodes(request.Nodes))

	c.JSON(http.StatusOK, gin.H{
		"message": "Network infrastructure deployed successfully",
		"took_time": gin.H{
			"total":             fmt.Sprintf("%.2fs", time.Since(startedAt).Seconds()),
			"resource_creation": fmt.Sprintf("%.2fs", resourceCreationDur.Seconds()),
			"node_running":      fmt.Sprintf("%.2fs", nodeRunningDur.Seconds()),
			// Key kept for API compatibility, this is the heal pass or, on the
			// fork's path, the wait on the daemon's status (timeline.backend_ms.heal).
			"reconciliation": fmt.Sprintf("%.2fs", healDur.Seconds()),
		},
		"timeline": helpers.BuildOperationTimeline(startedAt, timelines, nil, types.BackendPhasesMs{
			Validation:       helpers.MsPtr(resourcesAt.Sub(startedAt)),
			ResourceCreation: helpers.MsPtr(resourceCreationDur),
			WaitReady:        helpers.MsPtr(nodeRunningDur),
			Heal:             helpers.MsPtr(healDur),
			MTU:              helpers.MsPtr(mtuDur),
		}),
		"link_mtu":     mtuPass,
		"meshnet_path": m.Path,
		"warnings":     warnings,
	})
}

func ClearTopology(c *gin.Context) {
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

	lock, acquired, err := helpers.AcquireNamespaceOperationLock(namespace, "clear-topology")
	if err != nil {
		applog.Errorf("Error acquiring lock for namespace '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not acquire operation lock"})
		return
	}
	if !acquired {
		writeOperationLockConflict(c, namespace, lock)
		return
	}
	defer func() {
		if err := helpers.ReleaseNamespaceOperationLock(namespace); err != nil {
			applog.Warnf("Could not release lock for namespace '%s': %v", namespace, err)
		}
	}()

	deletePositions := c.Query("deletePositions") == "true"
	deleteFiles := c.Query("deleteFiles") == "true"

	if err := helpers.ClearNamespaceTopologyResources(namespace, deletePositions, deleteFiles); err != nil {
		applog.Errorf("Error clearing topology in namespace '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not clear topology resources"})
		return
	}

	if err := helpers.DeleteNamespaceDriverOperationHistory(namespace); err != nil {
		applog.Warnf("Could not cleanup driver operation history after clear in namespace '%s': %v", namespace, err)
	}
	if err := helpers.DeleteNamespaceLinkAttributes(namespace); err != nil {
		applog.Warnf("Could not cleanup link attributes after clear in namespace '%s': %v", namespace, err)
	}
	if err := helpers.DeleteIfaceCountsConfigMap(namespace); err != nil {
		applog.Warnf("Could not delete iface counts ConfigMap after clear in namespace '%s': %v", namespace, err)
	}

	c.JSON(http.StatusOK, gin.H{
		"message": "Topology resources cleared successfully",
		"took_time": gin.H{
			"total": fmt.Sprintf("%.2fs", time.Since(startedAt).Seconds()),
		},
	})
}

// resolveMountPath recovers the original file-manager path of a mounted file
// and whether it still exists. It prefers the path recorded on the backing
// ConfigMap/Secret annotation (correct even when the source file was deleted),
// and falls back to matching the sanitized data key against the prebuilt file
// index for mounts deployed before the annotation existed. Both the annotation
// and the index are resolved from memory so this makes no K8s or filesystem
// round-trip per mount, apart from the existence stat.
func resolveMountPath(namespace, annotation, dataKey string, fileIndex map[string]string) (string, bool) {
	if annotation != "" {
		exists, _ := helpers.NamespaceFileExists(namespace, annotation)
		return annotation, exists
	}
	if path, ok := fileIndex[dataKey]; ok {
		return path, true
	}
	return dataKey, false
}

func GetNetwork(c *gin.Context) {
	namespace := c.Param("namespace")

	// Validate namespace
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

	// Get StatefulSets
	ctx := c.Request.Context()
	stsList, err := kubeclient.Clientset.AppsV1().StatefulSets(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		applog.Errorf("Error fetching StatefulSets in namespace %s: %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not fetch StatefulSets"})
		return
	}

	// Get Pods to extract 'kubendt/type'
	podList, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		applog.Errorf("Error fetching Pods in namespace %s: %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not fetch Pods"})
		return
	}

	// Create PodName -> Labels map
	podLabels := make(map[string]map[string]string)
	for _, pod := range podList.Items {
		podLabels[pod.Name] = pod.Labels
	}

	// Batch-fetch ConfigMaps and Secrets once, up front. This handler used to do
	// one Get per env-from ref and per mounted file inside the per-node loop; on a
	// remote API server (each round-trip ~200ms) that turned a medium topology
	// into several seconds. Listing once and resolving from memory keeps the API
	// traffic constant regardless of node count.
	cmData := make(map[string]map[string]string) // name -> Data (env-from)
	cmMountPath := make(map[string]string)       // name -> mount-file-path annotation
	if cmList, err := kubeclient.Clientset.CoreV1().ConfigMaps(namespace).List(ctx, metav1.ListOptions{}); err != nil {
		applog.Warnf("Could not list ConfigMaps in namespace %s: %v", namespace, err)
	} else {
		for i := range cmList.Items {
			cm := &cmList.Items[i]
			cmData[cm.Name] = cm.Data
			cmMountPath[cm.Name] = cm.Annotations[helpers.MountFilePathAnnotation]
		}
	}

	secretMountPath := make(map[string]string) // name -> mount-file-path annotation
	if secretList, err := kubeclient.Clientset.CoreV1().Secrets(namespace).List(ctx, metav1.ListOptions{}); err != nil {
		applog.Warnf("Could not list Secrets in namespace %s: %v", namespace, err)
	} else {
		for i := range secretList.Items {
			s := &secretList.Items[i]
			secretMountPath[s.Name] = s.Annotations[helpers.MountFilePathAnnotation]
		}
	}

	// Sanitized-key -> real path index from a single directory walk, so legacy
	// mounts without the path annotation don't each trigger their own walk.
	fileIndex := helpers.BuildMountedFileIndex(namespace)

	var nodes []types.NodeSpec
	replicaCount := make(map[string]int)

	for _, sts := range stsList.Items {
		name := sts.Spec.Template.Labels["app"]
		if name == "" {
			name = sts.Name // fallback
		}

		replicas := 1
		if sts.Spec.Replicas != nil {
			replicas = int(*sts.Spec.Replicas)
		}
		replicaCount[name] = replicas

		// Search for a corresponding pod to extract runtime/type/driver labels
		var podType, driver, runtime, shellMode string
		guestDataplane := false
		for _, labels := range podLabels {
			if labels["app"] == name {
				podType = labels["kubendt/type"]
				driver = labels["kubendt/driver"]
				runtime = helpers.RuntimeOf(labels)
				shellMode = labels["kubendt/shell-mode"]
				guestDataplane = labels[helpers.DataplaneLabel] == helpers.DataplaneGuest
				break
			}
		}

		isQemu := runtime == helpers.RuntimeLabelQEMU

		container := sts.Spec.Template.Spec.Containers[0]

		// Process Env vars
		envVars := make(map[string]string)
		for _, envFrom := range container.EnvFrom {
			if envFrom.ConfigMapRef != nil {
				cmName := envFrom.ConfigMapRef.Name
				data, ok := cmData[cmName]
				if !ok {
					applog.Warnf("Could not retrieve ConfigMap %s: not found in namespace listing", cmName)
					continue
				}
				for k, v := range data {
					envVars[k] = v
				}
			}
		}

		// Process Mounts (both ConfigMap- and Secret-backed). The Secret
		// case carries an extra Sensitive=true hint so the UI can show the
		// lock icon without having to cross-reference the file manager.
		var mounts []types.MountSpec
		for _, volumeMount := range container.VolumeMounts {
			for _, volume := range sts.Spec.Template.Spec.Volumes {
				if volume.Name != volumeMount.Name {
					continue
				}
				if volume.ConfigMap != nil {
					// Skip kubendt-internal ConfigMaps (e.g. the iface-counts
					// state): they are not user file-manager files and must not
					// surface in the pod's Mounted Files list.
					if volume.ConfigMap.Name == helpers.IfaceCountsConfigMapName {
						break
					}
					dataKey := volumeMount.SubPath
					if dataKey == "" {
						dataKey = volume.ConfigMap.Name
					}
					fileName, exists := resolveMountPath(namespace, cmMountPath[volume.ConfigMap.Name], dataKey, fileIndex)
					mounts = append(mounts, types.MountSpec{
						File:    fileName,
						MountTo: volumeMount.MountPath,
						Missing: !exists,
					})
					break
				}
				if volume.Secret != nil {
					dataKey := volumeMount.SubPath
					if dataKey == "" {
						dataKey = volume.Secret.SecretName
					}
					fileName, exists := resolveMountPath(namespace, secretMountPath[volume.Secret.SecretName], dataKey, fileIndex)
					mounts = append(mounts, types.MountSpec{
						File:      fileName,
						MountTo:   volumeMount.MountPath,
						Sensitive: true,
						Missing:   !exists,
					})
					break
				}
			}
		}

		privileged := false
		if container.SecurityContext != nil && container.SecurityContext.Privileged != nil {
			privileged = *container.SecurityContext.Privileged
		}

		// Only echo the grace period when it differs from the default, so an
		// exported topology stays as terse as the one that was imported.
		var gracePeriod int64
		if g := sts.Spec.Template.Spec.TerminationGracePeriodSeconds; g != nil && *g != types.DefaultTerminationGracePeriodSeconds {
			gracePeriod = *g
		}

		nodes = append(nodes, types.NodeSpec{
			Name:                          name,
			Image:                         container.Image,
			Type:                          podType,
			ShellMode:                     shellMode,
			Qemu:                          isQemu,
			GuestDataplane:                guestDataplane,
			Privileged:                    privileged,
			Commands:                      container.Command,
			Env:                           envVars,
			Mounts:                        mounts,
			Replicas:                      replicas,
			Driver:                        driver,
			Icon:                          sts.Annotations[helpers.NodeIconAnnotation],
			Expose:                        helpers.ExposeFromAnnotation(sts.Annotations[helpers.ExposeAnnotation]),
			TerminationGracePeriodSeconds: gracePeriod,
			NodeSelector:                  sts.Spec.Template.Spec.NodeSelector,
			NodeName:                      sts.Spec.Template.Spec.NodeName,
		})
	}

	// Get topologies
	gvr := schema.GroupVersionResource{
		Group:    "networkop.co.uk",
		Version:  "v1beta1",
		Resource: "topologies",
	}
	topologyList, err := kubeclient.DynamicClient.Resource(gvr).Namespace(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		applog.Errorf("Error fetching topologies: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not retrieve topology"})
		return
	}

	// Process links. Both ends of a link carry the same uid, so that is the
	// key: the node pair would drop a second link between the same two pods.
	seenLinks := make(map[int]bool)
	var links []types.LinkSpec
	linkAttrs, err := helpers.LoadLinkAttributes(namespace)
	if err != nil {
		applog.Warnf("get-network: could not load link attributes: %v", err)
	}

	for _, topology := range topologyList.Items {
		spec, found, _ := unstructured.NestedSlice(topology.Object, "spec", "links")
		if !found {
			continue
		}

		// Read annotations for peerLabel and per-link names
		annotations := topology.GetAnnotations()
		peerLabel := annotations["kubendt/peerlabel"]

		// Parse optional per-link names: {"uid": "name", ...}
		linkNamesMap := make(map[string]string)
		if rawNames, ok := annotations["kubendt/linknames"]; ok && rawNames != "" {
			if err := json.Unmarshal([]byte(rawNames), &linkNamesMap); err != nil {
				applog.Warnf("get-network: could not parse kubendt/linknames annotation on %s: %v", topology.GetName(), err)
			}
		}

		for _, linkData := range spec {
			linkMap := linkData.(map[string]interface{})
			pod := topology.GetName()
			// Translate CRD peer_pod ("localhost") → API layer ("external") at read time
			peerPod := helpers.FromCRDPeerPod(linkMap["peer_pod"].(string))
			podName, peerPodName := pod, peerPod

			pod = helpers.ConvertToNodeNameIfSingleReplica(pod, replicaCount)
			if peerPod != "external" {
				peerPod = helpers.ConvertToNodeNameIfSingleReplica(peerPod, replicaCount)
			}

			uidValue := int(linkMap["uid"].(int64))
			if seenLinks[uidValue] {
				continue
			}
			seenLinks[uidValue] = true

			link := types.LinkSpec{
				Node:      pod,
				LocalIntf: linkMap["local_intf"].(string),
				PeerNode:  peerPod,
				PeerIntf:  linkMap["peer_intf"].(string),
				UID:       &uidValue,
			}
			if localIP, ok := linkMap["local_ip"].(string); ok {
				link.LocalIP = types.OneAddr(localIP)
			}
			if peerIP, ok := linkMap["peer_ip"].(string); ok {
				link.PeerIP = types.OneAddr(peerIP)
			}

			if peerLabel != "" && link.PeerNode == "external" {
				link.PeerLabel = peerLabel
			}

			// Restore optional link name from annotation
			if name, ok := linkNamesMap[fmt.Sprintf("%d", uidValue)]; ok && name != "" {
				link.Name = name
			}
			helpers.FillLinkAttributes(&link, podName, peerPodName, linkAttrs)

			links = append(links, link)
		}
	}

	response := types.DeployRequest{
		Nodes: nodes,
		Links: links,
	}
	response.Placement = helpers.NamespacePlacement(namespace)
	// With ?layout=true the file carries the graph's layout too, so it
	// replicates the scenario with its picture.
	if c.Query("layout") == "true" {
		l, err := helpers.GetLayout(namespace)
		if err != nil {
			applog.Errorf("get-network: could not read the layout: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		if len(l.Positions) > 0 || len(l.Annotations) > 0 {
			response.Layout = &l
		}
	}

	responseJSON, err := json.MarshalIndent(response, "", "  ")
	if err != nil {
		applog.Errorf("Error serializing JSON: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not generate JSON"})
		return
	}

	c.Data(http.StatusOK, "application/json", responseJSON)
}

// GET /network/export-conf/:namespace -> the configuration applied in the
// namespace as a configure request, ready for POST /network/configure.
func ExportNetworkConf(c *gin.Context) {
	namespace := c.Param("namespace")
	conf, err := helpers.ExportNetworkConf(namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if !seesSecrets(c, namespace) {
		helpers.HideConfigSecrets(&conf)
	}
	c.JSON(http.StatusOK, conf)
}

// quotaExceeded answers the request when the namespace's owner has no room
// for the pods planned, and says so.
// normalizeExpose checks the ports the nodes declare and fills in their
// protocol, answering 400 for a bad one.
func normalizeExpose(c *gin.Context, nodes []types.NodeSpec) bool {
	for i := range nodes {
		specs, err := helpers.NormalizeExpose(nodes[i].Expose)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": fmt.Sprintf("node '%s': %v", nodes[i].Name, err)})
			return false
		}
		nodes[i].Expose = specs
	}
	return true
}

// mayExpose says whether the request's account may open a port: whoever
// reaches the route may edit the namespace, the setting decides the rest.
func mayExpose(c *gin.Context) error {
	p := PrincipalOf(c)
	return helpers.MayExpose(!auth.Enabled() || p == nil || p.IsAdmin())
}

// exposeRefused answers the request that would open ports its account may
// not open, or more than the namespace may hold.
func exposeRefused(c *gin.Context, namespace string, ports int) bool {
	if ports <= 0 {
		return false
	}
	err := mayExpose(c)
	if err == nil {
		err = helpers.CheckExposeQuota(namespace, ports)
	}
	switch {
	case err == nil:
		return false
	case errors.Is(err, helpers.ErrExposeRefused):
		applog.Warnf("%s: %v", namespace, err)
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "EXPOSE_REFUSED"})
	case errors.Is(err, helpers.ErrQuotaExceeded):
		applog.Warnf("%s: %v", namespace, err)
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "QUOTA_EXCEEDED"})
	default:
		applog.Warnf("Could not check the exposed ports of %s: %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
	return true
}

func quotaExceeded(c *gin.Context, namespace string, planned int) bool {
	err := helpers.CheckPodQuota(namespace, planned)
	if err == nil {
		return false
	}
	if errors.Is(err, helpers.ErrQuotaExceeded) {
		applog.Warnf("%s: %v", namespace, err)
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "QUOTA_EXCEEDED"})
		return true
	}
	applog.Warnf("Could not check the quota of %s: %v", namespace, err)
	c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	return true
}
