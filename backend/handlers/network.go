package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"kubendt/applog"
	"kubendt/auth"
	"kubendt/helpers"
	"kubendt/types"

	"github.com/gin-gonic/gin"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

// takeOperationLock takes the namespace's lock for a request that changes the
// lab, and answers it when another operation or someone's edit is in the way.
func takeOperationLock(c *gin.Context, namespace, operation string) (release func(), ok bool) {
	lock, acquired, err := helpers.AcquireNamespaceOperationLock(namespace, operation)
	if err != nil {
		applog.Errorf("Error acquiring lock for namespace '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not acquire operation lock"})
		return nil, false
	}
	if !acquired {
		writeOperationLockConflict(c, namespace, lock)
		return nil, false
	}
	release = func() {
		if err := helpers.ReleaseNamespaceOperationLock(namespace); err != nil {
			applog.Warnf("Could not release lock for namespace '%s': %v", namespace, err)
		}
	}
	// Again with the lock in hand, for an edit that began since the request came in.
	if editRefused(c, namespace) {
		release()
		return nil, false
	}
	return release, true
}

// namespaceRefused answers a request for a namespace that is not there or is
// not KubeNDT's.
func namespaceRefused(c *gin.Context, namespace string) bool {
	err := helpers.ValidateNamespaceEnabled(namespace)
	if err == nil {
		return false
	}
	applog.Errorf("Invalid namespace: %v", err)
	status := http.StatusInternalServerError
	switch {
	case strings.Contains(err.Error(), "does not exist"):
		status = http.StatusNotFound
	case strings.Contains(err.Error(), "is not enabled for KubeNDT"):
		status = http.StatusForbidden
	}
	c.JSON(status, gin.H{"error": err.Error()})
	return true
}

func ModifyNetwork(c *gin.Context) {
	startedAt := time.Now()
	var request helpers.ModifyRequest
	namespace := c.Param("namespace")

	// Strict JSON decoding: reject unknown fields so typos surface immediately.
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		applog.Errorf("Invalid JSON in the modify request: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	hasAdd, hasDelete := request.HasAdd(), request.HasDelete()
	hasScale, hasLayout := len(request.Scale) > 0, request.ChangesLayout()
	if request.Empty() {
		c.JSON(http.StatusBadRequest, gin.H{"error": "network-modify requires 'add', 'delete', 'update', 'scale' and/or 'positions' with content"})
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

	if namespaceRefused(c, namespace) {
		return
	}

	// Meshnet gate. Any topology change (add, delete, update or scale) creates or
	// restarts pods that the CNI has to wire, so without a running dataplane
	// they come up unwired or stuck in ContainerCreating. Only clearing a
	// topology and deleting the namespace are exempt (full teardown, no
	// rewiring). Only "missing" blocks; ?force=true overrides. A change to
	// the layout alone touches no pod, so it passes.
	var meshnetWarning *types.Warning
	meshnetPath := helpers.MeshnetPathStock
	var meshnet MeshnetStatus
	if request.ChangesLab() {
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
	// What needs nothing of the lab is checked before the lock, so a malformed
	// request waits for nobody.
	driverWarnings, ok := checkModifyAdd(c, namespace, meshnet, &request)
	if !ok {
		return
	}

	release, ok := takeOperationLock(c, namespace, "modify-network")
	if !ok {
		return
	}
	defer release()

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
	// The running pods that lose a link and the ones that get one, which
	// ModifyRestarts reads to pick the ones to recreate.
	unlinkedPods := make(map[string]struct{})
	linkedPods := make(map[string]struct{})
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

	// The last checks, against the lab as this request leaves it. Nothing is
	// written before them, so a request they refuse changes nothing.
	plan, ok := planModify(c, namespace, meshnet, request, existingNodes)
	if !ok {
		return
	}
	// What the lab no longer pulls with goes last, whatever ends the modify: an
	// updated node may go back to its old image.
	defer helpers.DropUnusedPullSecrets(namespace)
	if err := helpers.GivePullSecrets(namespace, plan.registries); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	updates, scalePlans := plan.change.Update, plan.change.Scale
	warnings = append(warnings, plan.warnings...)
	var movedShaping []string
	if request.ChangesLab() {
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
			refused(c, err)
			return
		}
		for _, p := range touchedPeers {
			unlinkedPods[p] = struct{}{}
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
			unlinkedPods[p] = struct{}{}
		}
		scaledDownPods = orphans

		existingNodes, err = helpers.GetExistingNodes(namespace)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not re-read nodes after scale-down"})
			return
		}
	}

	// Phase 2b, Update. The StatefulSets alone, so a replica the scale-up makes
	// is already of the new node. Until its pods are recreated below, whatever
	// ends the modify leaves the nodes as they were.
	recreating := false
	if len(updates) > 0 {
		defer func() {
			if recreating {
				return
			}
			if err := helpers.UndoNodeUpdates(namespace, updates); err != nil {
				applog.Errorf("Modify in %s: %v", namespace, err)
			}
		}()
		links, err := helpers.LinksWithEveryAddress(namespace)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		mountWarnings, err := helpers.WriteNodeUpdates(namespace, updates, append(links, request.Add.Links...))
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		warnings = append(warnings, mountWarnings...)
		if existingNodes, err = helpers.GetExistingNodes(namespace); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not re-read nodes after the update"})
			return
		}
	}

	if err := helpers.DropLeftovers(namespace, scaleUps, request.Add.Nodes); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// Phase 2c, Scale-up. Pre-prepare add-link UIDs so the Topology CRDs
	// written here and the peer-side upsert in ApplyAdd share the same UID
	// before Meshnet CNI ADD fires.
	// preparedAddLinks stays every link the request adds. request.Add.Links
	// loses below the ones the scale-up writes, which the add phase must not
	// declare again and are only the new nodes' to know.
	preparedAddLinks := request.Add.Links
	var scaledLinks []types.LinkSpec
	if len(scaleUps) > 0 {
		// Effective topology view = existing nodes (with scaled replicas) + add.nodes.
		afterScale := helpers.ApplyEffectiveReplicasToNodes(existingNodes, scaleUps)
		allNodesAfter := make([]types.NodeSpec, 0, len(afterScale)+len(request.Add.Nodes))
		allNodesAfter = append(allNodesAfter, afterScale...)
		allNodesAfter = append(allNodesAfter, request.Add.Nodes...)

		if len(request.Add.Links) > 0 {
			prepared, err := helpers.PrepareUniqueLinkUIDs(namespace, request.Add.Links)
			if err != nil {
				refused(c, err)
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
			linkedPods[p] = struct{}{}
		}

		// Drop links scale-up already wrote, otherwise the add-phase
		// validator sees the interface as already in use and rejects.
		if len(consumedUIDs) > 0 {
			filtered := make([]types.LinkSpec, 0, len(request.Add.Links))
			for _, link := range request.Add.Links {
				if link.UID != nil {
					if _, consumed := consumedUIDs[*link.UID]; consumed {
						scaledLinks = append(scaledLinks, link)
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
		newAddPods, touchedPeers, addWarnings, err := helpers.ApplyAddToExistingTopology(namespace, types.DeployRequest{Nodes: request.Add.Nodes, Links: request.Add.Links}, scaledLinks, existingNodes)
		if err != nil {
			refused(c, err)
			return
		}
		warnings = append(warnings, addWarnings...)
		for _, p := range newAddPods {
			newPodsToWait[p] = struct{}{}
		}
		for _, p := range touchedPeers {
			linkedPods[p] = struct{}{}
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
	restartSet := make(map[string]struct{})
	for p, why := range (helpers.ModifyRestarts{Nodes: finalNodes, AddLinks: preparedAddLinks, Updates: updates,
		Unlinked: unlinkedPods, Linked: linkedPods, New: newPodsToWait, Gone: podSet(scaledDownPods), ForkPath: forkPath}).Pods(namespace) {
		restartSet[p] = struct{}{}
		applog.Infof("Modify: recreating %s: %s", p, why)
	}
	updatedPods := map[string]bool{}
	for _, u := range updates {
		if u.Recreate {
			for _, p := range u.Pods(finalNodes) {
				updatedPods[p] = true
			}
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
	recreating = true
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
		tls, waitErr := helpers.WaitForModify(namespace, waitList, updates, finalNodes, startedAt, forkPath)
		// Before anything is replayed, or read for what a link end declares.
		warnings = append(warnings, helpers.DropOldConfiguration(namespace, updates, finalNodes)...)
		if waitErr != nil {
			c.JSON(http.StatusInternalServerError, notUpdated(waitErr, updates, warnings))
			return
		}
		if helpers.FailedUpdatesError(updates) != nil {
			if finalNodes, err = helpers.GetExistingNodes(namespace); err != nil {
				c.JSON(http.StatusInternalServerError, notUpdated(err, updates, warnings))
				return
			}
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
		declared := helpers.DeclaredEndsOnPath(namespace, forkPath)
		var peers, updated []string
		for _, p := range restartedPods {
			if updatedPods[p] {
				updated = append(updated, p)
			} else {
				peers = append(peers, p)
			}
		}
		warnings = append(warnings, helpers.ReplayUpdatedPods(namespace, updated, declared)...)
		if err := helpers.ReplayDriverOperationsForPods(namespace, peers, declared); err != nil {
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
			[]map[string]struct{}{newPodsToWait, unlinkedPods, linkedPods},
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

	// The links changed in place, now that every pod of theirs runs. The pass
	// below gives them their MTU and their kind's speed.
	if len(plan.links) > 0 {
		warnings = append(warnings, helpers.ApplyLinkUpdates(namespace, plan.links, helpers.DeclaredEndsOnPath(namespace, forkPath))...)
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
	if shown := append(slices.Clone(preparedAddLinks), helpers.LinksAfter(plan.links)...); meshnet.LinkKinds && len(helpers.LinksWithKinds(shown)) > 0 {
		warnings = append(warnings, helpers.ShapingAboveLinks(namespace, helpers.LinkEnds(shown, finalNodes))...)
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

	if err := helpers.SettleNodeUpdates(namespace, updates, finalNodes); err != nil {
		applog.Warnf("Could not settle the ports of the updated nodes of '%s': %v", namespace, err)
		warnings = append(warnings, types.Warning{Kind: "ports_not_exposed", Detail: err.Error()})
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

	// The rest of the request is in, a node that went back is not as asked.
	if err := helpers.FailedUpdatesError(updates); err != nil {
		err = fmt.Errorf("%w; it is back as it was, with the rest of the request applied", err)
		c.JSON(http.StatusInternalServerError, notUpdated(err, updates, warnings))
		return
	}

	updatedNodes := make([]string, 0, len(updates))
	for _, u := range updates {
		updatedNodes = append(updatedNodes, u.After.Name)
	}
	updatedLinks := make([]string, 0, len(plan.links))
	for _, l := range plan.links {
		updatedLinks = append(updatedLinks, l.String())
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
		"updated_nodes":    updatedNodes,
		"updated_links":    updatedLinks,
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

// notUpdated is the answer of a modify that could not leave a node as asked:
// the ones back as they were, with why and the end of their logs.
func notUpdated(err error, updates []*helpers.NodeChange, warnings []types.Warning) gin.H {
	out := gin.H{"error": err.Error(), "warnings": warnings}
	var nodes []string
	var logs []types.PodLogTail
	for _, u := range updates {
		if u.Failure != nil {
			nodes = append(nodes, u.After.Name)
			logs = append(logs, u.Logs...)
		}
	}
	if len(nodes) > 0 {
		out["not_updated"] = nodes
	}
	if len(logs) > 0 {
		out["pod_logs"] = logs
	}
	return out
}

// refused answers a check that failed: a 400 for what the request asks,
// a 500 for what could not be read.
func refused(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	if text, asked := strings.CutPrefix(err.Error(), "VALIDATION:"); asked {
		status, err = http.StatusBadRequest, errors.New(text)
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

func podSet(pods []string) map[string]struct{} {
	set := make(map[string]struct{}, len(pods))
	for _, p := range pods {
		set[p] = struct{}{}
	}
	return set
}

// deployPlan is a topology that may be deployed, with nothing made yet.
type deployPlan struct {
	warnings []types.Warning
	// The registries its images are pulled from.
	registries []helpers.Registry
	placement  string
}

// planDeploy checks a topology for a namespace with none, and what the account
// may do, and fills in what it leaves out. It answers the request when it
// refuses it.
func planDeploy(c *gin.Context, namespace string, request *types.DeployRequest) (plan deployPlan, ok bool) {
	var err error
	if plan.warnings, err = helpers.CheckTopology(namespace, request); err != nil {
		refused(c, err)
		return plan, false
	}
	if quotaExceeded(c, namespace, helpers.PodsAfterModify(nil, nil, nil, request.Nodes)) {
		return plan, false
	}
	if exposeRefused(c, namespace, helpers.DeclaredPorts(request.Nodes)) || externalRefused(c, namespace, request.Links) {
		return plan, false
	}
	images := make([]*types.NodeSpec, 0, len(request.Nodes))
	for i := range request.Nodes {
		images = append(images, &request.Nodes[i])
	}
	if plan.registries, ok = pullsResolved(c, namespace, images, nil); !ok {
		return plan, false
	}
	if plan.placement, err = helpers.ResolvePlacement(request.Placement); err != nil {
		applog.Errorf("%v", err)
		status := http.StatusBadRequest
		if request.Placement == "" {
			status = http.StatusInternalServerError
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return plan, false
	}
	// Each link has one uid for the whole request, so the Topologies of its two
	// ends do not end up with one each.
	request.Links = helpers.SanitizeLinksForQemuNodes(request.Links, request.Nodes)
	if request.Links, err = helpers.PrepareUniqueLinkUIDs(namespace, request.Links); err != nil {
		refused(c, err)
		return plan, false
	}
	return plan, true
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

	// 2. Validate namespace
	if namespaceRefused(c, namespace) {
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

	release, ok := takeOperationLock(c, namespace, "deploy-network")
	if !ok {
		return
	}
	defer release()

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

	// 3. Everything is checked before anything exists.
	plan, ok := planDeploy(c, namespace, &request)
	if !ok {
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

	if err := helpers.GivePullSecrets(namespace, plan.registries); err != nil {
		undo(err)
		return
	}

	// 6. Create topology for each real pod, with or without links
	for _, node := range request.Nodes {
		if err := helpers.CreateTopologyObject(namespace, node, request.Links, request.Nodes); err != nil {
			undo(err)
			return
		}
	}

	// 7. Create mounts
	warnings := append(make([]types.Warning, 0), plan.warnings...)
	if meshnetWarning != nil {
		warnings = append(warnings, *meshnetWarning)
	}
	validMountsMap, mountWarnings, err := helpers.PrepareMounts(namespace, request.Nodes)
	if err != nil {
		undo(err)
		return
	}
	warnings = append(warnings, mountWarnings...)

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
	if err := helpers.SetNamespacePlacement(namespace, plan.placement); err != nil {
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

	if namespaceRefused(c, namespace) {
		return
	}

	release, ok := takeOperationLock(c, namespace, "clear-topology")
	if !ok {
		return
	}
	defer release()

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

func GetNetwork(c *gin.Context) {
	namespace := c.Param("namespace")

	// Validate namespace
	if namespaceRefused(c, namespace) {
		return
	}

	response, err := helpers.ReadTopology(namespace)
	if err != nil {
		applog.Errorf("get-network: could not read the topology of namespace %s: %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read the topology"})
		return
	}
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

// externalRefused answers the request whose new links go to the external
// network where an admin turned it off, for the admins too.
func externalRefused(c *gin.Context, namespace string, links []types.LinkSpec) bool {
	err := helpers.CheckExternal(namespace, links)
	switch {
	case err == nil:
		return false
	case errors.Is(err, helpers.ErrExternalRefused):
		applog.Warnf("%s: %v", namespace, err)
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "EXTERNAL_REFUSED"})
	default:
		applog.Errorf("Could not tell whether '%s' may use the external network: %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
	return true
}

// What a namespace says of being configured, variables so the tests can
// answer without a cluster.
var (
	checkConfiguration = helpers.CheckConfiguration
	configurationOn    = helpers.ConfigurationOn
)

// configurationRefused answers the request whose actions configure a node
// where the namespace's owner turned that off, for the owner too. A namespace
// that is not there is left to the rest of the request to say.
func configurationRefused(c *gin.Context, namespace string, targets []types.PodConfig) bool {
	err := checkConfiguration(namespace, targets)
	switch {
	case err == nil, apierrors.IsNotFound(err):
		return false
	case errors.Is(err, helpers.ErrConfigurationOff):
		applog.Warnf("%s: %v", namespace, err)
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "CONFIGURATION_OFF"})
	default:
		applog.Errorf("Could not tell whether '%s' may be configured: %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
	}
	return true
}

// pullsResolved finds which private registry each node's image is of, before
// being the updated ones as they are. It answers the request when the namespace may not use
// one of them.
func pullsResolved(c *gin.Context, namespace string, nodes []*types.NodeSpec, before []types.NodeSpec) ([]helpers.Registry, bool) {
	registries, err := helpers.ResolvePulls(namespace, nodes, before)
	if errors.Is(err, helpers.ErrRegistryRefused) {
		applog.Warnf("%s: %v", namespace, err)
		c.JSON(http.StatusForbidden, gin.H{"error": err.Error(), "code": "REGISTRY_REFUSED"})
		return nil, false
	}
	if err != nil {
		applog.Errorf("Could not tell the registries of the images of '%s': %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return nil, false
	}
	return registries, true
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
