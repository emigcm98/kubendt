package helpers

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"kubendt/applog"
	"kubendt/kubeclient"
	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type desiredLink struct {
	PodA string
	IfA  string
	PodB string
	IfB  string
}

type linkIssue struct {
	PodA       string
	PodB       string
	MissingA   []string // missing ifaces on PodA (from IfA only, but kept as slice for logging/extensibility)
	MissingB   []string
	ReasonA    []string // same length as MissingA
	ReasonB    []string
	DisplayKey string // stable string for sorting/logging
}

// HealMissingInterfaces is the bounded heal pass that runs after a deploy or a
// modify. It checks that every declared link has its interface present in
// both pods and, when one is missing, restarts the affected endpoint and
// replays its operation history, for at most maxRounds rounds. It is not a
// controller loop: nothing watches the cluster in between operations, the
// pass is triggered by the backend, does a fixed amount of work and returns.
// It also returns what it read, per pod the interfaces with their MTU, so
// the MTU pass that follows does not exec into the same pods again; a pod
// restarted here, and its neighbours, are dropped until read again. forkPath
// picks the MTU pass the restarted pods get.
func HealMissingInterfaces(namespace string, nodes []types.NodeSpec, links []types.LinkSpec, maxRounds int, forkPath bool) (map[string]map[string]int, error) {
	if maxRounds <= 0 {
		maxRounds = 2
	}

	podType := buildPodTypeMap(nodes)
	desired := buildDesiredResolvedLinks(nodes, links)
	reads := map[string]map[string]int{}

	if len(desired) == 0 {
		applog.Infof("Heal: no links to validate.")
		return reads, nil
	}

	for round := 1; round <= maxRounds; round++ {
		applog.Infof("Heal pass %d/%d: validating expected interfaces (by links, restart 1 endpoint per link)...", round, maxRounds)

		// On the stock Meshnet, which pods it holds as alive, read each round:
		// a restart changes it.
		var alive map[string]bool
		if !forkPath {
			alive, _ = MeshnetAlive(namespace)
		}

		// 1) Collect missing per pod (count) + per link (pretty logs)
		missingCountByPod := make(map[string]int)
		issues, roundReads := collectLinkIssues(namespace, desired, missingCountByPod)
		mergeReads(reads, roundReads)

		// A Ready pod normally has every interface already (CNI ADD finishes
		// before its container starts), so a miss right after Ready is more
		// likely a race than a broken link. Re-check the affected links a few
		// times before restarting anything, restarts are the expensive path.
		if round == 1 && len(issues) > 0 {
			issues = recheckLinkIssues(namespace, desired, issues, missingCountByPod, reads)
		}

		if len(issues) == 0 {
			applog.Infof("Heal: all expected interfaces are present.")
			return reads, nil
		}

		// 2) Pretty logs grouped by pair
		logLinkIssuesPretty(issues)

		// 3) Decide restart targets: ONE endpoint per broken link
		toRestartSet := make(map[string]struct{})
		restartWhy := make(map[string][]string)

		for _, is := range issues {
			missA := len(is.MissingA) > 0
			missB := len(is.MissingB) > 0

			// If only ONE side is missing, use a progressive strategy:
			// round 1 -> restart only the missing side (avoid restart cascades)
			// round >=2 -> restart both endpoints (force clear of meshnet skip state)
			if (missA && !missB) || (missB && !missA) {
				var parts []string
				if missA {
					parts = append(parts, fmt.Sprintf("%s:%s", is.PodA, strings.Join(is.MissingA, ",")))
				}
				if missB {
					parts = append(parts, fmt.Sprintf("%s:%s", is.PodB, strings.Join(is.MissingB, ",")))
				}

				if round <= 1 {
					if missA && is.PodA != "external" {
						toRestartSet[is.PodA] = struct{}{}
						restartWhy[is.PodA] = append(restartWhy[is.PodA],
							fmt.Sprintf("%s <-> %s | missing [%s] | round=%d restart only missing side",
								is.PodA, is.PodB, strings.Join(parts, " ; "), round))
					}
					if missB && is.PodB != "external" {
						toRestartSet[is.PodB] = struct{}{}
						restartWhy[is.PodB] = append(restartWhy[is.PodB],
							fmt.Sprintf("%s <-> %s | missing [%s] | round=%d restart only missing side",
								is.PodA, is.PodB, strings.Join(parts, " ; "), round))
					}
				} else {
					if is.PodA != "external" {
						toRestartSet[is.PodA] = struct{}{}
					}
					if is.PodB != "external" {
						toRestartSet[is.PodB] = struct{}{}
					}
					for _, pod := range []string{is.PodA, is.PodB} {
						if pod != "external" {
							restartWhy[pod] = append(restartWhy[pod],
								fmt.Sprintf("%s <-> %s | missing [%s] | round=%d restart both (unilateral skip persists)",
									is.PodA, is.PodB, strings.Join(parts, " ; "), round))
						}
					}
				}
				continue
			}

			// An end the stock Meshnet does not hold as alive is the one whose
			// recreation wires the link, whatever its kind: its neighbour's
			// plugin takes it for a pod still to come.
			if dead := notAlive(alive, is.PodA, is.PodB); len(dead) > 0 {
				for _, pod := range dead {
					toRestartSet[pod] = struct{}{}
					restartWhy[pod] = append(restartWhy[pod], fmt.Sprintf("%s <-> %s | Meshnet does not hold %s as alive", is.PodA, is.PodB, pod))
				}
				continue
			}

			// If BOTH sides are missing, choose one intelligently
			chosen := chooseRestartEndpoint(
				is.PodA, is.PodB,
				is.MissingA, is.MissingB,
				missingCountByPod,
				podType,
			)

			if chosen == "" || chosen == "external" {
				continue
			}
			toRestartSet[chosen] = struct{}{}

			// Build compact reason string for this link
			var parts []string
			if len(is.MissingA) > 0 {
				parts = append(parts, fmt.Sprintf("%s:%s", is.PodA, strings.Join(is.MissingA, ",")))
			}
			if len(is.MissingB) > 0 {
				parts = append(parts, fmt.Sprintf("%s:%s", is.PodB, strings.Join(is.MissingB, ",")))
			}

			restartWhy[chosen] = append(restartWhy[chosen],
				fmt.Sprintf("%s <-> %s | missing [%s] | chosen=%s (both broken)",
					is.PodA, is.PodB, strings.Join(parts, " ; "), chosen))
		}

		if len(toRestartSet) == 0 {
			applog.Infof("Heal: there are broken links but no stable pods to restart in this round.")
			sleep := time.Duration(2*round) * time.Second
			applog.Infof("Heal: waiting %s before retrying...", sleep)
			time.Sleep(sleep)
			continue
		}

		// Deterministic order for restart list
		toRestart := make([]string, 0, len(toRestartSet))
		for p := range toRestartSet {
			toRestart = append(toRestart, p)
		}
		sort.Strings(toRestart)

		applog.Infof("Heal: restarting %d pods (due to broken links; on unilateral failures both endpoints are restarted): %v", len(toRestart), toRestart)

		for _, pod := range toRestart {
			applog.Warnf("Heal: restarting pod=%s type=%s missing_total=%d", pod, podTypeOrUnknown(podType, pod), missingCountByPod[pod])
			for _, why := range restartWhy[pod] {
				applog.Warnf("   - %s", why)
			}
			// A rescue: both ends are remade, on any Meshnet, and the neighbours
			// get their operations again below.
			if err := RestartPod(namespace, pod, false); err != nil {
				applog.Errorf("Heal: failed restarting pod=%s: %v", pod, err)
			}
		}

		if err := WaitForPodsReadyByName(namespace, toRestart); err != nil {
			applog.Errorf("Heal: error waiting for Ready after restarts: %v", err)
		}

		// Declared extra addresses and the MTU back before the replay, as a
		// restart does, so a replayed route through them does not fail.
		only := make(map[string]bool, len(toRestart))
		for _, pod := range toRestart {
			only[pod] = true
		}
		if _, err := LinkPass(namespace, nil, only, forkPath); err != nil {
			applog.Warnf("Heal: MTU pass before the replay of restarted pods: %v", err)
		}

		declared := DeclaredEndsOnPath(namespace, forkPath)
		if err := ReplayDriverOperationsForPods(namespace, toRestart, declared); err != nil {
			applog.Errorf("Heal: failed replaying persisted driver operations after restarts: %v", err)
		}
		ReapplyPeerInterfaceState(namespace, toRestart, declared)
		forgetReads(reads, toRestart, desired)

		if round == maxRounds {
			applog.Infof("Heal: final validation after restarts (round %d/%d)...", round, maxRounds)

			// Re-check issues with a fresh counter map
			finalMissingCount := make(map[string]int)
			finalIssues, finalReads := collectLinkIssues(namespace, desired, finalMissingCount)
			mergeReads(reads, finalReads)

			if len(finalIssues) == 0 {
				applog.Infof("Heal: OK after restarts. No missing interfaces.")
				return reads, nil
			}

			applog.Warnf("Heal: issues still remain after restarts.")
			logLinkIssuesPretty(finalIssues)
			return reads, fmt.Errorf("heal: interfaces are still missing after %d rounds", maxRounds)
		}

		sleep := time.Duration(2*round) * time.Second
		applog.Infof("Heal: waiting %s before next validation...", sleep)
		time.Sleep(sleep)
	}

	return reads, fmt.Errorf("heal: interfaces are still missing after %d rounds", maxRounds)
}

func mergeReads(dst, src map[string]map[string]int) {
	for pod, mtus := range src {
		dst[pod] = mtus
	}
}

// forgetReads drops the pods just restarted and every pod sharing a link
// with them: Meshnet rebuilt the facing ends too, so those reads are stale
// until the next collection.
func forgetReads(reads map[string]map[string]int, restarted []string, desired []desiredLink) {
	gone := map[string]bool{}
	for _, p := range restarted {
		gone[p] = true
	}
	for _, dl := range desired {
		if gone[dl.PodA] || gone[dl.PodB] {
			delete(reads, dl.PodA)
			delete(reads, dl.PodB)
		}
	}
}

/* --------------------------- issue collection --------------------------- */

// recheckLinkIssues re-validates only the links that just failed, up to
// linkRecheckAttempts times one second apart, and returns whatever is still
// missing. missingCountByPod is rebuilt from the last pass so the restart
// choice below sees current numbers.
func recheckLinkIssues(namespace string, desired []desiredLink, issues []linkIssue, missingCountByPod map[string]int, reads map[string]map[string]int) []linkIssue {
	const linkRecheckAttempts = 3

	pairKey := func(a, b string) string {
		if a > b {
			a, b = b, a
		}
		return a + "|" + b
	}
	failing := make(map[string]struct{}, len(issues))
	for _, is := range issues {
		failing[pairKey(is.PodA, is.PodB)] = struct{}{}
	}
	subset := make([]desiredLink, 0, len(issues))
	for _, dl := range desired {
		if _, hit := failing[pairKey(dl.PodA, dl.PodB)]; hit {
			subset = append(subset, dl)
		}
	}

	for attempt := 1; attempt <= linkRecheckAttempts; attempt++ {
		time.Sleep(time.Second)
		for k := range missingCountByPod {
			delete(missingCountByPod, k)
		}
		var roundReads map[string]map[string]int
		issues, roundReads = collectLinkIssues(namespace, subset, missingCountByPod)
		mergeReads(reads, roundReads)
		if len(issues) == 0 {
			applog.Infof("Heal: interfaces showed up on re-check %d/%d, nothing to restart.", attempt, linkRecheckAttempts)
			return nil
		}
		applog.Infof("Heal: %d link(s) still missing interfaces after re-check %d/%d", len(issues), attempt, linkRecheckAttempts)
	}
	return issues
}

// collectLinkIssues reads every pod of the desired links once ("ip -o link
// show") and reports the endpoints whose interface is not there, grouped per
// link. The reads come back too, per pod the interface names with their MTU.
func collectLinkIssues(namespace string, desired []desiredLink, missingCountByPod map[string]int) ([]linkIssue, map[string]map[string]int) {
	// Deterministic processing order (stable display keys and bucket indices)
	sort.Slice(desired, func(i, j int) bool {
		a := desired[i].PodA + "/" + desired[i].IfA + "<->" + desired[i].PodB + "/" + desired[i].IfB
		b := desired[j].PodA + "/" + desired[j].IfA + "<->" + desired[j].PodB + "/" + desired[j].IfB
		return a < b
	})

	type epCheck struct {
		linkIdx int
		side    int // 0=A, 1=B
		pod     string
		iface   string
	}
	type epResult struct {
		linkIdx int
		side    int
		pod     string
		iface   string
		ok      bool
		reason  string
	}

	// Pre-fetch all pods once to avoid per-endpoint API Get calls (which cause client-side throttling)
	podCache := make(map[string]*v1.Pod)
	if podList, listErr := kubeclient.Clientset.CoreV1().Pods(namespace).List(context.TODO(), metav1.ListOptions{}); listErr == nil {
		for i := range podList.Items {
			p := &podList.Items[i]
			podCache[p.Name] = p
		}
	}

	byPod := map[string][]epCheck{}
	for i, dl := range desired {
		if dl.PodA != "external" && dl.IfA != "" {
			byPod[dl.PodA] = append(byPod[dl.PodA], epCheck{i, 0, dl.PodA, dl.IfA})
		}
		if dl.PodB != "external" && dl.IfB != "" {
			byPod[dl.PodB] = append(byPod[dl.PodB], epCheck{i, 1, dl.PodB, dl.IfB})
		}
	}

	const maxWorkers = 20
	var (
		mu      sync.Mutex
		results []epResult
		reads   = map[string]map[string]int{}
	)
	sem := make(chan struct{}, maxWorkers)
	var wg sync.WaitGroup

	for pod, checks := range byPod {
		wg.Add(1)
		sem <- struct{}{}
		go func(pod string, checks []epCheck) {
			defer wg.Done()
			defer func() { <-sem }()
			mtus, reason := readPodLinks(namespace, pod, podCache[pod], 3)
			mu.Lock()
			defer mu.Unlock()
			if mtus != nil {
				reads[pod] = mtus
			}
			for _, c := range checks {
				r := epResult{c.linkIdx, c.side, c.pod, c.iface, false, reason}
				if mtus != nil {
					if _, ok := mtus[c.iface]; ok {
						r.ok, r.reason = true, "present"
					} else {
						r.reason = "iface-missing"
					}
				}
				results = append(results, r)
			}
		}(pod, checks)
	}
	wg.Wait()

	type linkBucket struct {
		missA []string
		reaA  []string
		missB []string
		reaB  []string
	}
	buckets := make([]linkBucket, len(desired))

	for _, r := range results {
		if r.ok {
			continue
		}
		if !shouldCountAsMissing(r.reason) {
			applog.Debugf("Heal: skipping %s/%s (reason: %s)", r.pod, r.iface, r.reason)
			continue
		}
		missingCountByPod[r.pod]++
		if r.side == 0 {
			buckets[r.linkIdx].missA = append(buckets[r.linkIdx].missA, r.iface)
			buckets[r.linkIdx].reaA = append(buckets[r.linkIdx].reaA, r.reason)
		} else {
			buckets[r.linkIdx].missB = append(buckets[r.linkIdx].missB, r.iface)
			buckets[r.linkIdx].reaB = append(buckets[r.linkIdx].reaB, r.reason)
		}
	}

	issues := make([]linkIssue, 0)
	for i, b := range buckets {
		if len(b.missA) == 0 && len(b.missB) == 0 {
			continue
		}
		dl := desired[i]
		left, right := dl.PodA, dl.PodB
		if left > right {
			left, right = right, left
		}
		issues = append(issues, linkIssue{
			PodA:       dl.PodA,
			PodB:       dl.PodB,
			MissingA:   b.missA,
			MissingB:   b.missB,
			ReasonA:    b.reaA,
			ReasonB:    b.reaB,
			DisplayKey: fmt.Sprintf("%s<->%s", left, right),
		})
	}

	sort.Slice(issues, func(i, j int) bool {
		if issues[i].DisplayKey == issues[j].DisplayKey {
			ai := issues[i].PodA + "<->" + issues[i].PodB
			aj := issues[j].PodA + "<->" + issues[j].PodB
			return ai < aj
		}
		return issues[i].DisplayKey < issues[j].DisplayKey
	})

	return issues, reads
}

func logLinkIssuesPretty(issues []linkIssue) {
	applog.Warnf("Heal: links with issues (grouped by pairs):")

	// Group by unordered pair
	group := make(map[string][]linkIssue)
	keys := make([]string, 0)
	for _, is := range issues {
		if _, ok := group[is.DisplayKey]; !ok {
			keys = append(keys, is.DisplayKey)
		}
		group[is.DisplayKey] = append(group[is.DisplayKey], is)
	}
	sort.Strings(keys)

	for _, k := range keys {
		items := group[k]
		// Print pair headline using the stable key
		applog.Warnf("  %s", k)

		// Within the pair, we can have multiple "links" (different ifnames)
		for _, is := range items {
			// Build nice side strings
			aStr := is.PodA
			if len(is.MissingA) > 0 {
				aStr = fmt.Sprintf("%s missing[%s]", is.PodA, joinIfaceReasons(is.MissingA, is.ReasonA))
			}
			bStr := is.PodB
			if len(is.MissingB) > 0 {
				bStr = fmt.Sprintf("%s missing[%s]", is.PodB, joinIfaceReasons(is.MissingB, is.ReasonB))
			}
			applog.Warnf("     - %s <-> %s", aStr, bStr)
		}
	}
}

func joinIfaceReasons(ifaces []string, reasons []string) string {
	parts := make([]string, 0, len(ifaces))
	for i := range ifaces {
		r := ""
		if i < len(reasons) {
			r = reasons[i]
		}
		if r != "" {
			parts = append(parts, fmt.Sprintf("%s(%s)", ifaces[i], r))
		} else {
			parts = append(parts, ifaces[i])
		}
	}
	return strings.Join(parts, ",")
}

/* ------------------------- restart decision logic ------------------------- */

// notAlive lists the pods among those given that Meshnet does not hold as
// alive. None where that is not known.
func notAlive(alive map[string]bool, pods ...string) []string {
	var out []string
	if alive == nil {
		return out
	}
	for _, pod := range pods {
		if pod != "external" && !alive[pod] {
			out = append(out, pod)
		}
	}
	return out
}

// Priority:
// 1) host > router > switch (independent of #missing interfaces)
// 2) if tie: deterministic lexicographic
func chooseRestartEndpoint(podA, podB string, missingA, missingB []string, missingCountByPod map[string]int, podType map[string]string) string {
	if podA == "external" && podB != "external" {
		return podB
	}
	if podB == "external" && podA != "external" {
		return podA
	}

	missA := len(missingA) > 0
	missB := len(missingB) > 0

	// If only one side is missing, restart that side.
	if missA && !missB {
		return podA
	}
	if missB && !missA {
		return podB
	}

	// If both sides are missing, prefer restarting switch endpoint when present.
	if missA && missB {
		ta := podTypeOrUnknown(podType, podA)
		tb := podTypeOrUnknown(podType, podB)
		if ta == "switch" && tb != "switch" {
			return podA
		}
		if tb == "switch" && ta != "switch" {
			return podB
		}

		// Otherwise prefer the endpoint with more missing interfaces globally.
		ca := missingCountByPod[podA]
		cb := missingCountByPod[podB]
		if ca > cb {
			return podA
		}
		if cb > ca {
			return podB
		}
	}

	// Fallback: type-based deterministic choice.
	ta := podTypeOrUnknown(podType, podA)
	tb := podTypeOrUnknown(podType, podB)
	ra := typeRank(ta)
	rb := typeRank(tb)

	if ra < rb {
		return podA
	}
	if rb < ra {
		return podB
	}

	// tie -> stable fallback
	if podA <= podB {
		return podA
	}
	return podB
}

/* ------------------------------ existing helpers ------------------------------ */

func buildDesiredResolvedLinks(nodes []types.NodeSpec, links []types.LinkSpec) []desiredLink {
	out := make([]desiredLink, 0, len(links))
	for _, l := range links {
		a := ResolvePodNameFromLink(l.Node, nodes)
		b := ResolvePodNameFromLink(l.PeerNode, nodes)
		out = append(out, desiredLink{
			PodA: a,
			IfA:  l.LocalIntf,
			PodB: b,
			IfB:  l.PeerIntf,
		})
	}
	return out
}

func buildPodTypeMap(nodes []types.NodeSpec) map[string]string {
	m := make(map[string]string)
	for _, n := range nodes {
		rep := n.Replicas
		if rep <= 0 {
			rep = 1
		}
		for i := 0; i < rep; i++ {
			pod := fmt.Sprintf("%s-%d", n.Name, i)
			m[pod] = n.Type
		}
	}
	return m
}

func podTypeOrUnknown(m map[string]string, pod string) string {
	if t, ok := m[pod]; ok {
		return t
	}
	return "unknown"
}

func typeRank(t string) int {
	switch t {
	case "host":
		return 1
	case "router":
		return 2
	case "switch":
		return 3
	default:
		return 9
	}
}

func shouldCountAsMissing(reason string) bool {
	switch reason {
	case "iface-missing", "exec-error", "pod-not-ready":
		return true
	default:
		return false
	}
}

// readPodLinks lists a pod's interfaces with their MTU in one exec, retrying
// a failed exec a few times. Returns nil and the reason when the pod cannot
// be read: pod-not-found, pod-terminating, container-exited, pod-not-ready,
// exec-error.
func readPodLinks(namespace, podName string, pod *v1.Pod, tries int) (map[string]int, string) {
	if pod == nil {
		fetched, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
		if err != nil {
			return nil, "pod-not-found"
		}
		pod = fetched
	}
	if pod.DeletionTimestamp != nil {
		return nil, "pod-terminating"
	}
	// A restart does not heal a container that exits, the handler reports it.
	if _, _, exited := mainContainerExited(pod, time.Now()); exited {
		return nil, "container-exited"
	}
	if !isPodReadyFast(pod) {
		return nil, "pod-not-ready"
	}

	for i := 0; i < tries; i++ {
		stdout, _, err := ExecNetns(namespace, podName, []string{"ip", "-o", "link", "show"})
		if err == nil {
			if mtus := parseLinkMTUs(stdout); len(mtus) > 0 {
				return mtus, "present"
			}
		}
		time.Sleep(time.Duration(150*(i+1)) * time.Millisecond)
	}
	return nil, "exec-error"
}

func isPodReadyFast(pod *v1.Pod) bool {
	if pod.Status.Phase != v1.PodRunning {
		return false
	}
	readyCond := false
	for _, c := range pod.Status.Conditions {
		if c.Type == v1.PodReady && c.Status == v1.ConditionTrue {
			readyCond = true
			break
		}
	}
	if !readyCond {
		return false
	}
	for _, cs := range pod.Status.ContainerStatuses {
		if !cs.Ready {
			return false
		}
	}
	return true
}
