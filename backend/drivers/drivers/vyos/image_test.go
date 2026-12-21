package vyos

import (
	"os"
	"regexp"
	"testing"
)

// The image gives the guest a NIC for each of the pod's link ends and for
// nothing else: its list takes the names the driver lets a link end carry,
// and none of what a kernel module puts in every pod of a worker, which
// QEMU would be handed as NICs and refuse.
func TestVyOSImageTakesLinkEndsAlone(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/custom_images/qemu/vyos-router/entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)get_data_ifaces\(\) \{.*?grep -E '([^']+)'`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("get_data_ifaces takes no list of names")
	}
	takes := regexp.MustCompile(string(m[1]))
	names := NewVyOSRouterDriver().InterfaceNameConstraints().Pattern
	for _, name := range []string{"eth1", "eth2", "eth10", "eth42"} {
		if !names.MatchString(name) || !takes.MatchString(name) {
			t.Errorf("%s is a link end the image leaves out", name)
		}
	}
	for _, name := range []string{"eth0", "lo", "gre0", "gretap0", "erspan0", "tunl0", "sit0", "ip6tnl0", "pimreg", "tap1", "dum0", "vxlan10", "br0"} {
		if takes.MatchString(name) {
			t.Errorf("the image would give the guest %s", name)
		}
	}
}
