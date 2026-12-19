package actions

import (
	"reflect"
	"testing"
)

func TestCheckKindAddressFamily(t *testing.T) {
	for _, ok := range []string{"4", "6"} {
		if err := checkKind(KindAddressFamily, reflect.ValueOf(ok)); err != nil {
			t.Errorf("family %q: %v", ok, err)
		}
	}
	for _, bad := range []string{"5", "ipv6", "v4"} {
		if err := checkKind(KindAddressFamily, reflect.ValueOf(bad)); err == nil {
			t.Errorf("family %q should be rejected", bad)
		}
	}
}

func TestCheckKindMAC(t *testing.T) {
	for _, ok := range []string{"02:00:00:00:01:01", "08-00-00-00-00-fe", "0800.0000.00fe"} {
		if err := checkKind(KindMAC, reflect.ValueOf(ok)); err != nil {
			t.Errorf("mac %q: %v", ok, err)
		}
	}
	for _, bad := range []string{"02:00:00:00:01", "02:00:00:00:01:01:00:00", "zz:00:00:00:01:01", "10.0.0.1"} {
		if err := checkKind(KindMAC, reflect.ValueOf(bad)); err == nil {
			t.Errorf("mac %q should be rejected", bad)
		}
	}
}

func TestCheckKindPrefixList(t *testing.T) {
	if err := checkKind(KindPrefixList, reflect.ValueOf([]string{"10.1.0.0/16", "0.0.0.0/0", "fd00:1::/32", "10.0.0.1/32"})); err != nil {
		t.Errorf("networks: %v", err)
	}
	for _, bad := range []string{"10.1.2.3/16", "10.1.0.0", "fd00:1::1/32", "ten"} {
		if err := checkKind(KindPrefixList, reflect.ValueOf([]string{"10.1.0.0/16", bad})); err == nil {
			t.Errorf("prefix %q should be rejected", bad)
		}
	}
}
