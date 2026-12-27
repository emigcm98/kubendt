package xrd

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const imageDir = "../../../../deploy/custom_images/xrd/"

func imageFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(imageDir + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// The driver knows the image its folder builds, by the XRd release and the
// revision the Dockerfile carries: one never changes without the other.
func TestXRdKnowsTheImageItsFolderBuilds(t *testing.T) {
	dockerfile := imageFile(t, "Dockerfile")
	version := regexp.MustCompile(`(?m)^ARG XRD_VERSION=(\S+)$`).FindStringSubmatch(dockerfile)
	revision := regexp.MustCompile(`(?m)^LABEL org\.kubendt\.revision="(\d+)"$`).FindStringSubmatch(dockerfile)
	if version == nil || revision == nil {
		t.Fatal("the Dockerfile names no XRd version or no revision")
	}
	want := "localhost/xrd-router:" + version[1] + "-" + revision[1]
	if got := NewXRDRouterDriver().KnownImages(); len(got) != 1 || got[0] != want {
		t.Errorf("the driver knows %v, the folder builds %s", got, want)
	}
	if !strings.Contains(imageFile(t, "build.sh"), `tag="localhost/xrd-router:$version-$revision"`) {
		t.Error("build.sh tags the image some other way")
	}
	ready := NewXRDRouterDriver().ReadinessProbeCommands().Command[0]
	if !strings.Contains(dockerfile, "ready.sh "+ready+"\n") {
		t.Errorf("the Dockerfile puts no readiness check at %s", ready)
	}
	cli := NewXRDRouterDriver().Shells()[0].Command[0]
	if !strings.Contains(dockerfile, "cli.sh "+cli+"\n") {
		t.Errorf("the Dockerfile puts no CLI session at %s", cli)
	}
}

// On the stock Meshnet the backend asks a guest to take a link's interface
// again after a neighbour's restart, at this path. The script leaves it as
// the entrypoint does.
func TestXRdImageRewiresALinkMadeAnew(t *testing.T) {
	if !strings.Contains(imageFile(t, "Dockerfile"), "rewire.sh /usr/local/bin/kubendt-rewire-tc\n") {
		t.Error("the Dockerfile puts no rewire script where the backend runs it")
	}
	rewire, entrypoint := imageFile(t, "rewire.sh"), imageFile(t, "entrypoint.sh")
	for _, want := range []string{
		`OFFLOADS="tso off gso off gro off tx off rx off sg off"`,
		"e=" + xrdLinkPrefix + "$n",
		`ip addr flush dev "$e" scope global`,
		`ip link set dev "$e" master "xb-$n"`,
	} {
		if !strings.Contains(rewire, want) {
			t.Errorf("the rewire script lacks %q", want)
		}
	}
	offloads := regexp.MustCompile(`(?m)^OFFLOADS=.*$`)
	if offloads.FindString(rewire) != offloads.FindString(entrypoint) {
		t.Error("the rewire script and the entrypoint turn off different offloads")
	}
}

// The entrypoint gives the router the interfaces the driver lets a link end
// be named, each under the name the driver then configures, and each read
// through a pair of its own so the kernel sends its frames on whole.
func TestXRdImageNamesInterfacesAsTheDriver(t *testing.T) {
	entrypoint := imageFile(t, "entrypoint.sh")
	for _, want := range []string{
		"/sys/class/net/" + xrdLinkPrefix + "*",
		"linux:xr-$n,xr_name=Gi0/0/0/$n,chksum",
		`ip link add "xk-$n" type veth peer name "xr-$n"`,
		`ip link set dev "$d" master "xb-$n"`,
		`OFFLOADS="tso off gso off gro off tx off rx off sg off"`,
		"interface " + xrdRouterPrefix + "$n",
		`export XR_INTERFACES="$xr"`,
		"linux:eth0,xr_name=Mg0/RP0/CPU0/0,chksum",
		"interface " + xrdMgmt,
	} {
		if !strings.Contains(entrypoint, want) {
			t.Errorf("the entrypoint lacks %q", want)
		}
	}
	if !strings.HasSuffix(strings.TrimSpace(entrypoint), "exec /usr/sbin/init") {
		t.Error("Cisco's init has to be the last thing, and the pod's first process")
	}
	if !strings.Contains(imageFile(t, "ready.sh"), "/sys/class/net/"+xrdLinkPrefix+"*") {
		t.Error("the readiness check counts other interfaces than the entrypoint gives")
	}
}
