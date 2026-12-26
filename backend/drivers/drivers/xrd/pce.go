package xrd

import (
	"regexp"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.PCECapable = (*XRDRouterDriver)(nil)
var _ capabilities.PCEInspector = (*XRDRouterDriver)(nil)

// The router computes from the address it is given, and draws its map from
// its own IS-IS, told to hand it its database.
const (
	xrdPCE     = "pce"
	xrdPCEFeed = xrdISIS + " distribute link-state"
)

func (XRDRouterDriver) PCESetServer(address string) [][]string {
	return xrdRows(xrdPCE+" address ipv4 "+address, xrdPCEFeed)
}

func (XRDRouterDriver) PCERemoveServer() [][]string {
	return xrdRows("no "+xrdPCE, "no "+xrdPCEFeed)
}

func xrdPCEReads(a types.ActionEntry) bool { return a.Type == "pce_set_server" }

func xrdPCEFromConfig(cfg xrdConfig, a types.ActionEntry) ([][]string, error) {
	if !cfg.isisRuns() {
		return nil, xrdNoISIS(a)
	}
	return xrdRows(xrdPCE+" address ipv4 "+a.Local, xrdPCEFeed), nil
}

// ─── Reads ───────────────────────────────────────────────────────────────────

// xrdPCEClientRows reads `show pce ipv4 peer`: an edge and its session.
func xrdPCEClientRows(shown string) capabilities.Rows {
	rows := capabilities.Rows{}
	for _, line := range strings.Split(shown, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 3 && f[0] == "Peer" && f[1] == "address:":
			rows = append(rows, map[string]string{"client": f[2], "state": ""})
		case len(f) >= 2 && f[0] == "State:" && len(rows) > 0:
			rows[len(rows)-1]["state"] = strings.ToLower(f[1])
		}
	}
	return rows
}

var (
	xrdPCEEndsRe   = regexp.MustCompile(`source (\S+), destination (\S+),`)
	xrdPCEStateRe  = regexp.MustCompile(`Operation (\w+)`)
	xrdPCEMetricRe = regexp.MustCompile(`Metric type: (\w+) \(\d+\), Accumulated Metric (\d+)`)
	xrdPCELabelRe  = regexp.MustCompile(`SID\[\d+\]: .*Label (\d+)`)
)

// xrdPCEPathRows reads `show pce lsp detail`: a row per path, with the
// labels this router computed for it, or the ones the edge reports when
// another gave them.
func xrdPCEPathRows(shown string) capabilities.Rows {
	rows := capabilities.Rows{}
	client, section := "", ""
	var row map[string]string
	labels := map[string][]string{}
	flush := func() {
		if row == nil {
			return
		}
		from := "computed"
		if len(labels[from]) == 0 {
			from = "reported"
		}
		row["labels"] = strings.Join(labels[from], "/")
		row["minimize"], row["metric"] = row[from+"-minimize"], row[from+"-metric"]
		for _, k := range []string{"computed", "reported"} {
			delete(row, k+"-minimize")
			delete(row, k+"-metric")
		}
		rows = append(rows, row)
		row, labels = nil, map[string][]string{}
	}
	for _, line := range strings.Split(shown, "\n") {
		text := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(text, "PCC ") && strings.HasSuffix(text, ":"):
			flush()
			client = strings.TrimSuffix(strings.TrimPrefix(text, "PCC "), ":")
		case strings.HasPrefix(text, "Tunnel Name:"):
			flush()
			row = map[string]string{"client": client, "name": strings.TrimSpace(strings.TrimPrefix(text, "Tunnel Name:")), "endpoint": "", "state": ""}
			section = ""
		case row == nil:
		case strings.HasPrefix(text, "Reported path:"):
			section = "reported"
		case strings.HasPrefix(text, "Computed path:"):
			section = "computed"
		case strings.HasPrefix(text, "Reverse path:"), strings.HasPrefix(text, "Recorded path:"), strings.HasPrefix(text, "Disjoint Group"):
			section = ""
		case xrdPCEEndsRe.MatchString(text):
			row["endpoint"] = xrdPCEEndsRe.FindStringSubmatch(text)[2]
		case strings.HasPrefix(text, "State:") && xrdPCEStateRe.MatchString(text):
			row["state"] = strings.ToLower(xrdPCEStateRe.FindStringSubmatch(text)[1])
		case section != "" && xrdPCEMetricRe.MatchString(text):
			m := xrdPCEMetricRe.FindStringSubmatch(text)
			row[section+"-minimize"], row[section+"-metric"] = strings.ToLower(m[1]), m[2]
		case section != "" && xrdPCELabelRe.MatchString(text):
			labels[section] = append(labels[section], xrdPCELabelRe.FindStringSubmatch(text)[1])
		}
	}
	flush()
	return rows
}

func (XRDRouterDriver) PCEClients(namespace, pod string) (capabilities.Rows, error) {
	out, err := xrdRead(namespace, pod, "show pce ipv4 peer")
	if err != nil {
		return nil, err
	}
	return xrdPCEClientRows(out), nil
}

func (XRDRouterDriver) PCEPaths(namespace, pod string) (capabilities.Rows, error) {
	out, err := xrdRead(namespace, pod, "show pce lsp detail")
	if err != nil {
		return nil, err
	}
	return xrdPCEPathRows(out), nil
}
