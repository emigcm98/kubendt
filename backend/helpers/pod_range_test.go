package helpers

import (
	"reflect"
	"testing"

	corev1 "k8s.io/api/core/v1"
)

func rangePod(phase corev1.PodPhase, hostNetwork bool, ips ...string) corev1.Pod {
	pod := corev1.Pod{Spec: corev1.PodSpec{HostNetwork: hostNetwork}, Status: corev1.PodStatus{Phase: phase}}
	for _, ip := range ips {
		pod.Status.PodIPs = append(pod.Status.PodIPs, corev1.PodIP{IP: ip})
	}
	return pod
}

func TestNodePodRangesCountsPodsAndAddresses(t *testing.T) {
	pods := []corev1.Pod{
		rangePod(corev1.PodRunning, false, "10.244.1.5"),
		rangePod(corev1.PodRunning, false, "10.244.1.6", "fd00:10:244:1::6"),
		// On the host's network: a pod of the node that holds no address.
		rangePod(corev1.PodRunning, true, "10.208.103.20"),
		// Not started yet: counted by the kubelet, no address so far.
		rangePod(corev1.PodPending, false),
		// Finished: neither a pod of the limit nor an address.
		rangePod(corev1.PodSucceeded, false, "10.244.1.9"),
		rangePod(corev1.PodFailed, false, "10.244.1.10"),
	}
	count, ranges := NodePodRanges([]string{"10.244.1.0/24", "fd00:10:244:1::/64"}, pods)
	want := []PodRange{{CIDR: "10.244.1.0/24", Addresses: 254, Used: 2}, {CIDR: "fd00:10:244:1::/64", Used: 1}}
	if count != 4 || !reflect.DeepEqual(ranges, want) {
		t.Errorf("got %d pods and %+v, want 4 and %+v", count, ranges, want)
	}

	for bits, hosts := range map[string]int{"10.0.0.0/22": 1022, "10.0.0.0/25": 126, "10.0.0.0/30": 2, "10.0.0.0/31": 2, "10.0.0.1/32": 1} {
		if _, r := NodePodRanges([]string{bits}, nil); len(r) != 1 || r[0].Addresses != hosts {
			t.Errorf("%s: %+v, want %d addresses", bits, r, hosts)
		}
	}

	// A network with a pool of its own: the node's range is not what fills.
	count, ranges = NodePodRanges([]string{"10.244.1.0/24"}, []corev1.Pod{rangePod(corev1.PodRunning, false, "192.168.77.3")})
	if count != 1 || ranges != nil {
		t.Errorf("a pod outside the range: %d pods, %+v", count, ranges)
	}
	if count, ranges = NodePodRanges(nil, pods); count != 4 || ranges != nil {
		t.Errorf("a node without a range: %d pods, %+v", count, ranges)
	}
}

func TestPodsPerNodeLeavesOutWhatFinishedOrHasNoNode(t *testing.T) {
	on := func(node string, phase corev1.PodPhase) corev1.Pod {
		pod := rangePod(phase, false)
		pod.Spec.NodeName = node
		return pod
	}
	got := PodsPerNode([]corev1.Pod{on("w1", corev1.PodRunning), on("w1", corev1.PodPending), on("w1", corev1.PodSucceeded),
		on("w2", corev1.PodRunning), on("w2", corev1.PodFailed), on("", corev1.PodPending)})
	if !reflect.DeepEqual(got, map[string]int{"w1": 2, "w2": 1}) {
		t.Errorf("got %v", got)
	}
}
