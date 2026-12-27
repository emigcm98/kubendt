package exos

import (
	"os"
	"regexp"
	"testing"
)

// The image gives the switch a port for each of the pod's link ends and for
// nothing else: its list takes the names the driver lets a link end carry,
// and none of what a kernel module puts in every pod of a worker.
func TestEXOSImageTakesLinkEndsAlone(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/custom_images/exos/entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?s)get_data_ifaces\(\) \{.*?grep -E '([^']+)'`).FindSubmatch(raw)
	if m == nil {
		t.Fatal("get_data_ifaces takes no list of names")
	}
	takes := regexp.MustCompile(string(m[1]))
	names := NewEXOSSwitchDriver().InterfaceNameConstraints().Pattern
	for _, name := range []string{"port1", "port2", "port12"} {
		if !names.MatchString(name) || !takes.MatchString(name) {
			t.Errorf("%s is a link end the image leaves out", name)
		}
	}
	for _, name := range []string{"eth0", "eth1", "port0", "port13", "lo", "gre0", "gretap0", "erspan0", "tunl0", "sit0", "ip6tnl0", "tap1"} {
		if takes.MatchString(name) {
			t.Errorf("the image would give the switch %s", name)
		}
	}
}

// The image hands the switch whole frames, which is all it forwards well: a
// port's NIC with no checksum or segmentation offload either way, and the
// guest told to merge nothing on receive before the pod says it is ready.
func TestEXOSImageHandsWholeFrames(t *testing.T) {
	raw, err := os.ReadFile("../../../../deploy/custom_images/exos/entrypoint.sh")
	if err != nil {
		t.Fatal(err)
	}
	script := string(raw)
	options := regexp.MustCompile(`NIC_WHOLE_FRAMES="(,[^"]+)"`).FindStringSubmatch(script)
	if options == nil {
		t.Fatal("the ports' NICs take no options")
	}
	for _, off := range []string{"csum", "guest_csum", "gso", "guest_tso4", "guest_tso6", "host_tso4", "host_tso6"} {
		if !regexp.MustCompile(`,` + off + `=off(,|$)`).MatchString(options[1]) {
			t.Errorf("a port's NIC keeps %s", off)
		}
	}
	if !regexp.MustCompile(`-device "\$\{NIC_MODEL\}\$\{NIC_WHOLE_FRAMES\},netdev=p`).MatchString(script) {
		t.Error("a port's NIC is not given the options")
	}
	if !regexp.MustCompile(`"-K", name, "gro", "off"`).MatchString(script) {
		t.Error("the guest is not told to merge nothing on receive")
	}
	ready := regexp.MustCompile(`(?s)if ! guest_whole_frames; then.*?continue\s+fi\s+touch "\$\{READY_FLAG\}"`)
	if !ready.MatchString(script) {
		t.Error("the pod is ready before the guest took the setting")
	}
}
