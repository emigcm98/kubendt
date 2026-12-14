package helpers

import "testing"

// A router's mark of a way out is for the interface that leaves the lab: the
// pod's own, or an external uplink. Masquerading toward another node of the
// lab is not one.
func TestExitInterface(t *testing.T) {
	uplink := map[string]bool{"eth4": true}
	for name, c := range map[string]struct {
		masqueraded []string
		uplinks     map[string]bool
		want        string
	}{
		"the pod's own interface":                 {[]string{"eth0"}, nil, "eth0"},
		"a home router toward its provider":       {[]string{"eth1"}, nil, ""},
		"both, the inner one listed first":        {[]string{"eth1", "eth0"}, nil, "eth0"},
		"an external uplink":                      {[]string{"eth4"}, uplink, "eth4"},
		"an inner link beside an external uplink": {[]string{"eth2", "eth4"}, uplink, "eth4"},
		"a link of that name that is no uplink":   {[]string{"eth4"}, nil, ""},
		"no NAT at all":                           {nil, uplink, ""},
	} {
		if got := exitInterface(c.masqueraded, c.uplinks); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}
