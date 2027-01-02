package handlers

import (
	"encoding/json"
	"fmt"
	"kubendt/applog"
	"kubendt/helpers"
	"kubendt/types"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

func ConfigureNetwork(c *gin.Context) {
	startedAt := time.Now()
	namespace := c.Param("namespace")
	var req types.ConfigureNetworkRequest

	// Strict JSON decoding: reject unknown fields so typos like 'typee' or
	// 'replicaas' are caught with a clear error instead of being silently dropped.
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&req); err != nil {
		applog.Errorf("Error parsing JSON: %v", err)
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	// Asked before anything of the request is kept.
	if configurationRefused(c, namespace, req.Targets) {
		return
	}

	// A link entry is shorthand for actions on the interfaces of its two ends.
	// It is resolved against the topology up front, so a wrong link is a 400
	// instead of a half-applied request.
	linkTargets, err := helpers.ExpandLinkShaping(namespace, req.Links)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	req.Targets = append(req.Targets, linkTargets...)
	// A link entry may change the link's kind, kept with the link: the daemon
	// changes the link's speed in place. Checked before anything is written.
	var meshnet MeshnetStatus
	meshnetRead := false
	asked, err := helpers.LinkKindsAsked(req.Links)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(asked) > 0 {
		meshnet, _ = fullMeshnetStatus(c.Request.Context())
		meshnetRead = true
		if !meshnet.LinkKinds {
			refuseLinkKinds(c, asked)
			return
		}
	}
	kinds, err := helpers.PlanLinkKinds(namespace, req.Links)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// A link entry may also set the link's MTU: kept as a property of the
	// link and written by the MTU pass on both ends once the actions ran.
	mtuPods, err := helpers.RecordLinkMTUs(namespace, req.Links)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	kindEnds, err := kinds.Record(namespace)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	// One target per pod, in request order, so a pod named twice is one job.
	req.Targets = helpers.MergeTargetsByPod(namespace, req.Targets)

	// A pod whose configuration is being put back, by a Restart or by the
	// recovery of a pod Kubernetes recreated, takes nothing else meanwhile.
	if claims, err := helpers.PodClaims(namespace); err == nil && len(claims) > 0 {
		for _, t := range req.Targets {
			// A target may name its node, and the claim is on the pod.
			pod := t.Pod
			if resolved, err := helpers.ResolvePodReference(namespace, t.Pod); err == nil {
				pod = resolved
			}
			if claim := claims[pod]; claim != nil {
				c.JSON(http.StatusConflict, gin.H{
					"error":             fmt.Sprintf("Pod '%s' has a %s in progress, configure it once it ends", pod, claim.OperationType),
					"current_operation": claim.OperationType,
					"started_at":        claim.StartedAt,
				})
				return
			}
		}
	}

	// On KubeNDT Meshnet's path the shaping of a link end is declared in its
	// Topology: the qdisc actions on those ends run nothing in the pod and the
	// history they leave is declared once they are done.
	shaping := slices.ContainsFunc(req.Targets, func(t types.PodConfig) bool {
		return slices.ContainsFunc(t.Actions, func(a types.ActionEntry) bool { return a.Type == "add_qdisc" || a.Type == "del_qdisc" })
	})
	var declared map[string]map[string]bool
	var moved []string
	if shaping || len(mtuPods) > 0 || len(kindEnds) > 0 {
		if !meshnetRead {
			meshnet, _ = fullMeshnetStatus(c.Request.Context())
		}
		var err error
		if moved, err = placeShaping(namespace, meshnet, nil); err != nil {
			applog.Warnf("Configure: %v", err)
		}
		if shaping {
			declared = helpers.DeclaredEndsOnPath(namespace, meshnet.Path == helpers.MeshnetPathFork)
		}
	}
	// A kind is declared only where the daemon keeps the links. Taking one
	// away elsewhere only forgets it.
	kindsDeclared := len(kindEnds) > 0 && meshnet.Path == helpers.MeshnetPathFork

	type ErrorEntry struct {
		Pod    string `json:"pod"`
		Driver string `json:"driver"`
		Error  string `json:"error"`
	}

	type ActionResult struct {
		Pod         string   `json:"pod"`
		ResolvedPod string   `json:"resolved_pod,omitempty"`
		Driver      string   `json:"driver"`
		Action      string   `json:"action"`
		Status      string   `json:"status"`
		Commands    []string `json:"commands,omitempty"`
		Output      string   `json:"output,omitempty"`
		Error       string   `json:"error,omitempty"`
		PodTookMs   float64  `json:"pod_took_ms,omitempty"`
	}

	type podProcessResult struct {
		index         int
		errorList     []ErrorEntry
		actionResults []ActionResult
		successes     int
		failures      int
		skipped       int
		warnings      []types.Warning
	}

	processPod := func(index int, podConfig types.PodConfig) podProcessResult {
		podStart := time.Now()
		result := podProcessResult{index: index}

		podName, err := helpers.ResolvePodReference(namespace, podConfig.Pod)
		if err != nil {
			applog.Errorf("Could not resolve pod '%s': %v", podConfig.Pod, err)
			for _, action := range podConfig.Actions {
				result.errorList = append(result.errorList, ErrorEntry{
					Pod:    podConfig.Pod,
					Driver: "unknown",
					Error:  err.Error(),
				})
				result.actionResults = append(result.actionResults, ActionResult{
					Pod:    podConfig.Pod,
					Driver: "unknown",
					Action: action.Type,
					Status: "failed",
					Error:  err.Error(),
				})
				result.failures++
			}
			return result
		}

		// Driver lookup is non-fatal: universal actions (custom, traffic
		// control) run without one, the rest fail in the plan.
		driver, driverErr := helpers.GetDriverForPod(namespace, podName)
		driverType := ""
		if driverErr != nil {
			applog.Warnf("No driver for pod '%s': %v (universal actions will still run)", podName, driverErr)
		} else {
			driverType = helpers.HistoryDriverType(driver)
		}

		// History older than the pod belongs to a previous incarnation and must
		// not make an action look already applied. Without the timestamp we fall
		// back to matching by payload alone.
		podCreated, podErr := helpers.PodCreationTime(namespace, podName)
		if podErr != nil {
			applog.Warnf("Could not read creation time of pod '%s': %v (duplicate check by payload only)", podName, podErr)
		}

		// The pod's history is read once and written once at the end, so a
		// request of many actions costs one object write per pod.
		history, historyErr := helpers.OpenPodHistory(namespace, podName)

		plans := helpers.PlanActions(namespace, podName, driver, driverErr, podConfig.Actions)
		if historyErr == nil {
			history.Of(driver)
			helpers.RoutesLeaveWithInterfaces(namespace, podName, driver, plans, history.Operations())
		}
		// Earlier actions of this request that will run: one of them may take
		// down the state a later one writes (an undo, a program load), and
		// then the later one is not a duplicate of the history.
		var earlier []types.ActionEntry
		for i := range plans {
			p := &plans[i]
			if p.Err != nil || !p.Flags.Persist {
				continue
			}
			if historyErr != nil {
				p.Err = historyErr
				continue
			}
			// A repeatable action (custom) runs every time it is asked for.
			if p.Desc != nil && p.Desc.Repeatable {
				continue
			}
			if history.AppliedSince(driverType, p.Action, helpers.AppliedNoEarlierThan(namespace, podName, p.Commands, podCreated)) && !slices.ContainsFunc(earlier, func(e types.ActionEntry) bool { return helpers.ClearsStateOf(e, p.Action, history.Operations()) }) {
				p.Skip = "duplicate operation: already applied to this pod with the same payload"
				continue
			}
			earlier = append(earlier, p.Action)
		}
		if historyErr == nil {
			over := helpers.GateDeclaredShaping(plans, declared[podName], history.Operations())
			result.warnings = helpers.ShapingStillDeclared(podName, over)
		}

		var persisted []int
		fail := func(p helpers.PlannedAction, err error, commands []string) {
			result.errorList = append(result.errorList, ErrorEntry{Pod: podConfig.Pod, Driver: driverType, Error: err.Error()})
			result.actionResults = append(result.actionResults, ActionResult{
				Pod:         podConfig.Pod,
				ResolvedPod: podName,
				Driver:      driverType,
				Action:      p.Action.Type,
				Status:      "failed",
				Commands:    commands,
				Error:       err.Error(),
			})
			result.failures++
		}
		record := func(p helpers.PlannedAction, o helpers.ActionOutcome) {
			switch {
			case p.Skip != "":
				result.actionResults = append(result.actionResults, ActionResult{
					Pod:         podConfig.Pod,
					ResolvedPod: podName,
					Driver:      driverType,
					Action:      p.Action.Type,
					Status:      "skipped",
					Error:       p.Skip,
				})
				result.skipped++
			case p.Err != nil:
				applog.Errorf("Error resolving action '%s' on '%s': %v", p.Action.Type, podName, p.Err)
				fail(p, p.Err, nil)
			case o.Err != nil:
				fail(p, o.Err, p.CommandStrings())
			default:
				if p.Flags.Persist {
					history.Save(driverType, p.Action)
					persisted = append(persisted, len(result.actionResults))
				}
				result.actionResults = append(result.actionResults, ActionResult{
					Pod:         podConfig.Pod,
					ResolvedPod: podName,
					Driver:      driverType,
					Action:      p.Action.Type,
					Status:      "success",
					Commands:    p.CommandStrings(),
					Output:      o.Output,
				})
				result.successes++
			}
		}
		// The run is cut after a link_up: its interface gets back what the
		// kernel dropped when it went down before the next action runs, which
		// may be a route through it, and with the history as the actions
		// before it left it.
		cleared := false
		for start := 0; start < len(plans); {
			end := start
			for end < len(plans) && !helpers.RestoresInterface(plans[end]) {
				end++
			}
			up := end < len(plans)
			if up {
				end++
			}
			outcomes, _ := helpers.RunPlannedActions(namespace, podName, plans[start:end], helpers.RunOptions{})
			for i, o := range outcomes {
				record(plans[start+i], o)
				cleared = cleared || (o.Ran && o.Err == nil && helpers.ClearsState(plans[start+i].Action.Type))
			}
			if last := outcomes[len(outcomes)-1]; up && last.Ran && last.Err == nil {
				result.warnings = append(result.warnings, helpers.RestoreInterface(namespace, podName, driver, plans[end-1].Action.Iface, history.Operations())...)
			}
			start = end
		}
		// What the undos emptied and only the node can tell goes once, after
		// the pod's last action.
		result.warnings = append(result.warnings, helpers.Tidy(namespace, podName, driver, cleared)...)
		// An action that ran but is not in the history would not survive a
		// restart, so it is reported as failed, as it always was.
		if len(persisted) > 0 {
			if persistErr := history.Commit(); persistErr != nil {
				err := fmt.Errorf("operation executed but could not persist history: %v", persistErr)
				applog.Errorf("%v", err)
				for _, idx := range persisted {
					r := &result.actionResults[idx]
					r.Status, r.Error = "failed", err.Error()
					result.errorList = append(result.errorList, ErrorEntry{Pod: podConfig.Pod, Driver: driverType, Error: err.Error()})
					result.successes--
					result.failures++
				}
			}
		}

		// Stamp per-pod timing on every ActionResult of this pod.
		podTookMs := float64(time.Since(podStart).Milliseconds())
		for j := range result.actionResults {
			result.actionResults[j].PodTookMs = podTookMs
		}

		return result
	}

	poolSize := runtime.NumCPU()
	if poolSize > len(req.Targets) {
		poolSize = len(req.Targets)
	}
	if poolSize < 1 {
		poolSize = 1
	}

	jobs := make(chan podProcessResult, len(req.Targets))
	results := make(chan podProcessResult, len(req.Targets))

	var wg sync.WaitGroup
	for i := 0; i < poolSize; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				results <- processPod(job.index, req.Targets[job.index])
			}
		}()
	}

	for i := range req.Targets {
		jobs <- podProcessResult{index: i}
	}
	close(jobs)

	go func() {
		wg.Wait()
		close(results)
	}()

	podResultsByIndex := make([]podProcessResult, len(req.Targets))
	for result := range results {
		podResultsByIndex[result.index] = result
	}

	errorList := make([]ErrorEntry, 0)
	actionResults := make([]ActionResult, 0)
	successes := 0
	failures := 0
	skipped := 0
	for _, result := range podResultsByIndex {
		errorList = append(errorList, result.errorList...)
		actionResults = append(actionResults, result.actionResults...)
		successes += result.successes
		failures += result.failures
		skipped += result.skipped
	}

	// Sum the first ActionResult's PodTookMs per pod to get the sequential-equivalent
	// total (i.e. what the wall time would be if pods were processed one by one).
	seqMs := 0.0
	for _, r := range podResultsByIndex {
		if len(r.actionResults) > 0 {
			seqMs += r.actionResults[0].PodTookMs
		}
	}
	seqSecs := seqMs / 1000.0

	response := gin.H{}
	var warnings []types.Warning
	for _, r := range podResultsByIndex {
		warnings = append(warnings, r.warnings...)
	}
	if declared != nil || kindsDeclared {
		written, err := helpers.DeclareLinks(namespace, nil, nil)
		if err != nil {
			errorList = append(errorList, ErrorEntry{Error: "the shaping or the link's kind is kept but not declared: " + err.Error()})
			failures++
		}
		// The answer waits for the daemon to carry what was declared. What it
		// refused is an error, what it has not shown in time a warning.
		for _, u := range awaitShaping(namespace, meshnet, moved, written) {
			if u.Why != "" {
				errorList = append(errorList, ErrorEntry{Pod: u.Pod, Error: u.Detail()})
				failures++
			} else {
				warnings = append(warnings, helpers.ShapingWarnings([]helpers.ShapingUnapplied{u})...)
			}
		}
		if meshnet.LinkKinds {
			warnings = append(warnings, helpers.ShapingAboveLinks(namespace, shapedEnds(namespace, req.Targets, kindEnds))...)
		}
	}
	// The link pass writes a changed MTU, and tells the nodes that reckon with
	// it the speed a changed kind gives their interfaces.
	passPods := maps.Clone(mtuPods)
	for end := range kindEnds {
		if passPods == nil {
			passPods = map[string]bool{}
		}
		pod, _, _ := strings.Cut(end, "/")
		passPods[pod] = true
	}
	if len(passPods) > 0 {
		mtuPass, mtuErr := helpers.LinkPass(namespace, nil, passPods, meshnet.Path == helpers.MeshnetPathFork)
		if mtuErr != nil {
			errorList = append(errorList, ErrorEntry{Error: mtuErr.Error()})
			failures++
		} else {
			if len(mtuPods) > 0 {
				response["link_mtu"] = mtuPass
			}
			warnings = append(warnings, mtuPass.Warnings...)
		}
	}
	if len(warnings) > 0 {
		response["warnings"] = warnings
	}

	status := "success"
	if len(errorList) > 0 {
		status = "completed_with_errors"
	}
	took := time.Since(startedAt)

	speedup := 0.0
	if took.Seconds() > 0 {
		speedup = seqSecs / took.Seconds()
	}

	response["status"] = status
	response["successes"] = successes
	response["failures"] = failures
	response["skipped"] = skipped
	response["errors"] = errorList
	response["action_results"] = actionResults
	response["took_time"] = gin.H{
		"total":                 fmt.Sprintf("%.2fs", took.Seconds()),
		"sequential_equivalent": fmt.Sprintf("%.2fs", seqSecs),
	}
	response["speedup"] = speedup
	c.JSON(http.StatusOK, response)
}

// shapedEnds names the ends a configure shaped or gave a kind, as pod/iface.
func shapedEnds(namespace string, targets []types.PodConfig, kindEnds map[string]bool) map[string]bool {
	out := maps.Clone(kindEnds)
	if out == nil {
		out = map[string]bool{}
	}
	for _, t := range targets {
		pod, err := helpers.ResolvePodReference(namespace, t.Pod)
		if err != nil {
			continue
		}
		for _, a := range t.Actions {
			if a.Type == "add_qdisc" {
				out[pod+"/"+a.Iface] = true
			}
		}
	}
	return out
}
