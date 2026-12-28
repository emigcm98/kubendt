package helpers

import (
	"context"
	"sort"
	"strings"
	"time"

	"kubendt/applog"
	"kubendt/kubeclient"
	"kubendt/types"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/ptr"
)

// How much a deploy that rolls back keeps of the logs of the pods behind it.
const (
	podLogTailLines = 25
	podLogTailBytes = 4096
	podLogTailPods  = 6
	// For all the reads together.
	podLogTailTimeout = 15 * time.Second
)

// podsToExplain picks, among the named pods, the ones a failed deploy has to
// account for: the ones not Ready first, then the Ready ones that restarted,
// which may only have waited for something (the Open5GS functions do).
func podsToExplain(pods []v1.Pod, names []string) []*v1.Pod {
	wanted := make(map[string]bool, len(names))
	for _, n := range names {
		wanted[n] = true
	}
	var unready, restarted []*v1.Pod
	for i := range pods {
		pod := &pods[i]
		if !wanted[pod.Name] || len(pod.Spec.Containers) == 0 {
			continue
		}
		ready := false
		for _, c := range pod.Status.Conditions {
			if c.Type == v1.PodReady && c.Status == v1.ConditionTrue {
				ready = true
			}
		}
		switch {
		case !ready:
			unready = append(unready, pod)
		case MainRestarts(pod) > 0:
			restarted = append(restarted, pod)
		}
	}
	byName := func(l []*v1.Pod) {
		sort.Slice(l, func(i, j int) bool { return l[i].Name < l[j].Name })
	}
	byName(unready)
	byName(restarted)
	return append(unready, restarted...)
}

// MainRestarts is how many times the pod's main container restarted.
func MainRestarts(pod *v1.Pod) int {
	for _, cs := range pod.Status.ContainerStatuses {
		if cs.Name == pod.Spec.Containers[0].Name {
			return int(cs.RestartCount)
		}
	}
	return 0
}

// logTail keeps the last lines of a log within the byte budget, whole lines.
func logTail(text string) string {
	text = strings.TrimRight(text, "\n")
	if len(text) > podLogTailBytes {
		text = text[len(text)-podLogTailBytes:]
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}
	lines := strings.Split(text, "\n")
	if len(lines) > podLogTailLines {
		lines = lines[len(lines)-podLogTailLines:]
	}
	return strings.Join(lines, "\n")
}

// UnreadyPodLogs reads the end of the log of every named pod that is not
// Ready or restarted, and of the run before its last restart. A deploy that
// rolls back deletes the pods and their logs with them, so this is what is
// left to say why one never got Ready. A pod whose container never started
// has no log and is left out. A handful of pods at most, and bounded in time:
// a worker that stopped answering must not hold the answer.
func UnreadyPodLogs(namespace string, podNames []string) []types.PodLogTail {
	ctx, cancel := context.WithTimeout(context.Background(), podLogTailTimeout)
	defer cancel()
	list, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil
	}
	read := func(pod *v1.Pod, previous bool) string {
		raw, err := kubeclient.Clientset.CoreV1().Pods(namespace).GetLogs(pod.Name, &v1.PodLogOptions{
			Container: pod.Spec.Containers[0].Name,
			Previous:  previous,
			TailLines: ptr.To(int64(podLogTailLines)),
		}).DoRaw(ctx)
		// The kubelet answers a log it no longer has with a sentence of its own.
		if err != nil || strings.HasPrefix(string(raw), "unable to retrieve container logs") || strings.HasPrefix(string(raw), "failed to try resolving symlinks") {
			return ""
		}
		return logTail(string(raw))
	}
	var out []types.PodLogTail
	for _, pod := range podsToExplain(list.Items, podNames) {
		if len(out) == podLogTailPods || ctx.Err() != nil {
			break
		}
		tail := types.PodLogTail{Pod: pod.Name, Restarts: MainRestarts(pod), Log: read(pod, false)}
		// A run that printed the same as the last adds nothing.
		if tail.Restarts > 0 {
			if tail.PreviousLog = read(pod, true); tail.PreviousLog == tail.Log {
				tail.PreviousLog = ""
			}
		}
		if tail.Log == "" && tail.PreviousLog == "" {
			continue
		}
		applog.Warnf("%s/%s did not hold up (%d restart(s)), the end of its log:\n%s", namespace, pod.Name, tail.Restarts,
			strings.TrimSpace(tail.PreviousLog+"\n"+tail.Log))
		out = append(out, tail)
	}
	return out
}
