package helpers

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"

	"kubendt/applog"
	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// On KubeNDT Meshnet a link end's shaping is declared in its Topology, like
// its MTU, and the daemon applies it on the peer's node end. The history
// stays the record: an end declares the add_qdisc its pod's history holds for
// it when the fork can express it: a netem or a tbf, with a jitter
// distribution, a Gilbert-Elliott loss or a slot where the installed CRD has
// them. Anything else stays in the pod.

// declaredShapingOutput is what a qdisc action reports when the declaration
// does its work and nothing runs in the pod.
const declaredShapingOutput = "declared in the Topology, KubeNDT Meshnet applies it"

// declaredShaping is the Topology's form of a shaping request. The values are
// built from the parsed numbers, so they fit the CRD's patterns whatever
// spelling the request used. ok is false for a request the fork cannot
// express or that does not validate.
func declaredShaping(p *types.TCParamEntry) (map[string]interface{}, bool) {
	if p == nil || len(p.Classes) > 0 {
		return nil, false
	}
	takes := shapingExtrasNow()
	distribution := strings.ToLower(strings.TrimSpace(p.Distribution))
	if distribution == "uniform" {
		distribution = ""
	}
	if (p.Gemodel != nil && !takes.Gemodel) || (p.Slot != nil && !takes.Slot) || (distribution != "" && !takes.Distribution) {
		return nil, false
	}
	qdisc, _, err := buildTCParams(p)
	if err != nil {
		return nil, false
	}
	out := map[string]interface{}{"qdisc": qdisc}
	if qdisc == "tbf" {
		rate, _ := tcRate("rate", p.Rate)
		out["rate"] = fmtTCRate(rateBits(rate.canon))
		burst := p.Burst
		if burst == "" {
			burst = tcDefaultBurst
		}
		b, _ := tcSize("burst", burst)
		out["burst"] = b.canon
		latency := p.Latency
		if latency == "" {
			latency = tcDefaultLatency
		}
		l, _ := tcTime("latency", latency, 1, tcMaxLatencyMs)
		out["latency"] = fmtTCMs(l.n)
		return out, true
	}
	// buildTCParams validated every field, so the parses below cannot fail.
	delay, _ := tcTime("delay", p.Delay, 0, tcMaxDelayMs)
	jitter, _ := tcTime("jitter", p.Jitter, 0, tcMaxJitterMs)
	if delay.n > 0 {
		out["delay"] = fmtTCMs(delay.n)
		if jitter.n > 0 {
			out["jitter"] = fmtTCMs(jitter.n)
			if c, _ := tcPercent("delay_correlation", p.DelayCorrelation); c.n > 0 {
				out["delay_correlation"] = fmtTCPercent(c.n / 100)
			}
			if distribution != "" {
				out["distribution"] = distribution
			}
		}
	}
	if g := p.Gemodel; g != nil {
		// The model as given, each value in the CRD's spelling: tc reads
		// them by position and gives the ones left out its defaults.
		model := map[string]interface{}{}
		for _, f := range []struct{ key, val string }{{"p", g.P}, {"r", g.R}, {"1-h", g.H}, {"1-k", g.K}} {
			if f.val != "" {
				v, _ := tcPercent(f.key, f.val)
				model[f.key] = fmtTCPercent(v.n / 100)
			}
		}
		out["gemodel"] = model
	}
	if s := p.Slot; s != nil {
		lo, _ := tcTime("slot.min_delay", s.MinDelay, 0, tcMaxDelayMs)
		slot := map[string]interface{}{"min_delay": fmtTCMs(lo.n)}
		if hi, _ := tcTime("slot.max_delay", s.MaxDelay, 0, tcMaxDelayMs); hi.set && hi.n > lo.n {
			slot["max_delay"] = fmtTCMs(hi.n)
		}
		if s.Packets != nil {
			slot["packets"] = int64(*s.Packets)
		}
		if s.Bytes != nil {
			slot["bytes"] = int64(*s.Bytes)
		}
		out["slot"] = slot
	}
	percent := func(key, s string) float64 {
		v, _ := tcPercent(key, s)
		if v.n > 0 {
			out[key] = fmtTCPercent(v.n / 100)
		}
		return v.n
	}
	if percent("loss", p.Loss) > 0 {
		percent("loss_correlation", p.LossCorrelation)
	}
	percent("duplicate", p.Duplicate)
	percent("corrupt", p.Corrupt)
	if percent("reorder", p.Reorder) > 0 {
		percent("reorder_correlation", p.ReorderCorrelation)
	}
	if rate, _ := tcRate("rate", p.Rate); rate.set {
		out["rate"] = fmtTCRate(rateBits(rate.canon))
	}
	if p.Limit != nil {
		out["limit"] = int64(*p.Limit)
	}
	return out, true
}

func isQdiscAction(t string) bool { return t == "add_qdisc" || t == "del_qdisc" }

// shapingOfHistory folds a pod's history into what each interface declares
// and which interfaces carry a qdisc in the pod. The history keeps at most one
// add_qdisc per interface and a del_qdisc takes it away, so the last one wins.
func shapingOfHistory(ops []PersistedDriverOperation) (declared map[string]map[string]interface{}, inPod map[string]bool) {
	declared, inPod = map[string]map[string]interface{}{}, map[string]bool{}
	for _, op := range ops {
		a := opAction(op)
		if a.Type != "add_qdisc" || a.Iface == "" {
			continue
		}
		if d, ok := declaredShaping(a.TCParams); ok {
			declared[a.Iface] = d
			delete(inPod, a.Iface)
		} else {
			inPod[a.Iface] = true
			delete(declared, a.Iface)
		}
	}
	return declared, inPod
}

// GateDeclaredShaping settles where the qdisc actions on declared link ends
// run. A shaping the fork can express is the declaration's: the action
// succeeds with nothing to run and DeclareLinks writes it from the history.
// What only the pod can hold runs there, and a del_qdisc always clears the
// pod too, since a qdisc set by hand or by an action the history never held
// is nowhere to be read. An action that is not persisted cannot be declared,
// the declaration follows the history, so it runs in the pod as written.
// ends names the pod's declared ends, ops is its history before the actions.
// It returns the ends where an action that is not persisted ran over a
// shaping that stays declared.
func GateDeclaredShaping(plans []PlannedAction, ends map[string]bool, ops []PersistedDriverOperation) []string {
	if len(ends) == 0 {
		return nil
	}
	declared, inPod := shapingOfHistory(ops)
	var over []string
	for i := range plans {
		p := &plans[i]
		iface := p.Action.Iface
		if p.Err != nil || p.Skip != "" || !isQdiscAction(p.Action.Type) || !ends[iface] {
			continue
		}
		add := p.Action.Type == "add_qdisc"
		if !p.Flags.Persist {
			if declared[iface] != nil && !slices.Contains(over, iface) {
				over = append(over, iface)
			}
			inPod[iface] = add
			continue
		}
		if !add {
			inPod[iface] = false
			delete(declared, iface)
			continue
		}
		shaping, ok := declaredShaping(p.Action.TCParams)
		if !ok {
			inPod[iface] = true
			delete(declared, iface)
			continue
		}
		if inPod[iface] {
			p.Commands = [][]string{tcResetCommand(iface)}
		} else {
			p.Commands, p.Declared = nil, true
		}
		inPod[iface] = false
		declared[iface] = shaping
	}
	return over
}

// ShapingStillDeclared words the ends GateDeclaredShaping returns: what the
// request put in the pod or cleared there acts beside the declared shaping.
func ShapingStillDeclared(pod string, ifaces []string) []types.Warning {
	out := make([]types.Warning, 0, len(ifaces))
	for _, iface := range ifaces {
		out = append(out, types.Warning{Node: pod, Kind: "shaping_still_declared",
			Detail: fmt.Sprintf("%s:%s keeps the shaping its link declares: an action with persist_history false only acts in the pod, on top of it", pod, iface)})
	}
	return out
}

// DeclaredEnds lists, per pod, the link ends whose Topology declares their
// properties (an MTU), which DeclareLinks writes on KubeNDT Meshnet's path.
// Their shaping goes there too.
func DeclaredEnds(namespace string) (map[string]map[string]bool, error) {
	list, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("could not list the Topologies of %s: %w", namespace, err)
	}
	out := map[string]map[string]bool{}
	for i := range list.Items {
		links, _, _ := unstructured.NestedSlice(list.Items[i].Object, "spec", "links")
		for _, raw := range links {
			link, _ := raw.(map[string]interface{})
			intf, _ := link["local_intf"].(string)
			if mtu, ok := linkUID(link["mtu"]); !ok || mtu <= 0 || intf == "" {
				continue
			}
			pod := list.Items[i].GetName()
			if out[pod] == nil {
				out[pod] = map[string]bool{}
			}
			out[pod][intf] = true
		}
	}
	return out, nil
}

// DeclaredEndsOnPath is DeclaredEnds on KubeNDT Meshnet's path and nil on the
// stock one, where every qdisc runs in the pod. A failed read runs them in the
// pod too.
func DeclaredEndsOnPath(namespace string, forkPath bool) map[string]map[string]bool {
	if !forkPath {
		return nil
	}
	ends, err := DeclaredEnds(namespace)
	if err == nil {
		// What the gate declares has to be what DeclareLinks will.
		err = refreshShapingExtras()
	}
	if err != nil {
		applog.Warnf("%v, the shaping runs in the pods", err)
		return nil
	}
	return ends
}

// namespaceHistories reads every pod's history of a namespace in one list.
// unreadable names the pods whose history could not be decoded.
func namespaceHistories(namespace string) (out map[string][]PersistedDriverOperation, unreadable map[string]bool, err error) {
	if err := migrateDriverHistory(namespace); err != nil {
		return nil, nil, err
	}
	list, err := historyConfigMaps(namespace).List(context.TODO(), metav1.ListOptions{LabelSelector: historySelector})
	if err != nil {
		return nil, nil, fmt.Errorf("could not list the history of namespace %s: %w", namespace, err)
	}
	out = make(map[string][]PersistedDriverOperation, len(list.Items))
	unreadable = map[string]bool{}
	for i := range list.Items {
		pod := historyPodOf(&list.Items[i])
		ops, err := decodeHistory(namespace, pod, &list.Items[i])
		if err != nil {
			applog.Warnf("%v", err)
			unreadable[pod] = true
			continue
		}
		out[pod] = ops
	}
	return out, unreadable, nil
}

// specShaping is what a Topology's ends declare as shaping now, by interface.
func specShaping(obj *unstructured.Unstructured) map[string]map[string]interface{} {
	out := map[string]map[string]interface{}{}
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	for _, raw := range links {
		link, _ := raw.(map[string]interface{})
		intf, _ := link["local_intf"].(string)
		if s, ok := link["shaping"].(map[string]interface{}); ok && intf != "" {
			out[intf] = s
		}
	}
	return out
}

// MoveShapingToTopology is DeclareLinks for a lab whose pods may carry
// shaping in their own netns: one deployed before the declarations, or used
// while the stock path was forced. An end whose history holds a shaping its
// Topology does not declare yet is reset in the pod before it is declared, so
// the two never add up.
func MoveShapingToTopology(namespace string, only map[string]bool) ([]string, error) {
	return declareLinks(namespace, only, nil, true)
}

// ReturnShapingToPods undoes the declared shaping when the stock path is
// forced on a cluster that runs KubeNDT Meshnet: the shaping leaves the
// Topologies and the history's goes back into the pods, as the stock path
// keeps it. The MTU and the addresses stay declared, the daemon and the
// stock passes agree on them. Pods in except get it from their replay.
func ReturnShapingToPods(namespace string, except map[string]bool) error {
	list, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("could not list the Topologies of %s: %w", namespace, err)
	}
	stripped := map[string]map[string]bool{}
	for i := range list.Items {
		pod := list.Items[i].GetName()
		links, _, _ := unstructured.NestedSlice(list.Items[i].Object, "spec", "links")
		for _, raw := range links {
			link, _ := raw.(map[string]interface{})
			if _, ok := link["shaping"]; ok {
				if stripped[pod] == nil {
					stripped[pod] = map[string]bool{}
				}
				intf, _ := link["local_intf"].(string)
				stripped[pod][intf] = true
			}
		}
	}
	if len(stripped) == 0 {
		return nil
	}
	pods := make([]string, 0, len(stripped))
	for pod := range stripped {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	var firstErr error
	for _, pod := range pods {
		if _, err := updateTopology(namespace, pod, func(obj *unstructured.Unstructured) (bool, error) {
			return stripShaping(obj), nil
		}); err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("could not take the shaping out of the Topology of %s: %w", pod, err)
			}
			delete(stripped, pod)
		}
	}
	for _, pod := range pods {
		if except[pod] || stripped[pod] == nil {
			continue
		}
		h, err := OpenPodHistory(namespace, pod)
		if err != nil {
			applog.Warnf("Shaping back in %s/%s: %v", namespace, pod, err)
			continue
		}
		var acts []types.ActionEntry
		for _, op := range h.Operations() {
			if a := opAction(op); a.Type == "add_qdisc" && stripped[pod][a.Iface] {
				acts = append(acts, a)
			}
		}
		if len(acts) == 0 {
			continue
		}
		driver, derr := GetDriverForPod(namespace, pod)
		outcomes, _ := RunPlannedActions(namespace, pod, PlanActions(namespace, pod, driver, derr, acts), RunOptions{})
		for i, o := range outcomes {
			if o.Err != nil {
				applog.Warnf("Shaping back in %s/%s on %s: %v", namespace, pod, acts[i].Iface, o.Err)
			}
		}
	}
	if len(pods) > 0 {
		applog.Infof("Shaping back in the pods of %s: %d Topology(ies)", namespace, len(pods))
	}
	return firstErr
}

func stripShaping(obj *unstructured.Unstructured) bool {
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	changed := false
	for i, raw := range links {
		link, _ := raw.(map[string]interface{})
		if _, ok := link["shaping"]; ok {
			delete(link, "shaping")
			links[i] = link
			changed = true
		}
	}
	if changed {
		_ = unstructured.SetNestedSlice(obj.Object, links, "spec", "links")
	}
	return changed
}

// declaredQdiscs reads what a pod's link ends declare, by interface, as the
// readback shows it, with what the peer's status says of it: applied, once
// the daemon reports it there, or its error when it could not.
func declaredQdiscs(namespace, pod string) map[string]*types.QdiscState {
	if kubeclient.DynamicClient == nil {
		return nil
	}
	topologies := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace)
	obj, err := topologies.Get(context.TODO(), pod, metav1.GetOptions{})
	if err != nil {
		return nil
	}
	out := map[string]*types.QdiscState{}
	peers := map[string]*unstructured.Unstructured{}
	links, _, _ := unstructured.NestedSlice(obj.Object, "spec", "links")
	for _, raw := range links {
		link, _ := raw.(map[string]interface{})
		shaping, ok := link["shaping"].(map[string]interface{})
		intf, _ := link["local_intf"].(string)
		if !ok || intf == "" {
			continue
		}
		s := qdiscStateOfDeclaration(asAsked(link, shaping))
		peer, _ := link["peer_pod"].(string)
		peerIntf, _ := link["peer_intf"].(string)
		p, seen := peers[peer]
		if !seen {
			if p, err = topologies.Get(context.TODO(), peer, metav1.GetOptions{}); err != nil {
				p = nil
			}
			peers[peer] = p
		}
		if p != nil {
			s.Error = shapingErrorOf(p, peerIntf, pod)
			if uid, ok := linkUID(link["uid"]); ok {
				if row := statusRow(p, uid); row != nil {
					s.Applied = sameShaping(shapingSet(row["peer_shaping"]), shapingSet(shaping))
				}
			}
		}
		out[intf] = s
	}
	return out
}

// The daemon reports a shaping it could not apply on the link of the end that
// applies it, the peer's, as "shaping from <pod>: ...".
func shapingErrorOf(peer *unstructured.Unstructured, peerIntf, pod string) string {
	links, _, _ := unstructured.NestedSlice(peer.Object, "status", "links")
	for _, raw := range links {
		l, _ := raw.(map[string]interface{})
		e, _ := l["error"].(string)
		if part := rowErrorPart(e, shapingErrorPrefix+pod+":"); l["local_intf"] == peerIntf && part != "" {
			return part
		}
	}
	return ""
}

func qdiscStateOfDeclaration(d map[string]interface{}) *types.QdiscState {
	str := func(k string) string { s, _ := d[k].(string); return s }
	s := &types.QdiscState{Qdisc: str("qdisc"), Shaped: true, Declared: true, Parent: "root"}
	if s.Qdisc == "" {
		s.Qdisc = "netem"
	}
	s.Delay, s.Jitter, s.DelayCorrelation = str("delay"), str("jitter"), str("delay_correlation")
	s.Loss, s.LossCorrelation = str("loss"), str("loss_correlation")
	s.Duplicate, s.Corrupt = str("duplicate"), str("corrupt")
	s.Reorder, s.ReorderCorrelation = str("reorder"), str("reorder_correlation")
	s.Rate, s.Burst, s.Latency = str("rate"), str("burst"), str("latency")
	if n, ok := linkUID(d["limit"]); ok {
		limit := int(n)
		s.Limit = &limit
	}
	if g, _ := d["gemodel"].(map[string]interface{}); len(g) > 0 {
		// With tc's defaults for what the declaration leaves out, as tc
		// itself reads a model back.
		p, _ := tcPercent("p", fmt.Sprint(g["p"]))
		s.LossModel, s.Gemodel = "gemodel", map[string]string{"r": fmtTCPercent((100 - p.n) / 100), "1-h": "100%", "1-k": "0%"}
		for k, v := range g {
			s.Gemodel[k] = fmt.Sprint(v)
		}
	}
	if slot, _ := d["slot"].(map[string]interface{}); len(slot) > 0 {
		lo, _ := slot["min_delay"].(string)
		hi, _ := slot["max_delay"].(string)
		s.Slot = &types.SlotSpec{MinDelay: lo, MaxDelay: hi}
		for k, to := range map[string]**int{"packets": &s.Slot.Packets, "bytes": &s.Slot.Bytes} {
			if n, ok := linkUID(slot[k]); ok && n > 0 {
				count := int(n)
				*to = &count
			}
		}
	}
	return s
}
