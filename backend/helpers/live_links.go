package helpers

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/executor"
	"kubendt/kubeclient"
	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// DriverTakesLinksLive says whether a node of the named driver works with a
// link added or removed while it runs. An unknown driver goes by its runtime.
// A driver with a probe of its own only does on an image that passes it,
// which PodTakesLinksLive asks.
func DriverTakesLinksLive(driverName string, guest bool) bool {
	inst, err := drivers_registry.NewByName(driverName)
	if err != nil {
		return !guest
	}
	return drivers_meta.TakesLinksLive(inst)
}

// liveProbes keeps what a pod's image answered to its driver's probe, by pod
// UID: the image of a running pod does not change.
var liveProbes sync.Map

// PodTakesLinksLive says whether this pod works with a link added or removed
// while it runs: its driver says so and, where the driver has a probe, the
// pod is Ready and its image passes it. Anything else is recreated.
func PodTakesLinksLive(pod *v1.Pod) bool {
	if pod == nil {
		return false
	}
	driverName := pod.Labels["kubendt/driver"]
	if !DriverTakesLinksLive(driverName, IsGuest(pod.Labels)) {
		return false
	}
	inst, err := drivers_registry.NewByName(driverName)
	if err != nil {
		return true
	}
	prober, ok := inst.(drivers_meta.LiveLinksProber)
	if !ok {
		return true
	}
	if cached, ok := liveProbes.Load(pod.UID); ok {
		return cached.(bool)
	}
	if ready, _ := isPodReady(pod); !ready || pod.DeletionTimestamp != nil {
		return false
	}
	_, _, err = ExecInPod(pod.Namespace, pod.Name, prober.LiveLinksProbe())
	// Only an answer of the pod is kept: an exec that never ran says nothing
	// of its image.
	if err == nil || strings.Contains(err.Error(), "exit code") {
		liveProbes.Store(pod.UID, err == nil)
	}
	return err == nil
}

// PodNameTakesLinksLive is PodTakesLinksLive for a pod by its name; a pod
// that is not there does not.
func PodNameTakesLinksLive(namespace, podName string) bool {
	pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
	if err != nil {
		return false
	}
	return PodTakesLinksLive(pod)
}

// AddedLinkEnds lists the interfaces a change gave each pod: the ends of a
// link in after that are not in before, an end counting with its link's uid
// as in RemovedLinkEnds.
func AddedLinkEnds(before, after []types.LinkSpec) map[string][]string {
	gone := RemovedLinkEnds(after, before)
	added := make(map[string][]string, len(gone))
	for pod, ends := range gone {
		for iface := range ends.Ifaces {
			added[pod] = append(added[pod], iface)
		}
		sort.Strings(added[pod])
	}
	return added
}

// AttachAddedInterfaces lets a running pod's driver take in the interfaces a
// modify gave it, on KubeNDT Meshnet's path where the pod is not recreated.
// Pods in skip start anew with them, and a failure is a warning: the node
// lacks that link until it is restarted.
func AttachAddedInterfaces(namespace string, added map[string][]string, skip map[string]struct{}) []types.Warning {
	pods := make([]string, 0, len(added))
	for pod := range added {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	var warnings []types.Warning
	for _, podName := range pods {
		if _, s := skip[podName]; s {
			continue
		}
		pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
		if err != nil || pod.DeletionTimestamp != nil {
			continue
		}
		drv, err := GetDriverForListedPod(pod)
		if err != nil {
			continue
		}
		att, ok := drv.(drivers_meta.InterfaceAttacher)
		if !ok || !PodTakesLinksLive(pod) {
			continue
		}
		var failed []string
		for _, iface := range added[podName] {
			for _, cmd := range att.AttachInterface(iface) {
				if _, stderr, err := ExecInPod(namespace, podName, cmd); err != nil {
					applog.Warnf("Modify: could not attach %s on %s/%s: %v %s", iface, namespace, podName, err, stderr)
					failed = append(failed, iface)
					break
				}
			}
		}
		if len(failed) > 0 {
			warnings = append(warnings, types.Warning{Node: podName, Kind: "interface_not_attached",
				Detail: fmt.Sprintf("the node did not take in %s, whose link was added; a restart gives it", strings.Join(failed, ", "))})
		}
	}
	return warnings
}

// ReleaseForgottenRoutes takes the routes the history forgot with the removed
// links out of the running pods that keep them beyond the kernel, a routing
// daemon or a guest's config, on KubeNDT Meshnet's path where the pod is not
// recreated. Left there they would be back in the table with a link that
// brought their gateway's subnet again, and in no history. Pods in skip are
// recreated, and nothing of it is written to the history.
func ReleaseForgottenRoutes(namespace string, forgotten map[string][]Forgotten, skip map[string]struct{}) []types.Warning {
	pods := make([]string, 0, len(forgotten))
	for pod := range forgotten {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	var warnings []types.Warning
	for _, podName := range pods {
		undos := routeUndos(forgotten[podName])
		if _, s := skip[podName]; s || len(undos) == 0 {
			continue
		}
		pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
		if err != nil || pod.DeletionTimestamp != nil {
			continue
		}
		drv, err := GetDriverForListedPod(pod)
		if err != nil || !drivers_meta.KeepsStaticRoutes(drv) {
			continue
		}
		plans := PlanActions(namespace, podName, drv, nil, undos)
		outcomes, _ := RunPlannedActions(namespace, podName, plans, RunOptions{})
		var failed []string
		for i, o := range outcomes {
			if err := errors.Join(plans[i].Err, o.Err); err != nil {
				applog.Warnf("Modify: could not take the route to %s via %s out of %s/%s: %v", undos[i].DstCIDR, undos[i].Gateway, namespace, podName, err)
				failed = append(failed, undos[i].DstCIDR+" via "+undos[i].Gateway)
			}
		}
		if len(failed) > 0 {
			warnings = append(warnings, types.Warning{Node: podName, Kind: "interface_not_released",
				Detail: fmt.Sprintf("the node still holds the routes to %s, whose link was removed; a restart clears them", strings.Join(failed, ", "))})
		}
	}
	return warnings
}

// ReleaseRemovedInterfaces lets a running pod's driver drop what it held of
// the interfaces whose links a modify removed, on KubeNDT Meshnet's path
// where the pod is not recreated. Pods in skip are, and a pod already gone
// has nothing to release.
func ReleaseRemovedInterfaces(namespace string, removed map[string]*RemovedEnds, skip map[string]struct{}) []types.Warning {
	pods := make([]string, 0, len(removed))
	for pod := range removed {
		pods = append(pods, pod)
	}
	sort.Strings(pods)
	var warnings []types.Warning
	for _, podName := range pods {
		if _, s := skip[podName]; s || removed[podName] == nil {
			continue
		}
		pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
		if err != nil || pod.DeletionTimestamp != nil {
			continue
		}
		drv, err := GetDriverForListedPod(pod)
		if err != nil {
			continue
		}
		ifaces := make([]string, 0, len(removed[podName].Ifaces))
		for iface := range removed[podName].Ifaces {
			ifaces = append(ifaces, iface)
		}
		sort.Strings(ifaces)
		// What the node's own config says of those interfaces goes first, or
		// it is left naming interfaces that are gone.
		if forgetter, ok := drv.(drivers_meta.InterfaceForgetter); ok {
			if err := forgetInterfaces(namespace, podName, drv, forgetter, ifaces); err != nil {
				applog.Warnf("Modify: could not clear what %s/%s configured on %s: %v", namespace, podName, strings.Join(ifaces, ", "), err)
				warnings = append(warnings, types.Warning{Node: podName, Kind: "interface_not_released",
					Detail: fmt.Sprintf("the node's configuration may still name %s, whose link was removed: %v", strings.Join(ifaces, ", "), err)})
			}
		}
		rel, ok := drv.(drivers_meta.InterfaceReleaser)
		if !ok {
			continue
		}
		var failed []string
		for _, iface := range ifaces {
			for _, cmd := range rel.ReleaseInterface(iface) {
				// A DHCP client or a multicast receiver lives where the
				// image had its tool, which a toolbox on the pod may be.
				if keepsFiles(toolClassOf(cmd)) {
					if toolbox := findRunningToolbox(namespace, podName); toolbox != "" {
						if _, stderr, err := ExecInContainer(namespace, podName, toolbox, cmd); err != nil {
							applog.Warnf("Modify: could not release %s in the toolbox of %s/%s: %v %s", iface, namespace, podName, err, stderr)
						}
					}
				}
				if _, stderr, err := ExecInPod(namespace, podName, cmd); err != nil {
					applog.Warnf("Modify: could not release %s on %s/%s: %v %s", iface, namespace, podName, err, stderr)
					failed = append(failed, iface)
					break
				}
			}
		}
		if len(failed) > 0 {
			warnings = append(warnings, types.Warning{Node: podName, Kind: "interface_not_released",
				Detail: fmt.Sprintf("the node still holds %s, whose link was removed; a restart clears it", strings.Join(failed, ", "))})
		}
	}
	return warnings
}

// forgetInterfaces runs, in one go through the driver's executor, what takes
// out of the node's config the settings that name the interfaces.
func forgetInterfaces(namespace, pod string, drv interface{}, forgetter drivers_meta.InterfaceForgetter, ifaces []string) error {
	// The driver may give both what it can take out and why something stays.
	commands, stays := forgetter.ForgetInterfaceCommands(namespace, pod, ifaces)
	if len(commands) == 0 {
		return stays
	}
	exec, _, err := executor.ResolveForDriver(drv)
	if err != nil {
		return errors.Join(stays, err)
	}
	lines := make([]string, 0, len(commands))
	for _, command := range commands {
		lines = append(lines, strings.Join(command, " "))
	}
	return errors.Join(stays, exec.ExecCommand(pod, namespace, executor.NewArgsCommand(lines)))
}
