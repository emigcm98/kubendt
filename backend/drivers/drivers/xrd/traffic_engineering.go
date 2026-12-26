package xrd

import (
	"fmt"
	"strconv"
	"strings"

	"kubendt/capabilities"
	"kubendt/types"
)

var _ capabilities.TrafficEngineeringCapable = (*XRDRouterDriver)(nil)

// The router tells its links under the process's IPv4 family, at the levels
// the process runs, which the configuration tells. A link's second metric
// is segment routing's, a line of its own outside IS-IS.
const (
	xrdTE   = xrdISIS + " address-family ipv4 unicast mpls traffic-eng"
	xrdSRTE = "segment-routing traffic-eng"
)

func xrdTELines(level, routerID string) []string {
	return []string{xrdTE + " " + level, xrdTE + " router-id " + routerID}
}

// Planned without the node, the process runs both levels.
func (XRDRouterDriver) ISISSetTrafficEngineering(routerID string) [][]string {
	return xrdRows(xrdTELines("level-1-2", routerID)...)
}

func (XRDRouterDriver) ISISRemoveTrafficEngineering() [][]string {
	return xrdRows("no "+xrdTE+" router-id", "no "+xrdTE+" level-1-2")
}

func (XRDRouterDriver) TESetLinkMetric(iface string, metric int) [][]string {
	return xrdRows(xrdSRTE + " interface " + xrdIface(iface) + " metric " + strconv.Itoa(metric))
}

func (XRDRouterDriver) TERemoveLinkMetric(iface string) [][]string {
	return xrdRows("no " + xrdSRTE + " interface " + xrdIface(iface))
}

func xrdTEReads(a types.ActionEntry) bool {
	return a.Type == "isis_set_traffic_engineering" || a.Type == "isis_remove_traffic_engineering"
}

// isisRuns is whether the router holds the process, which a line under it
// would otherwise make.
func (c xrdConfig) isisRuns() bool {
	return len(c.under(xrdISIS+" net")) > 0
}

func xrdNoISIS(a types.ActionEntry) error {
	return fmt.Errorf("%s: IS-IS is not running on the router, isis_set_router starts it", a.Type)
}

func xrdTEFromConfig(cfg xrdConfig, a types.ActionEntry) ([][]string, error) {
	if a.Type == "isis_remove_traffic_engineering" {
		var lines []string
		for _, held := range cfg.under(xrdTE) {
			lines = append(lines, "no "+xrdTE+" "+strings.Fields(held)[0])
		}
		// The links' second metrics go with it.
		for _, held := range cfg.under(xrdSRTE + " interface") {
			if f := strings.Fields(held); len(f) == 1 {
				lines = append(lines, "no "+xrdSRTE+" interface "+f[0])
			}
		}
		return xrdRowsOrNone(lines), nil
	}
	if !cfg.isisRuns() {
		return nil, xrdNoISIS(a)
	}
	// The process's own word for its levels, both when it has none.
	level := "level-1-2"
	if held := cfg.under(xrdISIS + " is-type"); len(held) > 0 {
		level = held[0]
	}
	return xrdRows(xrdTELines(level, a.RouterID)...), nil
}
