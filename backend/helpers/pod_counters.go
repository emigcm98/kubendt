package helpers

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"kubendt/kubeclient"
	"kubendt/types"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// ReadInterfaceCounters returns the kernel counters of every data interface
// of a pod, from /proc/net/dev: one cat, works on any image, BusyBox included
// (its ip has neither -s nor -j). The same cat reads the node's uptime, the
// clock two reads of the pod give exact rates by.
func ReadInterfaceCounters(namespace, podName string) (types.PodCountersResponse, error) {
	stdout, stderr, err := ExecInPod(namespace, podName, []string{"cat", "/proc/uptime", "/proc/net/dev"})
	if err != nil {
		return types.PodCountersResponse{}, fmt.Errorf("reading /proc/net/dev in %s/%s: %w (%s)", namespace, podName, err, strings.TrimSpace(stderr))
	}
	out := types.PodCountersResponse{
		Pod:        podName,
		At:         time.Now().UnixMilli(),
		UptimeMs:   uptimeMs(stdout),
		Interfaces: parseProcNetDev(stdout),
	}
	if pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{}); err == nil {
		out.PodUID = string(pod.UID)
	}
	return out, nil
}

// uptimeMs is the first figure of /proc/uptime, the seconds since the node
// booted, in milliseconds; 0 when the text does not start with it.
func uptimeMs(text string) int64 {
	first, _, _ := strings.Cut(text, "\n")
	fields := strings.Fields(first)
	if len(fields) != 2 {
		return 0
	}
	s, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0
	}
	return int64(s*1000 + 0.5)
}

// parseProcNetDev reads the per-interface rows of /proc/net/dev: "name:
// rx_bytes rx_packets rx_errs rx_drop fifo frame compressed multicast
// tx_bytes tx_packets tx_errs tx_drop fifo colls carrier compressed".
// Loopback and kernel pseudo-interfaces are left out, and so are the tap
// devices of a QEMU pod, whose traffic shows on the interface they are tied to.
func parseProcNetDev(text string) map[string]types.InterfaceCounters {
	out := map[string]types.InterfaceCounters{}
	for _, line := range strings.Split(text, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		fields := strings.Fields(rest)
		if name == "" || name == "lo" || len(fields) < 12 || types.IsPseudoInterface(name) || strings.HasPrefix(name, "tap") {
			continue
		}
		n := func(i int) int64 {
			v, _ := strconv.ParseInt(fields[i], 10, 64)
			return v
		}
		out[name] = types.InterfaceCounters{
			RxBytes: n(0), RxPackets: n(1), RxErrors: n(2), RxDropped: n(3),
			TxBytes: n(8), TxPackets: n(9), TxErrors: n(10), TxDropped: n(11),
		}
	}
	return out
}
