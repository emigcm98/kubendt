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

	got := endDaemonStatus(byName, "a-0", "b-0", 1)
	if got.state != "up" || got.reason != "" || got.shaping == nil || got.shaping.Delay != "30ms" || !got.shaping.Applied || got.shaping.Limit != nil {
		t.Errorf("a-0: %+v %+v", got, got.shaping)
	}
	got = endDaemonStatus(byName, "b-0", "a-0", 1)
	if got.state != "down" || !strings.Contains(got.reason, "jitter") || got.shaping == nil || got.shaping.Delay != "10ms" || got.shaping.Limit == nil || *got.shaping.Limit != 2000 {
		t.Errorf("b-0: %+v %+v", got, got.shaping)
	}

	// A link that failed says why on its own row, and the stock Meshnet nothing.
	byName["a-0"] = shapedEnd("a-0", "b-0", nil, nil, "failed", "no netns")
	if got := endDaemonStatus(byName, "a-0", "b-0", 1); got.state != "failed" || got.reason != "no netns" || got.shaping == nil {
		t.Errorf("failed: %+v", got)
	}
	stock := map[string]*unstructured.Unstructured{"a-0": shapedEnd("a-0", "b-0", nil, nil, "", ""), "b-0": shapedEnd("b-0", "a-0", nil, nil, "", "")}
	if got := endDaemonStatus(stock, "a-0", "b-0", 1); got.state != "" || got.reason != "" || got.shaping != nil || got.lineRate != "" {
		t.Errorf("stock: %+v", got)
	}
}

// The speed of a link's kind is carried like a shaping, on the other end's
// row, and a row's error may hold what it could not apply of both, each the
// sender's own and never the row's own wiring error.
func TestEndDaemonStatusLineRate(t *testing.T) {
	a := shapedEnd("a-0", "b-0", nil, nil, "up", "")
	b := shapedEnd("b-0", "a-0", nil, nil, "up", "shaping from a-0: a jitter needs a delay; line rate from a-0: \"1bit\" is too low a rate")
	rows, _, _ := unstructured.NestedSlice(b.Object, "status", "links")
	rows[0].(map[string]interface{})["peer_line_rate"] = "1544kbit"
	_ = unstructured.SetNestedSlice(b.Object, rows, "status", "links")
	byName := map[string]*unstructured.Unstructured{"a-0": a, "b-0": b}

	got := endDaemonStatus(byName, "a-0", "b-0", 1)
	if got.lineRate != "1544kbit" || !strings.Contains(got.reason, "jitter") || !strings.Contains(got.reason, "too low") {
		t.Errorf("a-0: %+v", got)
	}
	if got := endDaemonStatus(byName, "b-0", "a-0", 1); got.reason != "" || got.lineRate != "" {
		t.Errorf("b-0 takes its peer's report as its own: %+v", got)
	}
}

func TestRowErrorParts(t *testing.T) {
	both := "shaping from a-0: x\ny; line rate from a-0: z"
	if got := rowErrorPart(both, lineRateErrorPrefix+"a-0:"); got != "line rate from a-0: z" {
		t.Errorf("line rate part: %q", got)
	}
	if got := rowErrorPart(both, shapingErrorPrefix+"a-0:"); got != "shaping from a-0: x\ny" {
		t.Errorf("shaping part: %q", got)
	}
	if got := rowWiringError(both); got != "" {
		t.Errorf("a peer's parts read as wiring: %q", got)
	}
	if got := rowWiringError("the interface is not in the pod"); got != "the interface is not in the pod" {
		t.Errorf("wiring: %q", got)
	}
}
