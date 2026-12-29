package helpers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kubendt/types"
)

func TestValidateContainerPath(t *testing.T) {
	ok := []string{"/etc/frr/ospfd.conf", "/dev/net/tun", "/a"}
	for _, p := range ok {
		if err := validateContainerPath("mount target", p); err != nil {
			t.Errorf("expected %q to be valid, got: %v", p, err)
		}
	}
	bad := []string{"", "etc/frr/x.conf", "../escape", "/etc/../../x"}
	for _, p := range bad {
		if err := validateContainerPath("mount target", p); err == nil {
			t.Errorf("expected %q to be rejected", p)
		}
	}
}

func TestValidateLinkIPs(t *testing.T) {
	good := []types.LinkSpec{
		{LocalIP: types.Addrs{"10.0.0.1/24"}, PeerIP: types.Addrs{"10.0.0.2/24"}},
		{LocalIP: nil, PeerIP: nil},           // L2-only link
		{LocalIP: types.Addrs{"192.168.1.5"}}, // bare IP allowed
		{LocalIP: types.Addrs{"fd00:1::1/64"}, PeerIP: types.Addrs{"fd00:1::2/64"}},
		{LocalIP: types.Addrs{"fd00:1::1"}, PeerIP: nil},
		{LocalIP: types.Addrs{"10.0.0.1/30", "fd00:1::1/64"}, PeerIP: types.Addrs{"10.0.0.2/30", "fd00:1::2/64"}}, // dual stack
		{LocalIP: types.Addrs{"10.0.0.1/24", "10.0.0.9/24"}, PeerIP: types.Addrs{"10.0.0.2/24"}},                  // two v4 on one end
		{LocalIP: types.Addrs{"10.0.0.1/30", "fd00:1::1/64"}, PeerIP: types.Addrs{"fd00:1::2/64"}},                // one shared family is enough
	}
	if err := ValidateLinkIPs(good); err != nil {
		t.Errorf("expected valid links to pass, got: %v", err)
	}

	bad := [][]types.LinkSpec{
		{{LocalIP: types.Addrs{"10.0.0.999/24"}}},
		{{PeerIP: types.Addrs{"not-an-ip"}}},
		{{LocalIP: types.Addrs{"10.0.0.1/33"}}},
		{{LocalIP: types.Addrs{"fd00:1::1/129"}}},
		{{LocalIP: types.Addrs{"10.0.0.1/24"}, PeerIP: types.Addrs{"fd00:1::2/64"}}},               // no shared family
		{{LocalIP: types.Addrs{"10.0.0.1/24", "10.0.0.5"}}},                                        // an extra needs a mask
		{{LocalIP: types.Addrs{"10.0.0.1/24", "10.0.0.1/24"}}},                                     // repeats on the end
		{{LocalIP: types.Addrs{"10.0.0.1/24"}, PeerIP: types.Addrs{"10.0.0.2/24", "10.0.0.1/24"}}}, // on both ends
		{{LocalIP: types.Addrs{"10.0.0.1/24", "bad"}}},
	}
	for _, links := range bad {
		if err := ValidateLinkIPs(links); err == nil {
			t.Errorf("expected %+v to be rejected", links)
		}
	}
}

func TestValidateNodeInputsEnvAndImage(t *testing.T) {
	// Missing image.
	if err := ValidateNodeInputs("ns", []types.NodeSpec{{Name: "n1", Type: "host"}}); err == nil {
		t.Error("expected missing image to be rejected")
	}
	// Bad env var name.
	err := ValidateNodeInputs("ns", []types.NodeSpec{{
		Name: "n1", Type: "host", Image: "img:latest",
		Env: map[string]string{"1BAD": "x"},
	}})
	if err == nil || !strings.Contains(err.Error(), "environment variable name") {
		t.Errorf("expected env var name rejection, got: %v", err)
	}
	// Valid node with good env, no mounts (avoids needing a cluster).
	if err := ValidateNodeInputs("ns", []types.NodeSpec{{
		Name: "n1", Type: "host", Image: "img:latest",
		Env: map[string]string{"MY_VAR": "1", "_ok2": "y"},
	}}); err != nil {
		t.Errorf("expected valid node to pass, got: %v", err)
	}
}

func TestValidateLinkEnds(t *testing.T) {
	nodes := []types.NodeSpec{{Name: "r1"}, {Name: "sw", Replicas: 2}, {Name: "edge-1"}}
	link := func(node, peer string) []types.LinkSpec {
		return []types.LinkSpec{{Node: node, PeerNode: peer}}
	}
	good := [][]types.LinkSpec{
		link("r1", "sw-0"),
		link("r1-0", "sw-1"),
		link("sw", "external"), // a node's bare name is its first pod
		link("edge-1", "edge-1-0"),
	}
	for _, links := range good {
		if err := ValidateLinkEnds(links, nodes); err != nil {
			t.Errorf("%+v was refused: %v", links[0], err)
		}
	}
	bad := map[string][]types.LinkSpec{
		"node 'ghost' does not exist":        link("r1", "ghost"),
		"node 'ghost-0' does not exist":      link("ghost-0", "r1"),
		"'sw-2' is out of replicas range (2": link("r1", "sw-2"),
		"'r1-1' is out of replicas range (1": link("r1-1", "sw-0"),
		"'node' and 'peerNode' are required": link("r1", " "),
	}
	for want, links := range bad {
		if err := ValidateLinkEnds(links, nodes); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%+v: got %v, want an error with %q", links[0], err, want)
		}
	}
}

// Every example's topology names nodes it has at both ends of its links.
func TestExamplesNameTheirLinkEnds(t *testing.T) {
	files, err := filepath.Glob("../../deploy/examples/*/topology*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no example topologies found: %v", err)
	}
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var topology types.DeployRequest
		if err := json.Unmarshal(raw, &topology); err != nil {
			t.Errorf("%s: %v", f, err)
			continue
		}
		if err := ValidateLinkEnds(topology.Links, topology.Nodes); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

func TestNodeNames(t *testing.T) {
	long := strings.Repeat("a", 61)
	for name, ok := range map[string]bool{
		"r1": true, "5gc": true, "inet-router": true, long: true,
		"Router1": false, "r_1": false, "r.1": false, "r 1": false, "-r": false, "r-": false, "external": false, long + "a": false,
	} {
		err := ValidateNodeInputs("ns", []types.NodeSpec{{Name: name, Type: "host", Image: "alpine:3.24.2"}})
		if (err == nil) != ok {
			t.Errorf("%q: got %v, want accepted=%v", name, err, ok)
		}
	}
	// The last replica is the longest name.
	if err := ValidateNodeInputs("ns", []types.NodeSpec{{Name: long, Type: "host", Image: "alpine:3.24.2", Replicas: 11}}); err == nil {
		t.Error("a replica over 63 characters was accepted")
	}
}
