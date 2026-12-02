package helpers

import (
	"net/netip"

	corev1 "k8s.io/api/core/v1"
)

// PodRange is one range a node gives its pods addresses from, and how many
// of them are taken.
type PodRange struct {
	CIDR string `json:"cidr"`
	// Addresses is what the range holds, the network's own two aside. Left
	// out for IPv6, which is never what runs out.
	Addresses int `json:"addresses,omitempty"`
	Used      int `json:"used"`
}

// podRuns says a pod counts against its node's limit, as the kubelet counts
// it: every pod that has not finished.
func podRuns(pod *corev1.Pod) bool {
	return pod.Status.Phase != corev1.PodSucceeded && pod.Status.Phase != corev1.PodFailed
}

// PodsPerNode counts the pods of each node out of a listing of the cluster.
func PodsPerNode(pods []corev1.Pod) map[string]int {
	out := map[string]int{}
	for i := range pods {
		if node := pods[i].Spec.NodeName; node != "" && podRuns(&pods[i]) {
			out[node]++
		}
	}
	return out
}

// NodePodRanges counts the node's pods the way the kubelet counts them
// against its limit, and the addresses they hold of each of the node's
// ranges. A pod on the host's network holds none. No ranges come back when a
// pod has an address from outside them: the cluster's network then gives
// addresses from a pool of its own and the node's range says nothing.
func NodePodRanges(cidrs []string, pods []corev1.Pod) (int, []PodRange) {
	prefixes := make([]netip.Prefix, 0, len(cidrs))
	ranges := make([]PodRange, 0, len(cidrs))
	for _, c := range cidrs {
		p, err := netip.ParsePrefix(c)
		if err != nil {
			continue
		}
		r := PodRange{CIDR: c}
		if p.Addr().Is4() {
			r.Addresses = ipv4Hosts(p.Bits())
		}
		prefixes = append(prefixes, p.Masked())
		ranges = append(ranges, r)
	}
	count, foreign := 0, false
	for i := range pods {
		pod := &pods[i]
		if !podRuns(pod) {
			continue
		}
		count++
		if pod.Spec.HostNetwork {
			continue
		}
		for _, ip := range pod.Status.PodIPs {
			addr, err := netip.ParseAddr(ip.IP)
			if err != nil {
				continue
			}
			held := false
			for j, p := range prefixes {
				if p.Contains(addr) {
					ranges[j].Used++
					held = true
					break
				}
			}
			foreign = foreign || !held
		}
	}
	if foreign || len(ranges) == 0 {
		return count, nil
	}
	return count, ranges
}

func ipv4Hosts(bits int) int {
	n := 1 << (32 - bits)
	if n > 2 {
		n -= 2
	}
	return n
}
