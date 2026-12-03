package helpers

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"kubendt/applog"
	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// How long KubeNDT Meshnet gets to show a declared shaping applied, and how
// often it is asked. Variables so a test can shorten them.
var (
	shapingAppliedTimeout = 5 * time.Second
	shapingAppliedPoll    = 50 * time.Millisecond
)

// ShapingUnapplied is a link end whose declared shaping, or the speed its
// kind gives it (LineRate), the daemon does not show applied. Why is the
// daemon's own reason when it gave one. Wiring says the link itself failed,
// which no wait changes.
type ShapingUnapplied struct {
	Pod      string
	Iface    string
	Why      string
	Wiring   bool
	LineRate bool
}

// A status row's error joins its parts with "; ": the end's own wiring error,
// which replaces everything else, or what the row's node end could not apply
// for the peer, one part per layer.
const (
	shapingErrorPrefix  = "shaping from "
	lineRateErrorPrefix = "line rate from "
)

// rowErrorPart is the part of a row's error that starts with prefix.
func rowErrorPart(msg, prefix string) string {
	var out []string
	for _, part := range strings.Split(msg, "; ") {
		if strings.HasPrefix(part, prefix) {
			out = append(out, part)
		}
	}
	return strings.Join(out, "; ")
}

// rowWiringError is what a row's error says of the end's own wiring.
func rowWiringError(msg string) string {
	var out []string
	for _, part := range strings.Split(msg, "; ") {
		if part != "" && !strings.HasPrefix(part, shapingErrorPrefix) && !strings.HasPrefix(part, lineRateErrorPrefix) {
			out = append(out, part)
		}
	}
	return strings.Join(out, "; ")
}

// shapingSet is a declared or reported shaping without its empty and zero
// fields, which the daemon's report leaves out.
func shapingSet(v interface{}) map[string]interface{} {
	m, _ := v.(map[string]interface{})
	out := map[string]interface{}{}
	for k, x := range m {
		switch x := x.(type) {
		case string:
			if x != "" {
				out[k] = x
			}
		case nil:
		default:
			if n, ok := linkUID(x); ok {
				if n != 0 {
					out[k] = n
				}
			} else {
				out[k] = x
			}
		}
	}
	return out
}

// statusRow is the row of a link in a Topology's status, by the link's uid.
func statusRow(obj *unstructured.Unstructured, uid int64) map[string]interface{} {
	rows, _, _ := unstructured.NestedSlice(obj.Object, "status", "links")
	for _, raw := range rows {
		row, _ := raw.(map[string]interface{})
		if n, ok := linkUID(row["uid"]); ok && n == uid {
			return row
		}
	}
	return nil
}

// shapingUnapplied compares what each link end of the senders declares with
// peer_shaping on the other end's status row, which the daemon writes once
// the node end of that side carries it. An uplink is left out, its shaping
// stays in the pod, and so is a link whose other end has no row yet or is
// off, where there is nothing to apply it on. nil senders is every Topology.
func shapingUnapplied(items []unstructured.Unstructured, senders map[string]bool) []ShapingUnapplied {
	byName := make(map[string]*unstructured.Unstructured, len(items))
	for i := range items {
		byName[items[i].GetName()] = &items[i]
	}
	var out []ShapingUnapplied
	for i := range items {
		pod := items[i].GetName()
		if senders != nil && !senders[pod] {
			continue
		}
		links, _, _ := unstructured.NestedSlice(items[i].Object, "spec", "links")
		for _, raw := range links {
			link, _ := raw.(map[string]interface{})
			peer, _ := link["peer_pod"].(string)
			uid, ok := linkUID(link["uid"])
			peerObj := byName[peer]
			if !ok || peerObj == nil {
				continue
			}
			row := statusRow(peerObj, uid)
			state, _ := row["state"].(string)
			if row == nil || state == "" || state == "off" {
				continue
			}
			iface, _ := link["local_intf"].(string)
			msg, _ := row["error"].(string)
			want := shapingSet(link["shaping"])
			wantRate, _ := link[MeshnetLinkRateField].(string)
			if state == "failed" {
				// A link down for its own reasons is the wiring check's to
				// tell, unless a shaping or a speed waits on it.
				if len(want) > 0 || wantRate != "" {
					out = append(out, ShapingUnapplied{Pod: pod, Iface: iface, Why: msg, Wiring: true, LineRate: len(want) == 0})
				}
				continue
			}
			if !sameShaping(shapingSet(row["peer_shaping"]), want) {
				out = append(out, ShapingUnapplied{Pod: pod, Iface: iface, Why: rowErrorPart(msg, shapingErrorPrefix+pod+":")})
			}
			if have, _ := row["peer_"+MeshnetLinkRateField].(string); have != wantRate {
				out = append(out, ShapingUnapplied{Pod: pod, Iface: iface, Why: rowErrorPart(msg, lineRateErrorPrefix+pod+":"), LineRate: true})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Pod != out[j].Pod {
			return out[i].Pod < out[j].Pod
		}
		if out[i].Iface != out[j].Iface {
			return out[i].Iface < out[j].Iface
		}
		return !out[i].LineRate && out[j].LineRate
	})
	return out
}

// AwaitShapingApplied waits until the daemon shows applied what the link ends
// of the given pods declare, and returns the ends that are not at the end of
// the wait. The daemon's reason counts only then: a row may still carry the
// error of the declaration this one replaces.
func AwaitShapingApplied(namespace string, senders []string) []ShapingUnapplied {
	if len(senders) == 0 || kubeclient.DynamicClient == nil {
		return nil
	}
	set := make(map[string]bool, len(senders))
	for _, p := range senders {
		set[p] = true
	}
	start := time.Now()
	deadline := start.Add(shapingAppliedTimeout)
	for round := 1; ; round++ {
		list, err := kubeclient.DynamicClient.Resource(TopologyGVR).Namespace(namespace).List(context.TODO(), metav1.ListOptions{})
		var left []ShapingUnapplied
		waiting := err != nil
		if err == nil {
			left = shapingUnapplied(list.Items, set)
			for _, u := range left {
				if !u.Wiring {
					waiting = true
				}
			}
		}
		if !waiting || time.Now().After(deadline) {
			if err != nil {
				return []ShapingUnapplied{{Why: "the Topologies could not be read: " + err.Error()}}
			}
			applog.Infof("Shaping in %s: waited %d ms (%d read(s)) for the daemon on %d Topology(ies), %d end(s) left",
				namespace, time.Since(start).Milliseconds(), round, len(senders), len(left))
			return left
		}
		time.Sleep(shapingAppliedPoll)
	}
}

// Detail words an end for an error or a warning.
func (u ShapingUnapplied) Detail() string {
	end := strings.TrimSpace(u.Pod + " " + u.Iface)
	what := "shaping"
	if u.LineRate {
		what = "speed of its link's kind"
	}
	switch {
	case u.Wiring:
		return fmt.Sprintf("%s: the link failed, so its %s is not applied: %s", end, what, u.Why)
	case u.Why != "" && end == "":
		return u.Why
	case u.Why != "":
		return fmt.Sprintf("%s: KubeNDT Meshnet could not apply the %s: %s", end, what, u.Why)
	}
	return fmt.Sprintf("%s: KubeNDT Meshnet did not show the %s applied within %s", end, what, shapingAppliedTimeout)
}

// ShapingWarnings is one warning per end left: shaping_not_applied, or
// link_kind_not_applied for the speed of a link's kind.
func ShapingWarnings(left []ShapingUnapplied) []types.Warning {
	out := make([]types.Warning, 0, len(left))
	for _, u := range left {
		kind := "shaping_not_applied"
		if u.LineRate {
			kind = "link_kind_not_applied"
		}
		out = append(out, types.Warning{Node: u.Pod, Kind: kind, Detail: u.Detail()})
	}
	return out
}
