package types

import "testing"

func TestNodeIsGuest(t *testing.T) {
	if !(NodeSpec{Qemu: true}).IsGuest() || !(NodeSpec{GuestDataplane: true}).IsGuest() || (NodeSpec{}).IsGuest() {
		t.Error("a VM and a container with its own dataplane are guests, a plain node is not")
	}
}
