package drivers

import (
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"kubendt/capabilities"
	"kubendt/types"
)

// An OpenWrt router is its own node by name, start and image, and the FRR
// router in what it is told to route.
func TestOpenWrtIsTheFRRRouterOnItsOwnSystem(t *testing.T) {
	d, frr := NewOpenWrtRouterDriver(), NewFRRRouterDriver()
	if d.Name() != "OpenWrtRouterDriver" || d.Type() != "router" {
		t.Errorf("it is %s, a %s", d.Name(), d.Type())
	}
	if got := d.StartupCommands(); !reflect.DeepEqual(got, []string{"/sbin/init"}) {
		t.Errorf("it starts with %q", got)
	}
	probe := d.ReadinessProbeCommands()
	if !strings.HasPrefix(probe.Command[2], "ubus call network.interface.loopback status >/dev/null 2>&1 && test -S /var/run/frr/zebra.vty") || probe.PeriodSeconds != frr.ReadinessProbeCommands().PeriodSeconds {
		t.Errorf("ready when %q", probe.Command)
	}
	if got := d.KnownImages(); len(got) != 1 || !strings.HasPrefix(got[0], "ghcr.io/emigcm98/kubendt-openwrt:") {
		t.Errorf("known images %q", got)
	}
	if !reflect.DeepEqual(d.OSPFSetRouterID("10.0.0.1"), frr.OSPFSetRouterID("10.0.0.1")) || !reflect.DeepEqual(d.VRRPRemoveGroup("eth1", 7), frr.VRRPRemoveGroup("eth1", 7)) {
		t.Error("it routes another way than the FRR router")
	}
	// The daemon behind a capability is checked as on the FRR router.
	_, hint, has := d.CapabilityPrecondition("OSPFCapable", types.ActionEntry{Type: "ospf_add_network"})
	if _, want, _ := frr.CapabilityPrecondition("OSPFCapable", types.ActionEntry{Type: "ospf_add_network"}); !has || hint != want {
		t.Errorf("precondition: %q", hint)
	}
	var _ capabilities.VRRPInspector = d
}

// The image is built for the driver: the OpenWrt version the driver knows is
// the one its Dockerfile pins, and every FRR daemon behind a capability is
// installed and enabled in it, or its actions would be refused on OpenWrt
// alone.
func TestOpenWrtImageFollowsTheDriver(t *testing.T) {
	raw, err := os.ReadFile("../../../deploy/custom_images/openwrt/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	dockerfile := string(raw)
	version := regexp.MustCompile(`(?m)^ARG OPENWRT_VERSION=(\S+)$`).FindStringSubmatch(dockerfile)
	if version == nil {
		t.Fatal("the Dockerfile pins no OpenWrt version")
	}
	if want := "ghcr.io/emigcm98/kubendt-openwrt:" + version[1]; NewOpenWrtRouterDriver().KnownImages()[0] != want {
		t.Errorf("the driver knows %s, the Dockerfile builds %s", NewOpenWrtRouterDriver().KnownImages()[0], want)
	}
	enabled := regexp.MustCompile(`sed -i 's/\^\\\(([a-z0-9\\|]+)\\\)=no/`).FindStringSubmatch(dockerfile)
	if enabled == nil {
		t.Fatal("the Dockerfile enables no FRR daemon")
	}
	on := map[string]bool{}
	for _, d := range strings.Split(enabled[1], `\|`) {
		on[d] = true
	}
	for _, d := range frrDaemons {
		if !on[d] {
			t.Errorf("%s is not enabled in the image", d)
		}
		if !strings.Contains(dockerfile, " frr-"+d+" ") {
			t.Errorf("frr-%s is not installed in the image", d)
		}
	}
}
