package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	"kubendt/applog"
	"kubendt/helpers"
	"kubendt/types"

	"github.com/gin-gonic/gin"
)

// modifyPlan is a modify that passed every check, with nothing written yet.
type modifyPlan struct {
	change   helpers.ModifyChange
	links    []helpers.LinkChange
	warnings []types.Warning
	// The registries its new images are pulled from.
	registries []helpers.Registry
}

// checkModifyAdd checks what a modify adds as far as it can be without the lab
// and fills in its nodes' drivers. It answers the request when it refuses it.
func checkModifyAdd(c *gin.Context, namespace string, meshnet MeshnetStatus, request *helpers.ModifyRequest) ([]types.Warning, bool) {
	if linkKindsRefused(c, meshnet, request.Add.Links) {
		return nil, false
	}
	nodes, links := request.Add.Nodes, request.Add.Links
	bad := func(err error) ([]types.Warning, bool) {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return nil, false
	}
	for i := range nodes {
		var err error
		if nodes[i].Expose, err = helpers.NormalizeExpose(nodes[i].Expose); err != nil {
			return bad(fmt.Errorf("node '%s': %w", nodes[i].Name, err))
		}
	}
	var warnings []types.Warning
	if len(nodes) > 0 {
		var err error
		if warnings, err = helpers.ResolveDriversForNodes(nodes); err != nil {
			return bad(err)
		}
		if err := helpers.ValidateNodeInputs(namespace, nodes); err != nil {
			return bad(err)
		}
	}
	if err := helpers.ValidateLinkIPs(links); err != nil {
		return bad(err)
	}
	if err := helpers.ValidateLinkAttributes(links); err != nil {
		return bad(err)
	}
	return warnings, true
}

// planModify checks a modify against the lab, its nodes the existing ones, and
// against what the account may do. It answers the request when it refuses it.
func planModify(c *gin.Context, namespace string, meshnet MeshnetStatus, request helpers.ModifyRequest, existing []types.NodeSpec) (plan modifyPlan, ok bool) {
	added := make(map[string]struct{}, len(request.Add.Nodes))
	for _, n := range request.Add.Nodes {
		added[n.Name] = struct{}{}
	}
	deleted := make(map[string]struct{}, len(request.Delete.Nodes))
	for _, name := range request.Delete.Nodes {
		deleted[name] = struct{}{}
	}
	updates, warnings, err := helpers.PlanNodeUpdates(namespace, request.Update.Nodes, request.Scale, deleted)
	if err != nil {
		refused(c, err)
		return plan, false
	}
	// A replica the same request adds is one of the updated node.
	scale, err := helpers.BuildScalePlans(request.Scale, helpers.NodesAfterUpdates(existing, updates), added, deleted)
	if err != nil {
		refused(c, err)
		return plan, false
	}
	if quotaExceeded(c, namespace, helpers.PodsAfterModify(existing, deleted, scale, request.Add.Nodes)) {
		return plan, false
	}
	var images []*types.NodeSpec
	for i := range request.Add.Nodes {
		images = append(images, &request.Add.Nodes[i])
	}
	before := make([]types.NodeSpec, 0, len(updates))
	for _, u := range updates {
		images, before = append(images, &u.After), append(before, u.Before)
	}
	if plan.registries, ok = pullsResolved(c, namespace, images, before); !ok {
		return plan, false
	}
	// A new node's ports and the ones a new replica inherits are opened by
	// this request, so its account answers for them.
	opened := helpers.DeclaredPorts(request.Add.Nodes)
	for _, p := range scale {
		if grown := p.NewReplicas - p.CurrentReplicas; grown > 0 {
			opened += grown * len(p.Node.Expose)
		}
	}
	for _, u := range updates {
		opened += u.Before.Replicas * len(u.OpenedPorts())
	}
	if exposeRefused(c, namespace, opened) || externalRefused(c, namespace, request.Add.Links) {
		return plan, false
	}

	plan.warnings = warnings
	plan.change = helpers.ModifyChange{DeleteNodes: request.Delete.Nodes, DeleteLinks: request.Delete.Links, Update: updates, Scale: scale,
		AddNodes: request.Add.Nodes, AddLinks: request.Add.Links}
	if plan.links, err = helpers.PlanLinkUpdates(namespace, request.Update.Links, plan.change, existing); err == nil {
		err = helpers.CheckModify(namespace, plan.change, existing)
	}
	if err != nil {
		refused(c, err)
		return plan, false
	}
	// A link that keeps the kind it had asks nothing new of the cluster.
	kinds := slices.DeleteFunc(slices.Clone(plan.links), func(l helpers.LinkChange) bool { return l.Before.Kind == l.After.Kind })
	return plan, !linkKindsRefused(c, meshnet, helpers.LinksAfter(kinds))
}

// diffFromNothing is the difference of a namespace with no topology: what takes
// it there is a deploy, which is checked as one.
func diffFromNothing(c *gin.Context, namespace string, wanted types.DeployRequest) {
	if len(helpers.LinksWithKinds(wanted.Links)) > 0 {
		meshnet, _ := fullMeshnetStatus(c.Request.Context())
		if linkKindsRefused(c, meshnet, wanted.Links) {
			return
		}
	}
	plan, ok := planDeploy(c, namespace, &wanted)
	if !ok {
		return
	}
	pods := []types.PodEffect{}
	for _, n := range wanted.Nodes {
		for i := range n.Replicas {
			pods = append(pods, types.PodEffect{Pod: fmt.Sprintf("%s-%d", n.Name, i), Change: helpers.PodCreated})
		}
	}
	c.JSON(http.StatusOK, gin.H{"same": false, "deploy": true, "modify": helpers.ModifyRequest{}, "pods": pods, "warnings": append([]types.Warning{}, plan.warnings...)})
}

// DiffNetwork says what modify turns the lab into the topology of the body and
// what that does to its pods. It changes nothing.
func DiffNetwork(c *gin.Context) {
	var wanted types.DeployRequest
	namespace := c.Param("namespace")
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wanted); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if namespaceRefused(c, namespace) {
		return
	}
	// In the middle of an operation the lab is neither what it was nor what it
	// will be.
	lock, err := helpers.GetNamespaceOperationLock(namespace)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if lock != nil {
		writeOperationLockConflict(c, namespace, lock)
		return
	}
	existing, err := helpers.GetExistingNodes(namespace)
	if err != nil {
		applog.Errorf("Difference of '%s': could not read its nodes: %v", namespace, err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not read existing nodes"})
		return
	}
	if len(existing) == 0 {
		diffFromNothing(c, namespace, wanted)
		return
	}

	modify, warnings, err := helpers.DiffTopology(namespace, wanted)
	if err != nil {
		refused(c, err)
		return
	}
	pods := []types.PodEffect{}
	if modify.ChangesLab() {
		meshnet, _ := fullMeshnetStatus(c.Request.Context())
		// The checks fill in the added nodes, and the answer has them as sent.
		filled := modify
		filled.Add.Nodes = slices.Clone(modify.Add.Nodes)
		added, ok := checkModifyAdd(c, namespace, meshnet, &filled)
		if !ok {
			return
		}
		plan, ok := planModify(c, namespace, meshnet, filled, existing)
		if !ok {
			return
		}
		warnings = slices.Concat(added, plan.warnings, warnings)
		if pods, err = helpers.ModifyEffects(namespace, plan.change, existing, meshnet.Path == helpers.MeshnetPathFork); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
	}
	if warnings == nil {
		warnings = []types.Warning{}
	}
	c.JSON(http.StatusOK, gin.H{"same": modify.Empty(), "modify": modify, "pods": pods, "warnings": warnings})
}
