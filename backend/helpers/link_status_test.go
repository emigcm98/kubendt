package helpers

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

func TestLinkRealization(t *testing.T) {
	cases := []struct {
		name, a, b string
		external   bool
		want       string
	}{
		{"same worker", "w1", "w1", false, LinkRealizationVeth},
		{"different workers", "w1", "w2", false, LinkRealizationVxlan},
		{"host uplink", "w1", "", true, LinkRealizationExternal},
		{"peer not scheduled", "w1", "", false, LinkRealizationPending},
		{"neither scheduled", "", "", false, LinkRealizationPending},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := linkRealization(tc.a, tc.b, tc.external); got != tc.want {
				t.Fatalf("got %s, want %s", got, tc.want)
			}
		})
	}
}

// What an end sends is on the other end's row, and so is the reason the
// daemon could not apply it. Its state is on its own.
func TestEndDaemonStatus(t *testing.T) {
	d30 := map[string]interface{}{"qdisc": "netem", "delay": "30ms"}
	d10 := map[string]interface{}{"qdisc": "netem", "delay": "10ms", "limit": float64(2000)}
	a := shapedEnd("a-0", "b-0", d30, d10, "up", "shaping from b-0: a jitter needs a delay")
	b := shapedEnd("b-0", "a-0", d10, d30, "down", "")
	byName := map[string]*unstructured.Unstructured{"a-0": a, "b-0": b}

	state, reason, shaping := endDaemonStatus(byName, "a-0", "b-0", 1)
	if state != "up" || reason != "" || shaping == nil || shaping.Delay != "30ms" || !shaping.Applied || shaping.Limit != nil {
		t.Errorf("a-0: %q %q %+v", state, reason, shaping)
	}
	state, reason, shaping = endDaemonStatus(byName, "b-0", "a-0", 1)
	if state != "down" || !strings.Contains(reason, "jitter") || shaping == nil || shaping.Delay != "10ms" || shaping.Limit == nil || *shaping.Limit != 2000 {
		t.Errorf("b-0: %q %q %+v", state, reason, shaping)
	}

	// A link that failed says why on its own row, and the stock Meshnet nothing.
	byName["a-0"] = shapedEnd("a-0", "b-0", nil, nil, "failed", "no netns")
	if state, reason, shaping := endDaemonStatus(byName, "a-0", "b-0", 1); state != "failed" || reason != "no netns" || shaping == nil {
		t.Errorf("failed: %q %q %+v", state, reason, shaping)
	}
	stock := map[string]*unstructured.Unstructured{"a-0": shapedEnd("a-0", "b-0", nil, nil, "", ""), "b-0": shapedEnd("b-0", "a-0", nil, nil, "", "")}
	if state, reason, shaping := endDaemonStatus(stock, "a-0", "b-0", 1); state != "" || reason != "" || shaping != nil {
		t.Errorf("stock: %q %q %+v", state, reason, shaping)
	}
}
