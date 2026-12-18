package drivers_meta

import "testing"

type vm struct{}

func (vm) Runtime() string { return RuntimeQEMU }

type containerGuest struct{}

func (containerGuest) GuestDataplane() bool { return true }

type notAGuest struct{}

func (notAGuest) GuestDataplane() bool { return false }
func (notAGuest) Runtime() string      { return RuntimeNative }

type liveGuest struct{ containerGuest }

func (liveGuest) TakesLinksLive() bool { return true }

// A VM is a guest by its runtime, a container by saying so, and only the
// first is a VM.
func TestIsGuest(t *testing.T) {
	for name, c := range map[string]struct {
		driver    any
		guest, vm bool
	}{
		"a VM":                     {vm{}, true, true},
		"a container with its own": {containerGuest{}, true, false},
		"one that says it has not": {notAGuest{}, false, false},
		"a plain driver":           {struct{}{}, false, false},
	} {
		if IsGuest(c.driver) != c.guest || IsGuestVM(c.driver) != c.vm {
			t.Errorf("%s: guest %v, VM %v", name, IsGuest(c.driver), IsGuestVM(c.driver))
		}
	}
}

// A guest binds its interfaces when it starts unless its driver says it
// takes them live.
func TestTakesLinksLive(t *testing.T) {
	for name, c := range map[string]struct {
		driver any
		want   bool
	}{
		"a plain container":        {struct{}{}, true},
		"a VM":                     {vm{}, false},
		"a container with its own": {containerGuest{}, false},
		"a guest that says it can": {liveGuest{}, true},
	} {
		if got := TakesLinksLive(c.driver); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
