package helpers

import (
	"errors"
	"fmt"
	"strings"

	"kubendt/applog"
	"kubendt/types"
)

// CheckTopology runs the checks a topology passes whatever the namespace it is
// for has deployed, and fills in what it leaves out: each node's type, driver,
// replicas and grace period. The warnings are its drivers'.
func CheckTopology(namespace string, topology *types.DeployRequest) ([]types.Warning, error) {
	refuse := func(err error) ([]types.Warning, error) {
		applog.Infof("Topology for '%s' refused: %v", namespace, err)
		return nil, fmt.Errorf("VALIDATION:%w", err)
	}
	nodes, links := topology.Nodes, topology.Links
	if len(nodes) < 1 {
		return refuse(errors.New("'nodes' must have at least 1 entry"))
	}
	if topology.Layout != nil {
		if err := ValidateLayout(topology.Layout); err != nil {
			return refuse(fmt.Errorf("layout: %w", err))
		}
	}

	// Two nodes sharing a name would both make the same Topology and
	// StatefulSet, and fail later with a confusing "AlreadyExists".
	seen := make(map[string]struct{}, len(nodes))
	for i := range nodes {
		name := nodes[i].Name
		if strings.TrimSpace(name) == "" {
			return refuse(fmt.Errorf("nodes[%d]: name is required", i))
		}
		if _, dup := seen[name]; dup {
			return refuse(fmt.Errorf("nodes[%d]: duplicate node name '%s' in payload", i, name))
		}
		seen[name] = struct{}{}
		if err := FillNodeType(&nodes[i]); err != nil {
			return refuse(err)
		}
	}

	for i, link := range links {
		if link.Node == externalNodeName && link.PeerNode == externalNodeName {
			return refuse(fmt.Errorf("link[%d]: both 'node' and 'peerNode' cannot be 'external'; at least one must be a real pod", i))
		}
		if err := ValidateLinkName(link.Name, i); err != nil {
			return refuse(err)
		}
	}
	if err := ValidateLinkEnds(links, nodes); err != nil {
		return refuse(err)
	}

	warnings, err := ResolveDriversForNodes(nodes)
	if err != nil {
		return refuse(err)
	}
	// The names a driver takes, then the labels and the interfaces against
	// the topology itself: one label per host interface, one link per pod's.
	if err := ValidateLinkInterfaceNamesForDrivers(links, nodes); err != nil {
		return refuse(err)
	}
	if err := checkExternalLabels(nil, links); err != nil {
		return refuse(err)
	}
	if err := checkInterfaceConflicts(links, nodes, map[string]map[string]struct{}{}); err != nil {
		return refuse(err)
	}

	// The platform MTU is a cluster setting, an unusable one is nobody's
	// request to blame.
	if _, _, err := PlatformLinkMTU(); err != nil {
		return nil, err
	}

	if err := ValidateNodeInputs(namespace, nodes); err != nil {
		return refuse(err)
	}
	if err := ValidateLinkIPs(links); err != nil {
		return refuse(err)
	}
	if err := ValidateLinkAttributes(links); err != nil {
		return refuse(err)
	}

	for i := range nodes {
		n := &nodes[i]
		switch {
		case n.Replicas == 0:
			n.Replicas = 1
		case n.Replicas < 0:
			return refuse(fmt.Errorf("node '%s' has invalid replicas count (%d), must be >= 1", n.Name, n.Replicas))
		case n.Replicas > types.MaxReplicas:
			applog.Warnf("Node '%s': replicas %d exceed maximum (%d). Forcing to %d.", n.Name, n.Replicas, types.MaxReplicas, types.MaxReplicas)
			n.Replicas = types.MaxReplicas
		}
		if err := NormalizeTerminationGracePeriod(n); err != nil {
			return refuse(err)
		}
		if n.Expose, err = NormalizeExpose(n.Expose); err != nil {
			return refuse(fmt.Errorf("node '%s': %w", n.Name, err))
		}
	}
	// A bad nodeName or selector would otherwise leave pods Pending until the
	// readiness wait times out.
	if err := ValidateNodePlacement(nodes); err != nil {
		return refuse(err)
	}
	return warnings, nil
}
