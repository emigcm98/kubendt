package helpers

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kubendt/applog"
	"kubendt/capabilities"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"kubendt/actions"
	drivers_meta "kubendt/drivers/meta"
	drvreg "kubendt/drivers/registry"
	"kubendt/kubeclient"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Helpers for the traceroute path visualization. A real traceroute runs in the
// pod's toolbox inside the source pod's netns, and each L3 hop is
// mapped back to a topology node so the frontend can animate the packet.

// An IPv4 or IPv6 literal, the latter by its colons.
const traceIPPat = `\d+\.\d+\.\d+\.\d+|[0-9a-fA-F:]*:[0-9a-fA-F:.]*`

var (
	// A DNS hostname; an IP literal of either family is checked with net.ParseIP.
	// The destination is always passed as a single argv element, never through
	// a shell, so this is just defence in depth.
	traceDestRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,253}[A-Za-z0-9])?$`)
	// TTL and responding IP of a hop line in "-n" mode. It stops at the IP so it
	// also matches tcptraceroute lines that put "[open]" before the RTT. The RTT
	// is pulled out separately by traceRTTRe.
	traceHopRe = regexp.MustCompile(`^\s*(\d+)\s+(` + traceIPPat + `)`)
	// First "<n> ms" reading on the line.
	traceRTTRe = regexp.MustCompile(`([0-9.]+)\s*ms`)
	// Just the leading TTL, so timeout lines get a hop too.
	traceTTLRe = regexp.MustCompile(`^\s*(\d+)\s`)
	// The ICMP unreachable flag a router appends when it drops the probe, like
	// "!N", "!H", "!X" or "!13".
	traceUnreachRe = regexp.MustCompile(`\s!([A-Za-z0-9]+)`)
	// Target IP from a banner line. traceroute writes "traceroute to host
	// (1.2.3.4), ...", tcptraceroute writes "Tracing the path to 8.8.8.8 on TCP
	// port 80 ...". Prefer an IP in parentheses, otherwise take the first bare IP.
	traceParenIPRe = regexp.MustCompile(`\((` + traceIPPat + `)\)`)
	traceAnyIPRe   = regexp.MustCompile(`(` + traceIPPat + `)`)
	// One "ip -o addr show" line into (iface, address), either family.
	traceAddrRe = regexp.MustCompile(`^\d+:\s+(\S+)\s+inet6?\s+([0-9a-fA-F:.]+)/`)
)

// podAddresses returns ip to iface for every address of the pod, both
// families. It keeps the MAC-less TUN devices (ogstun, uesimtun0) that the
// standard interface listing drops, which is what lets a tunnel endpoint like
// 192.168.10.1 resolve to the UPF even though it is a runtime interface not in
// the declared topology. A guest VM is asked in the guest, its pod's netns
// holds none of its addresses. One cheap exec per pod.
func podAddresses(pod *v1.Pod) map[string]string {
	argv := []string{"ip", "-o", "addr", "show"}
	var stdout string
	var err error
	if IsGuest(pod.Labels) {
		drv, derr := GetDriverForListedPod(pod)
		if derr != nil {
			return map[string]string{}
		}
		gp, ok := drv.(drivers_meta.GuestToolProvider)
		if !ok {
			return driverAddresses(drv, pod)
		}
		stdout, _, err = ExecInPod(pod.Namespace, pod.Name, append(gp.GuestWrapper(), argv...))
	} else {
		stdout, _, err = ExecNetns(pod.Namespace, pod.Name, argv)
	}
	if err != nil {
		return map[string]string{}
	}
	return parsePodAddresses(stdout)
}

// driverAddresses asks the driver of a router with no tools to run in its
// dataplane, a freeRtr, for the addresses its own read of the interfaces has.
func driverAddresses(drv any, pod *v1.Pod) map[string]string {
	inspector, reads := drv.(drivers_meta.EffectiveInterfaceInspector)
	if _, routes := drv.(capabilities.L3Capable); !reads || !routes {
		return map[string]string{}
	}
	entries, err := inspector.GetEffectiveInterfaces(pod.Namespace, pod.Name)
	if err != nil {
		return map[string]string{}
	}
	return entryAddresses(entries)
}

// entryAddresses is ip to iface out of a driver's interface entries, less
// the addresses parsePodAddresses drops.
func entryAddresses(entries []map[string]string) map[string]string {
	out := map[string]string{}
	for _, e := range entries {
		for _, cidr := range strings.Split(e["addresses"], ",") {
			ip := strings.ToLower(stripMask(strings.TrimSpace(cidr)))
			if ip == "" || strings.HasPrefix(ip, "127.") || ip == "::1" || strings.HasPrefix(ip, "fe80:") {
				continue
			}
			out[ip] = e["interface"]
		}
	}
	return out
}

// parsePodAddresses reads "ip -o addr show" lines, leaving out the host's own
// loopback addresses and the link-local ones, which no trace ever reports.
// An address a router carries on lo stays, a trace to it ends on that router.
func parsePodAddresses(stdout string) map[string]string {
	out := map[string]string{}
	sc := bufio.NewScanner(strings.NewReader(stdout))
	for sc.Scan() {
		m := traceAddrRe.FindStringSubmatch(sc.Text())
		if m == nil {
			continue
		}
		iface := m[1]
		if i := strings.IndexByte(iface, '@'); i >= 0 {
			iface = iface[:i]
		}
		ip := strings.ToLower(m[2])
		if strings.HasPrefix(ip, "127.") || ip == "::1" || strings.HasPrefix(ip, "fe80:") {
			continue
		}
		out[ip] = iface
	}
	return out
}

// MaxConsecutiveTraceTimeouts is how many no-reply hops in a row we tolerate
// before giving up. Stops a silent black hole from dragging on to -m 30.
const MaxConsecutiveTraceTimeouts = 3

// ParseTraceUnreachable returns the ICMP unreachable flag ("!N", "!H") a router
// appended to a hop line, or "" for a normal reply.
func ParseTraceUnreachable(line string) string {
	if m := traceUnreachRe.FindStringSubmatch(line); m != nil {
		return "!" + m[1]
	}
	return ""
}

// ParseTraceTarget extracts the resolved target IP from the traceroute banner,
// or "" for any non-banner line.
func ParseTraceTarget(line string) string {
	if !strings.HasPrefix(line, "traceroute to") && !strings.HasPrefix(line, "Tracing the path to") {
		return ""
	}
	if m := traceParenIPRe.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	if m := traceAnyIPRe.FindStringSubmatch(line); m != nil {
		return m[1]
	}
	return ""
}

// ValidTraceDest reports whether dest is a safe IP address or hostname to
// trace toward.
func ValidTraceDest(dest string) bool {
	dest = strings.TrimSpace(dest)
	return dest != "" && len(dest) <= 255 && (net.ParseIP(dest) != nil || traceDestRe.MatchString(dest))
}

// TraceMethodError says why the probe method cannot reach dest: tcptraceroute
// is IPv4 only, so a TCP trace (not an mtr, which probes TCP itself) toward
// a v6 address has no tool.
func TraceMethodError(dest, method string, metrics bool) error {
	if method == "tcp" && !metrics && capabilities.IsIPv6(dest) {
		return errors.New("TCP traceroute is IPv4 only (tcptraceroute has no IPv6); use ICMP or UDP, or the metrics mode")
	}
	return nil
}

// BuildTraceCommand returns the argv for the requested probe method. ICMP ("-I")
// is the default; TCP goes through tcptraceroute (SYN probes to port 80);
// -6 toward an IPv6 address, where the ICMP method sends UDP probes so every
// router on the way answers. The toolbox ships the modern traceroute, which
// fires its probes concurrently: identical ICMP probes sent within
// microseconds share one flow, and on a link between workers the worker's
// own conntrack drops the simultaneous first packets of a flow (clash
// resolution), so the probes are spaced 10 ms apart.
func BuildTraceCommand(dest, method string) []string {
	if method == "tcp" {
		return []string{"tcptraceroute", "-n", "-q", "1", "-w", "2", "-m", "30", dest, "80"}
	}
	v6 := capabilities.IsIPv6(dest)
	cmd := []string{"traceroute"}
	if v6 {
		cmd = append(cmd, "-6")
	}
	cmd = append(cmd, "-n", "-q", "1", "-m", "30", "-w", "2", "-z", "0.01")
	if method == "icmp" && !v6 {
		cmd = append(cmd, "-I")
	}
	// udp is the BusyBox traceroute default, no extra flag
	return append(cmd, dest)
}

// TraceHop is one parsed hop, tagged with the topology node it resolves to.
// Kind is "l3" for a resolved node, "cluster" for Kubernetes infrastructure
// (a pod-CIDR gateway or a node IP, crossed when a router exits through its
// cluster eth0), "external" for a real IP that belongs to no node (a physical
// gateway or the internet), or "timeout" for no reply.
type TraceHop struct {
	TTL   int     `json:"ttl"`
	IP    string  `json:"ip,omitempty"`
	RTT   float64 `json:"rtt,omitempty"`
	Node  string  `json:"node,omitempty"`  // resolved pod name, matches the graph node id
	Iface string  `json:"iface,omitempty"` // interface of that node the answer came from
	Kind  string  `json:"kind"`
	// Unreachable holds the ICMP flag ("!N", "!H") when a router dropped the
	// probe, empty otherwise.
	Unreachable string   `json:"unreachable,omitempty"`
	Path        []string `json:"path,omitempty"` // pods to cross from the previous hop to this one
	// Legs are the cables of that path, one per step of it, none for a tunnel.
	Legs []TraceLeg `json:"legs,omitempty"`
	// Segment is "link" for a real topology path (maybe through switches) or
	// "tunnel" for an overlay jump like a GTP-U tunnel, which the frontend draws
	// dashed.
	Segment string `json:"segment,omitempty"`
	// Metrics is only set in metrics (mtr) mode.
	Metrics *TraceMetrics `json:"metrics,omitempty"`
}

// TraceMetrics holds one hop's mtr stats. Times in milliseconds, loss in percent.
type TraceMetrics struct {
	Loss  float64 `json:"loss"`
	Avg   float64 `json:"avg"`
	Best  float64 `json:"best"`
	Worst float64 `json:"worst"`
	Last  float64 `json:"last"`
	StDev float64 `json:"stdev"` // jitter
	Gmean float64 `json:"gmean"`
	Sent  int     `json:"sent"`
}

// AnnotateTraceHop resolves an IP to its node and rebuilds the path from prevPod,
// either a link path through switches, with its cables, or a tunnel when
// there is no path. Both the traceroute and mtr paths use it so they annotate
// the same way.
func AnnotateTraceHop(ip, prevPod string, ipIndex map[string]TraceIPNode, topo *TraceTopology, cluster *TraceClusterInfo) (kind, node, iface, segment string, path []string, legs []TraceLeg) {
	if n, found := ipIndex[ip]; found {
		kind = "l3"
		node = n.Pod
		iface = n.Iface
		if p, l := topo.way(prevPod, node, iface); p != nil {
			path, legs = p, l
			segment = "link"
		} else {
			path = []string{prevPod, node}
			segment = "tunnel"
		}
		return
	}
	if cluster.Contains(ip) {
		kind = "cluster"
		return
	}
	kind = "external"
	return
}

// BuildMtrCommand returns the mtr argv for a one-shot JSON report over `cycles`
// probe rounds. ICMP by default, -u for UDP, -T -P 80 for TCP, matching the
// traceroute method choice.
func BuildMtrCommand(dest, method string, cycles int) []string {
	if cycles < 1 {
		cycles = 5
	}
	if cycles > 60 {
		cycles = 60
	}
	cmd := []string{"mtr", "-n", "--json", "-c", strconv.Itoa(cycles)}
	if capabilities.IsIPv6(dest) {
		cmd = append(cmd, "-6")
	}
	switch method {
	case "udp":
		cmd = append(cmd, "-u")
	case "tcp":
		cmd = append(cmd, "-T", "-P", "80")
	}
	return append(cmd, dest)
}

// MtrHub is one hop from an mtr --json report.
type MtrHub struct {
	Count int
	Host  string
	Loss  float64
	Avg   float64
	Best  float64
	Worst float64
	Last  float64
	StDev float64
	Gmean float64
	Sent  int
}

// ParseMtrReport parses mtr --json output into its ordered hub list.
func ParseMtrReport(b []byte) ([]MtrHub, error) {
	var r struct {
		Report struct {
			Hubs []struct {
				Count int     `json:"count"`
				Host  string  `json:"host"`
				Loss  float64 `json:"Loss%"`
				Snt   int     `json:"Snt"`
				Last  float64 `json:"Last"`
				Avg   float64 `json:"Avg"`
				Best  float64 `json:"Best"`
				Wrst  float64 `json:"Wrst"`
				StDev float64 `json:"StDev"`
				Gmean float64 `json:"Gmean"`
			} `json:"hubs"`
		} `json:"report"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, err
	}
	hubs := make([]MtrHub, 0, len(r.Report.Hubs))
	for _, h := range r.Report.Hubs {
		hubs = append(hubs, MtrHub{
			Count: h.Count, Host: h.Host, Loss: h.Loss,
			Avg: h.Avg, Best: h.Best, Worst: h.Wrst,
			Last: h.Last, StDev: h.StDev, Gmean: h.Gmean, Sent: h.Snt,
		})
	}
	return hubs, nil
}

// RunTrace runs a traceroute (or mtr in metrics mode) inside the debug
// container, calls emit for each resolved hop as it comes, and returns the
// outcome ("delivered", "unreachable" or "unreached"). It is the shared core
// behind the live WebSocket stream and the one-shot REST report. The WebSocket
// emit forwards each hop to the browser, the REST one appends to a slice.
// Cancelling ctx (client disconnect or timeout) aborts the probe.
//
// A hop may be emitted twice: again, with its TTL, when the next one settles
// which cable it took (PutTraceHop keeps a list right).
func RunTrace(ctx context.Context, namespace, pod, container, dest, method string, metrics bool, cycles int,
	ipIndex map[string]TraceIPNode, topo *TraceTopology, cluster *TraceClusterInfo,
	probeWrapper []string, emit func(TraceHop)) (string, error) {

	walk := &traceWalk{topo: topo, index: ipIndex, cluster: cluster, prev: pod}

	// Guest-VM drivers prefix the probe (e.g. ["ssh_qemu", "sudo"]) so it runs
	// inside the guest instead of the pod netns.
	wrap := func(argv []string) []string {
		if len(probeWrapper) == 0 {
			return argv
		}
		return append(append([]string{}, probeWrapper...), argv...)
	}

	// Metrics mode: one batched mtr report, then annotate each hub.
	if metrics {
		var buf bytes.Buffer
		if err := ExecStreamIntoContainer(ctx, namespace, pod, container, wrap(BuildMtrCommand(dest, method, cycles)), &buf); err != nil && ctx.Err() == nil {
			return "", err
		}
		hubs, err := ParseMtrReport(buf.Bytes())
		if err != nil {
			return "", fmt.Errorf("could not parse mtr output: %w", err)
		}
		reached := false
		// The report comes whole, so every leg is settled before a hop is sent.
		batch := make([]*TraceHop, 0, len(hubs))
		for _, hub := range hubs {
			hop := &TraceHop{TTL: hub.Count}
			// Every hub carries stats (a timeout hub still reports 100% loss).
			hop.Metrics = &TraceMetrics{
				Loss: hub.Loss, Avg: hub.Avg, Best: hub.Best, Worst: hub.Worst,
				Last: hub.Last, StDev: hub.StDev, Gmean: hub.Gmean, Sent: hub.Sent,
			}
			if hub.Host == "" || hub.Host == "???" {
				hop.Kind = "timeout"
			} else {
				hop.IP = hub.Host
				hop.RTT = hub.Avg
				walk.add(hop, hub.Host)
			}
			batch = append(batch, hop)
		}
		for _, hop := range batch {
			emit(*hop)
		}
		if n := len(hubs); n > 0 {
			last := hubs[n-1]
			if last.Host != "" && last.Host != "???" && last.Loss < 100 {
				reached = true
			}
		}
		if reached {
			return "delivered", nil
		}
		return "unreached", nil
	}

	// Trace mode: stream traceroute line by line and emit per hop. A child
	// context lets us stop early on a black hole or an explicit unreachable
	// without cancelling the caller's ctx.
	runCtx, runCancel := context.WithCancel(ctx)
	defer runCancel()

	stdoutReader, stdoutWriter := io.Pipe()
	targetIP := ""
	consecutive := 0
	reached := false
	dropped := false
	streamDone := make(chan struct{})
	go func() {
		defer close(streamDone)
		defer stdoutReader.Close()
		sc := bufio.NewScanner(stdoutReader)
		sc.Buffer(make([]byte, 64*1024), 1024*1024)
		for sc.Scan() {
			line := sc.Text()
			if targetIP == "" {
				if t := ParseTraceTarget(line); t != "" {
					targetIP = t
					continue
				}
			}
			ttl, ip, rtt, isTimeout, ok := ParseTraceHop(line)
			if !ok {
				continue
			}
			hop := &TraceHop{TTL: ttl}
			if isTimeout {
				consecutive++
				hop.Kind = "timeout"
				emit(*hop)
				if consecutive >= MaxConsecutiveTraceTimeouts {
					runCancel() // silent black hole: give up early
					return
				}
				continue
			}
			consecutive = 0
			hop.IP = ip
			hop.RTT = rtt
			if u := ParseTraceUnreachable(line); u != "" {
				hop.Unreachable = u
				dropped = true
			}
			if amended := walk.add(hop, ip); amended != nil {
				emit(*amended)
			}
			if targetIP != "" && ip == targetIP {
				reached = true
			}
			// tcptraceroute marks the destination hop [open]/[closed].
			if strings.Contains(line, "[open]") || strings.Contains(line, "[closed]") {
				reached = true
			}
			emit(*hop)
			if dropped {
				runCancel() // explicit unreachable: definitive stop
				return
			}
		}
	}()

	execErr := ExecStreamIntoContainer(runCtx, namespace, pod, container, wrap(BuildTraceCommand(dest, method)), stdoutWriter)
	_ = stdoutWriter.Close()
	<-streamDone

	// A cancel we triggered (early stop or drop), or the caller's, is not an
	// error. Only a real exec failure with the context still live is.
	if execErr != nil && runCtx.Err() == nil {
		return "", execErr
	}
	outcome := "unreached"
	if dropped {
		outcome = "unreachable"
	} else if reached {
		outcome = "delivered"
	}
	return outcome, nil
}

// ParseTraceHop parses one traceroute output line into a TTL and, when present,
// an IP + RTT. Returns ok=false for the banner line and other non-hop lines.
func ParseTraceHop(line string) (ttl int, ip string, rtt float64, isTimeout, ok bool) {
	if m := traceHopRe.FindStringSubmatch(line); m != nil {
		ttl, _ = strconv.Atoi(m[1])
		if r := traceRTTRe.FindStringSubmatch(line); r != nil {
			rtt, _ = strconv.ParseFloat(r[1], 64)
		}
		return ttl, m[2], rtt, false, true
	}
	// A line that starts with a hop number but has no IP is a timeout ("* * *").
	if m := traceTTLRe.FindStringSubmatch(line); m != nil {
		if strings.Contains(line, "*") {
			ttl, _ = strconv.Atoi(m[1])
			return ttl, "", 0, true, true
		}
	}
	return 0, "", 0, false, false
}

// TraceIPNode maps an IP to the node (pod) and interface that owns it.
type TraceIPNode struct {
	Pod   string
	Iface string
}

func stripMask(cidr string) string {
	if i := strings.IndexByte(cidr, '/'); i >= 0 {
		return cidr[:i]
	}
	return cidr
}

// BuildTraceIPIndex builds an IP to {pod, iface} index for the whole namespace
// from two sources, so tunnels and config-applied addresses are all covered.
// One is the IPs declared on the topology links, which catch guest addresses a
// driver keeps inside a VM. The other is the live interfaces of every pod, where
// TUN devices (ogstun, uesimtun0) and config-applied addresses show up. The live
// pass wins on conflict since it reflects the running dataplane.
func BuildTraceIPIndex(namespace string) (map[string]TraceIPNode, error) {
	idx := make(map[string]TraceIPNode)

	// Declared link IPs first, as a fallback.
	if links, err := BuildLinksFromTopologyCRDs(namespace); err == nil {
		for _, l := range links {
			if l.Node != "" && l.Node != "external" {
				for _, a := range l.LocalIP {
					idx[stripMask(a)] = TraceIPNode{Pod: l.Node, Iface: l.LocalIntf}
				}
			}
			if l.PeerNode != "" && l.PeerNode != "external" {
				for _, a := range l.PeerIP {
					idx[stripMask(a)] = TraceIPNode{Pod: l.PeerNode, Iface: l.PeerIntf}
				}
			}
		}
	}

	// Then the live addresses of every pod, in parallel. This keeps the
	// MAC-less TUN devices (ogstun, uesimtun0) so tunnel endpoints resolve.
	pods, err := kubeclient.Clientset.CoreV1().Pods(namespace).List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("error listing pods for trace index: %w", err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	held := map[string][]TraceIPNode{}
	byName := map[string]*v1.Pod{}
	for _, pod := range pods.Items {
		if pod.Status.Phase != "Running" {
			continue
		}
		byName[pod.Name] = &pod
		wg.Add(1)
		go func(pod *v1.Pod) {
			defer wg.Done()
			addrs := podAddresses(pod)
			if len(addrs) == 0 {
				return
			}
			mu.Lock()
			for ip, iface := range addrs {
				held[ip] = append(held[ip], TraceIPNode{Pod: pod.Name, Iface: iface})
			}
			mu.Unlock()
		}(&pod)
	}
	wg.Wait()
	for ip, nodes := range held {
		idx[ip] = addressHolder(nodes, func(n TraceIPNode) bool { return interfaceCarries(byName[n.Pod], n.Iface) })
	}
	return idx, nil
}

// addressHolder picks, among the pods that carry one address, the one a
// packet to it reaches. Routers that share a gateway address all have it,
// and only the one that holds it has it on an interface that is up.
func addressHolder(nodes []TraceIPNode, up func(TraceIPNode) bool) TraceIPNode {
	if len(nodes) == 1 {
		return nodes[0]
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Pod < nodes[j].Pod })
	for _, n := range nodes {
		if up(n) {
			return n
		}
	}
	return nodes[0]
}

// interfaceCarries says whether an interface of the pod, or of its guest,
// is up, or of a kind that never says, a loopback or a tunnel. One that
// cannot be read counts as up.
func interfaceCarries(pod *v1.Pod, iface string) bool {
	argv := []string{"cat", "/sys/class/net/" + iface + "/operstate"}
	if IsGuest(pod.Labels) {
		drv, err := GetDriverForListedPod(pod)
		gp, ok := drv.(drivers_meta.GuestToolProvider)
		if err != nil || !ok {
			return true
		}
		argv = append(gp.GuestWrapper(), argv...)
	}
	stdout, _, err := ExecInPod(pod.Namespace, pod.Name, argv)
	state := strings.TrimSpace(stdout)
	return err != nil || state == "up" || state == "unknown"
}

// TraceClusterInfo holds the cluster's pod CIDRs and node IPs, so fabric
// hops (a router exiting through its cluster eth0) are told apart from hops
// beyond a topology external uplink.
type TraceClusterInfo struct {
	nets []*net.IPNet
	ips  map[string]bool
}

// Contains reports whether ip belongs to the cluster infrastructure.
func (c *TraceClusterInfo) Contains(ip string) bool {
	if c == nil {
		return false
	}
	if c.ips[ip] {
		return true
	}
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return false
	}
	for _, n := range c.nets {
		if n.Contains(parsed) {
			return true
		}
	}
	return false
}

// BuildTraceClusterInfo collects every node's pod CIDRs and addresses. On
// API failure it returns an empty info and hops degrade to "external".
func BuildTraceClusterInfo() *TraceClusterInfo {
	info := &TraceClusterInfo{ips: map[string]bool{}}
	nodes, err := kubeclient.Clientset.CoreV1().Nodes().List(context.TODO(), metav1.ListOptions{})
	if err != nil {
		applog.Warnf("Trace: could not list nodes for cluster info: %v (cluster hops will show as external)", err)
		return info
	}
	for _, n := range nodes.Items {
		cidrs := n.Spec.PodCIDRs
		if len(cidrs) == 0 && n.Spec.PodCIDR != "" {
			cidrs = []string{n.Spec.PodCIDR}
		}
		for _, c := range cidrs {
			if _, ipnet, err := net.ParseCIDR(c); err == nil {
				info.nets = append(info.nets, ipnet)
			}
		}
		for _, a := range n.Status.Addresses {
			if a.Type == v1.NodeInternalIP || a.Type == v1.NodeExternalIP {
				info.ips[a.Address] = true
			}
		}
	}
	return info
}

// BFSPath returns the shortest path of pod names from src to dst, both ends
// included, or nil when they are not connected (the tunnel case). src==dst
// returns [src].
func BFSPath(adj map[string][]string, src, dst string) []string {
	if src == "" || dst == "" {
		return nil
	}
	if src == dst {
		return []string{src}
	}
	prev := map[string]string{src: ""}
	queue := []string{src}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, nb := range adj[cur] {
			if _, seen := prev[nb]; seen {
				continue
			}
			prev[nb] = cur
			if nb == dst {
				// reconstruct
				path := []string{dst}
				for p := cur; p != ""; p = prev[p] {
					path = append([]string{p}, path...)
				}
				return path
			}
			queue = append(queue, nb)
		}
	}
	return nil
}

// DriverIsL3Capable reports whether the named driver exposes the L3Capable
// capability. An empty or unknown driver counts as not L3-capable.
func DriverIsL3Capable(driverName string) bool {
	if strings.TrimSpace(driverName) == "" {
		return false
	}
	inst, err := drvreg.NewByName(driverName)
	if err != nil {
		return false
	}
	for _, cd := range actions.ForDriver(inst) {
		if cd.ID == "L3Capable" {
			return true
		}
	}
	return false
}
