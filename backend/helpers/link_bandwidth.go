package helpers

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"

	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
	"kubendt/kubeclient"
	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	k8stypes "k8s.io/apimachinery/pkg/types"
	corev1client "k8s.io/client-go/kubernetes/typed/core/v1"
)

// A node whose driver reckons with the speed of its links is told the speed
// each link's kind gives, so a routing daemon's cost follows the cable. It is
// the platform's, like the MTU: told by the link pass after each wiring, and
// never an operation of the pod's history.

// PodBandwidthAnnotation keeps, on a pod, the speed it was last told for each
// interface, in kbit/s: "eth1=1544,eth3=100000". It dies with the pod, as
// what the node was told does, so a pass tells only the pods whose record
// differs from their links and costs the rest nothing.
const PodBandwidthAnnotation = "kubendt/link-bandwidth"

func formatBandwidthRecord(kbit map[string]int) string {
	parts := make([]string, 0, len(kbit))
	for iface, k := range kbit {
		parts = append(parts, iface+"="+strconv.Itoa(k))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// parseBandwidthRecord reads a record back; what does not parse is left out.
func parseBandwidthRecord(record string) map[string]int {
	out := map[string]int{}
	for _, part := range strings.Split(record, ",") {
		iface, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		if k, err := strconv.Atoi(value); ok && iface != "" && err == nil && k > 0 {
			out[iface] = k
		}
	}
	return out
}

// wantedBandwidth is, per pod, the speed the kind of each of its links gives
// the interface on it. A link without a kind, or with one that has no speed,
// gives none, and neither does an uplink.
func wantedBandwidth(links []types.LinkSpec, attrs map[string]LinkAttrs) map[string]map[string]int {
	out := map[string]map[string]int{}
	set := func(pod, iface string, kbit int) {
		if out[pod] == nil {
			out[pod] = map[string]int{}
		}
		out[pod][iface] = kbit
	}
	for _, l := range links {
		if l.Node == externalNodeName || l.PeerNode == externalNodeName {
			continue
		}
		a, ok := attrs[l.Node+"/"+l.LocalIntf]
		if !ok {
			a = attrs[l.PeerNode+"/"+l.PeerIntf]
		}
		if kind, _ := LinkKindOf(a.Kind); kind.RateKbit > 0 {
			set(l.Node, l.LocalIntf, kind.RateKbit)
			set(l.PeerNode, l.PeerIntf, kind.RateKbit)
		}
	}
	return out
}

// What a test replaces: the pods' API, the driver of a pod and the run of its
// commands.
var (
	bandwidthPods = func(namespace string) corev1client.PodInterface {
		return kubeclient.Clientset.CoreV1().Pods(namespace)
	}
	bandwidthDriverOf    = GetDriverForListedPod
	runBandwidthCommands = func(namespace, pod string, drv interface{}, commands [][]string) error {
		exec, name, err := executor.ResolveForDriver(drv)
		if err != nil {
			return err
		}
		for _, command := range executor.CommandsFromLegacyForExecutor(commands, name) {
			if err := exec.ExecCommand(pod, namespace, command); err != nil {
				return err
			}
		}
		return nil
	}
)

// bandwidthChanges is what a pod has to be told to go from what it was told
// to what its links give: each speed that differs, and 0 for an interface
// that has none any more, whether its link changed kind or is gone.
func bandwidthChanges(want, told map[string]int) map[string]int {
	out := map[string]int{}
	for iface, k := range want {
		if told[iface] != k {
			out[iface] = k
		}
	}
	for iface := range told {
		if _, still := want[iface]; !still {
			out[iface] = 0
		}
	}
	return out
}

// tellLinkBandwidth tells each Ready pod, of those in only (nil for all),
// the speed of its links where its record differs: one exec per pod that
// changes and nothing for the rest, a pod that is not Ready being left for
// the pass its own start runs. A failure is a warning, the link carries its
// speed all the same.
func tellLinkBandwidth(namespace string, links []types.LinkSpec, attrs map[string]LinkAttrs, pods map[string]*v1.Pod, only map[string]bool) []types.Warning {
	wanted := wantedBandwidth(links, attrs)
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		warnings []types.Warning
	)
	for name, pod := range pods {
		if only != nil && !only[name] {
			continue
		}
		want := wanted[name]
		changes := bandwidthChanges(want, parseBandwidthRecord(pod.Annotations[PodBandwidthAnnotation]))
		if len(changes) == 0 {
			continue
		}
		if ready, _ := isPodReady(pod); !ready {
			continue
		}
		drv, err := bandwidthDriverOf(pod)
		if err != nil {
			continue
		}
		setter, ok := drv.(drivers_meta.LinkBandwidthSetter)
		if !ok {
			continue
		}
		wg.Add(1)
		go func(pod *v1.Pod) {
			defer wg.Done()
			if err := runLinkBandwidth(namespace, pod, drv, setter.LinkBandwidthCommands(changes), want, changes); err != nil {
				detail := fmt.Sprintf("could not tell %s the speed of its links (%s): %v", pod.Name, formatBandwidthRecord(changes), err)
				// Logged too: a pass run by a recovery has no answer to carry it.
				applog.Warnf("Link bandwidth in %s: %s", namespace, detail)
				mu.Lock()
				warnings = append(warnings, types.Warning{Node: pod.Name, Kind: "link_bandwidth_not_set", Detail: detail})
				mu.Unlock()
			}
		}(pod)
	}
	wg.Wait()
	sort.Slice(warnings, func(i, j int) bool { return warnings[i].Node < warnings[j].Node })
	return warnings
}

// runLinkBandwidth runs the driver's commands in the pod and, once they all
// went through, records what the pod now knows, on that pod and no other of
// its name: one recreated meanwhile was told nothing.
func runLinkBandwidth(namespace string, pod *v1.Pod, drv interface{}, commands [][]string, want, changes map[string]int) error {
	if err := runBandwidthCommands(namespace, pod.Name, drv, commands); err != nil {
		return err
	}
	var record interface{}
	if len(want) > 0 {
		record = formatBandwidthRecord(want)
	}
	patch, _ := json.Marshal(map[string]interface{}{"metadata": map[string]interface{}{
		"uid": string(pod.UID), "annotations": map[string]interface{}{PodBandwidthAnnotation: record}}})
	if _, err := bandwidthPods(namespace).Patch(context.TODO(), pod.Name, k8stypes.MergePatchType, patch, metav1.PatchOptions{}); err != nil {
		// Told but not recorded: the next pass tells it again, which changes nothing.
		applog.Warnf("Link bandwidth: %s/%s was told but its record was not written: %v", namespace, pod.Name, err)
		return nil
	}
	applog.Infof("Link bandwidth in %s: %s told %s (kbit/s, 0 forgets)", namespace, pod.Name, formatBandwidthRecord(changes))
	return nil
}
