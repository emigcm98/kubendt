package linuxhost

import (
	"reflect"
	"testing"

	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
)

// A host lets go of a DHCP client and of its multicast receivers with their
// interface: when the link goes from a running pod, and ahead of the delete
// of a subinterface.
func TestHostReleasesItsDHCPClient(t *testing.T) {
	d := NewHostDriver()
	release := append(capabilities.DHCPClientBase{}.ReleaseInterface("eth1.10"), capabilities.MulticastReceiverBase{}.ReleaseReceivers("eth1.10")...)
	if r, ok := any(d).(drivers_meta.InterfaceReleaser); !ok || !reflect.DeepEqual(r.ReleaseInterface("eth1.10"), release) {
		t.Fatal("the host does not release an interface as its DHCP client and its receivers do")
	}
	want := append(capabilities.DHCPClientBase{}.ReleaseInterface("eth1.10"), []string{"ip", "link", "del", "eth1.10"})
	if got := d.RemoveVLANSubinterface("eth1", 10); !reflect.DeepEqual(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}
