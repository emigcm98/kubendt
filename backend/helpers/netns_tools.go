package helpers

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"kubendt/executor"
	"kubendt/kubeclient"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The netns tools (ip, bridge, tc, iptables) run where the pod has them: in
// its main container when the image ships them, in the toolbox when not. The
// toolbox shares the pod's network namespace, so the outcome is the same;
// what differs is one more container on the pod. The choice is per pod and
// per tool class and stays while the pod lives; a recreated pod runs the same
// image, so it is kept across restarts too, the toolbox re-injected on demand.
// bridge is a class of its own because busybox ships ip without it.

type toolClass string

const (
	toolNone      toolClass = ""          // files of the pod, vtysh, a custom command with none of the tools below: the pod itself
	toolNetns     toolClass = "netns"     // ip, tc
	toolBridge    toolClass = "bridge"    // bridge, ip with bridge options, and the ip calls of the same script
	toolIptables  toolClass = "iptables"  // iptables, ip6tables
	toolConntrack toolClass = "conntrack" // conntrack, which forgets tracked connections, and the iptables calls of the same script
	toolTayga     toolClass = "tayga"     // tayga, the NAT64 translator
	toolDHCP      toolClass = "dhcp"      // udhcpc, the DHCP client, and the files it keeps where it runs
	toolMulticast toolClass = "multicast" // iperf 2, a multicast receiver, and the files it keeps where it runs
)

var toolInToolbox sync.Map // "namespace/pod/class" -> bool

// A tool counts when it is the command, or a command of a shell script: at
// the start, right after a shell operator, or opening a nested `sh -c '...'`.
// "no ip route" inside a vtysh argument is not one.
const toolAt = `(?:^|[;&|({!]\s*|\b(?:sh|bash)\s+-c\s+["']\s*)`

var (
	netnsToolRe = regexp.MustCompile(toolAt + `(ip|tc)(?:\s|$)`)
	// An ip call with bridge options (`type bridge stp_state 1`, `type
	// bridge_slave cost 10`), one that makes or reads a VXLAN or a GRE
	// device, or a neighbour write (busybox's `ip neigh` only shows and
	// flushes) needs iproute2's ip, which ships next to the bridge tool, so it
	// is of that class too; a bare `type bridge` is not, busybox creates a
	// bridge fine.
	bridgeToolRe    = regexp.MustCompile(toolAt + `bridge(?:\s|$)|\btype bridge_slave\b|\btype bridge\s+\S|\btype (?:vxlan|gre)\b|\bneigh\s+(?:add|del|change|replace)\b`)
	iptablesToolRe  = regexp.MustCompile(toolAt + `(iptables|ip6tables)(?:\s|$)`)
	taygaToolRe     = regexp.MustCompile(toolAt + `tayga(?:\s|$)`)
	conntrackToolRe = regexp.MustCompile(toolAt + `conntrack(?:\s|$)`)
	// Every command of the DHCP client names udhcpc or a file of its own, and
	// all of them go where the first one ran.
	dhcpToolRe = regexp.MustCompile(`\budhcpc\b`)
	// And every command of a multicast receiver names a file of its own.
	multicastToolRe = regexp.MustCompile(`\bkubendt-mcast\b`)
)

// toolClassOf says which netns tools a command needs: from argv[0] for a
// plain command, from the script for `sh -c`.
func toolClassOf(argv []string) toolClass {
	if len(argv) == 0 {
		return toolNone
	}
	text := strings.Join(argv, " ")
	if (argv[0] == "sh" || argv[0] == "bash") && len(argv) >= 3 && argv[1] == "-c" {
		text = argv[2]
	}
	switch {
	case dhcpToolRe.MatchString(text):
		return toolDHCP
	case multicastToolRe.MatchString(text):
		return toolMulticast
	case taygaToolRe.MatchString(text):
		return toolTayga
	case conntrackToolRe.MatchString(text):
		return toolConntrack
	case iptablesToolRe.MatchString(text):
		return toolIptables
	case bridgeToolRe.MatchString(text):
		return toolBridge
	case netnsToolRe.MatchString(text):
		return toolNetns
	}
	return toolNone
}

// keepsFiles says whether the commands of a class belong to a process that
// stays where it was started, with files of its own beside it.
func keepsFiles(class toolClass) bool { return class == toolDHCP || class == toolMulticast }

// toolClassOfRows is the class of an action: the rarest tool any row needs
// wins, the toolbox has them all.
func toolClassOfRows(rows [][]string) toolClass {
	class := toolNone
	for _, r := range rows {
		switch toolClassOf(r) {
		case toolDHCP:
			return toolDHCP
		case toolMulticast:
			return toolMulticast
		case toolTayga:
			return toolTayga
		case toolConntrack:
			class = toolConntrack
		case toolIptables:
			if class != toolConntrack {
				class = toolIptables
			}
		case toolBridge:
			if class != toolIptables && class != toolConntrack {
				class = toolBridge
			}
		case toolNetns:
			if class == toolNone {
				class = toolNetns
			}
		}
	}
	return class
}

func toolProbe(class toolClass) string {
	switch class {
	case toolDHCP:
		return "udhcpc"
	case toolMulticast:
		return "iperf"
	case toolTayga:
		return "tayga"
	case toolConntrack:
		return "conntrack"
	case toolIptables:
		return "iptables"
	case toolBridge:
		return "bridge"
	}
	return "ip"
}

// NetnsContainer is the container that runs commands of the class on the pod:
// "" for the pod's own, the toolbox's name otherwise, injected when the pod
// has none yet.
func NetnsContainer(namespace, podName string, class toolClass) (string, error) {
	if class == toolNone || !runsInToolbox(namespace, podName, class) {
		return "", nil
	}
	return toolboxFor(namespace, podName)
}

// runsInToolbox says whether the pod's image lacks the tool of the class. The
// first call for a class asks the pod once.
func runsInToolbox(namespace, podName string, class toolClass) bool {
	key := namespace + "/" + podName + "/" + string(class)
	if v, ok := toolInToolbox.Load(key); ok {
		return v.(bool)
	}
	_, _, err := ExecInPod(namespace, podName, []string{"sh", "-c", "command -v " + toolProbe(class)})
	toolInToolbox.Store(key, err != nil)
	return err != nil
}

// AppliedNoEarlierThan narrows how far back the history counts for an action
// of these commands. One that leaves a process in the toolbox, the NAT64
// translator, the DHCP client or a multicast receiver, went with the toolbox
// it ran in, so it has
// to be as new as the one running now, and nothing counts when none runs.
func AppliedNoEarlierThan(namespace, podName string, commands [][]string, podCreated time.Time) time.Time {
	class := toolClassOfRows(commands)
	if (class != toolTayga && class != toolDHCP && class != toolMulticast) || !runsInToolbox(namespace, podName, class) {
		return podCreated
	}
	pod, err := kubeclient.Clientset.CoreV1().Pods(namespace).Get(context.TODO(), podName, metav1.GetOptions{})
	if err != nil {
		return podCreated
	}
	return toolboxEpoch(pod, podCreated, time.Now())
}

// toolboxClockSlack covers a worker's clock ahead of the backend's: the
// toolbox's start is the kubelet's time, an action's stamp is ours.
const toolboxClockSlack = time.Minute

// toolboxEpoch is when the pod's running toolbox started, now when it has
// none, and never before the pod itself.
func toolboxEpoch(pod *v1.Pod, podCreated, now time.Time) time.Time {
	_, started := runningToolbox(pod)
	if started.IsZero() {
		return now
	}
	if epoch := started.Add(-toolboxClockSlack); epoch.After(podCreated) {
		return epoch
	}
	return podCreated
}

func toolboxFor(namespace, podName string) (string, error) {
	c, _, err := EnsureToolbox(namespace, podName, nil)
	if err != nil {
		return "", fmt.Errorf("could not ensure the toolbox: %w", err)
	}
	return c, nil
}

// ExecNetns runs a command that needs a netns tool where the pod has it. On
// first contact it tries the pod and moves to the toolbox only when the tool
// is missing, so an image that ships it never pays an extra exec.
func ExecNetns(namespace, podName string, argv []string) (stdout, stderr string, err error) {
	class := toolClassOf(argv)
	if class == toolNone {
		return ExecInPod(namespace, podName, argv)
	}
	// BusyBox has an ip of its own, which answers an option of iproute2's
	// with its usage and not as a program that is missing: for what needs
	// iproute2 the pod is asked for the bridge tool first, as an action does.
	if class == toolBridge && runsInToolbox(namespace, podName, class) {
		return execNetnsInToolbox(namespace, podName, argv)
	}
	// What a DHCP client or a multicast receiver left is read where it runs,
	// by a script that calls no tool the pod could be found to lack. With no
	// toolbox there is none of them, and none is injected to learn it.
	if keepsFiles(class) && runsInToolbox(namespace, podName, class) {
		c := findRunningToolbox(namespace, podName)
		if c == "" {
			return "", "", nil
		}
		stdout, stderr, err = ExecInContainer(namespace, podName, c, argv)
		return strings.TrimSpace(stdout), strings.TrimSpace(stderr), err
	}
	key := namespace + "/" + podName + "/" + string(class)
	if v, ok := toolInToolbox.Load(key); ok && v.(bool) {
		return execNetnsInToolbox(namespace, podName, argv)
	}
	stdout, stderr, err = ExecInPod(namespace, podName, argv)
	switch {
	case err == nil:
		toolInToolbox.Store(key, false)
	case isBinaryNotFound(err, stderr) || executor.MissingProgram(stderr) != "":
		toolInToolbox.Store(key, true)
		return execNetnsInToolbox(namespace, podName, argv)
	}
	return stdout, stderr, err
}

func execNetnsInToolbox(namespace, podName string, argv []string) (string, string, error) {
	c, err := toolboxFor(namespace, podName)
	if err != nil {
		return "", "", err
	}
	stdout, stderr, err := ExecInContainer(namespace, podName, c, argv)
	return strings.TrimSpace(stdout), strings.TrimSpace(stderr), err
}

func init() {
	executor.NetnsReadHook = func(namespace, pod string, command []string) ([]byte, error) {
		out, errOut, err := ExecNetns(namespace, pod, command)
		if err != nil {
			return nil, fmt.Errorf("exec error: %v\n%s", err, errOut)
		}
		return []byte(out), nil
	}
}
