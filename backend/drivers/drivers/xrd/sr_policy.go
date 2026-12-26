package xrd

import (
	"regexp"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.SRPolicyCapable = (*XRDRouterDriver)(nil)
var _ capabilities.SRPolicyInspector = (*XRDRouterDriver)(nil)

// An edge is a client of one PCE, from an address of its own, and a policy
// leaves its path to it. The router keeps every PCE it is given, so another
// one takes the place of the one held.
const (
	xrdPCC        = xrdSRTE + " pcc"
	xrdPCCServer  = xrdPCC + " pce address ipv4"
	xrdPolicyPath = "candidate-paths preference 100 dynamic"
)

func xrdPolicy(name string) string { return xrdSRTE + " policy " + name }

func (XRDRouterDriver) SRTESetPCE(pce, local string) [][]string {
	return xrdRows(xrdPCC+" source-address ipv4 "+local, xrdPCCServer+" "+pce)
}

func (XRDRouterDriver) SRTERemovePCE() [][]string {
	return xrdRows("no " + xrdPCC)
}

func (XRDRouterDriver) SRTEAddPolicy(p capabilities.SRPolicy) [][]string {
	policy := xrdPolicy(p.Name())
	return xrdRows(
		policy+" color "+strconv.Itoa(p.Color)+" end-point ipv4 "+p.Endpoint,
		policy+" "+xrdPolicyPath+" pcep",
		policy+" "+xrdPolicyPath+" metric type "+p.Minimize,
	)
}

func (XRDRouterDriver) SRTERemovePolicy(color int, endpoint string) [][]string {
	return xrdRows("no " + xrdPolicy(capabilities.SRPolicyName(color, endpoint)))
}

func xrdSRTEReads(a types.ActionEntry) bool { return a.Type == "srte_set_pce" }

func xrdSRTEFromConfig(cfg xrdConfig, a types.ActionEntry) ([][]string, error) {
	var lines []string
	for _, held := range cfg.under(xrdPCCServer) {
		if f := strings.Fields(held); len(f) == 1 && f[0] != a.PCE {
			lines = append(lines, "no "+xrdPCCServer+" "+f[0])
		}
	}
	return xrdRows(append(lines, xrdPCC+" source-address ipv4 "+a.Local, xrdPCCServer+" "+a.PCE)...), nil
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// xrdSRTEPCERows reads `show segment-routing traffic-eng pcc ipv4 peer`.
func xrdSRTEPCERows(shown string) capabilities.Rows {
	rows := capabilities.Rows{}
	for _, line := range strings.Split(shown, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) >= 3 && f[0] == "Peer" && f[1] == "address:":
			rows = append(rows, map[string]string{"pce": strings.TrimSuffix(f[2], ","), "state": ""})
		case len(f) >= 2 && f[0] == "State" && len(rows) > 0:
			rows[len(rows)-1]["state"] = strings.ToLower(f[1])
		}
	}
	return rows
}

var (
	xrdPolicyHeadRe  = regexp.MustCompile(`^Color: (\d+), End-point: (\S+)`)
	xrdPolicyStateRe = regexp.MustCompile(`Operational: (\w+)`)
	xrdPolicyTypeRe  = regexp.MustCompile(`Metric Type: (\w+)`)
	xrdPolicySIDRe   = regexp.MustCompile(`SID\[\d+\]: (\d+)`)
	xrdPolicyBindRe  = regexp.MustCompile(`Binding SID: (\d+)`)
)

// xrdSRTEPolicyRows reads `show segment-routing traffic-eng policy`: a row
// per policy with the labels of the path it holds, none while it has no
// path.
func xrdSRTEPolicyRows(shown string) capabilities.Rows {
	rows := capabilities.Rows{}
	var row map[string]string
	var labels []string
	flush := func() {
		if row != nil {
			row["labels"] = strings.Join(labels, "/")
			rows = append(rows, row)
		}
		row, labels = nil, nil
	}
	for _, line := range strings.Split(shown, "\n") {
		text := strings.TrimSpace(line)
		if m := xrdPolicyHeadRe.FindStringSubmatch(text); m != nil {
			flush()
			row = map[string]string{"color": m[1], "endpoint": m[2], "state": "", "minimize": "", "binding_label": ""}
			continue
		}
		if row == nil {
			continue
		}
		if m := xrdPolicyStateRe.FindStringSubmatch(text); m != nil {
			row["state"] = m[1]
		}
		if m := xrdPolicyTypeRe.FindStringSubmatch(text); m != nil {
			row["minimize"] = strings.ToLower(m[1])
		}
		if m := xrdPolicySIDRe.FindStringSubmatch(text); m != nil {
			labels = append(labels, m[1])
		}
		if m := xrdPolicyBindRe.FindStringSubmatch(text); m != nil {
			row["binding_label"] = m[1]
		}
	}
	flush()
	return rows
}

func (XRDRouterDriver) SRTEPCE(namespace, pod string) (capabilities.Rows, error) {
	out, err := xrdRead(namespace, pod, "show segment-routing traffic-eng pcc ipv4 peer")
	if err != nil {
		return nil, err
	}
	return xrdSRTEPCERows(out), nil
}

func (XRDRouterDriver) SRTEPolicies(namespace, pod string) (capabilities.Rows, error) {
	out, err := xrdRead(namespace, pod, "show segment-routing traffic-eng policy")
	if err != nil {
		return nil, err
	}
	return xrdSRTEPolicyRows(out), nil
}
