package capabilities

import "kubendt/types"

// Keys of the state the actions declare, shared by both sides of a pair so
// a set and its undo meet in the history.

func keyIface(a types.ActionEntry) string { return a.Iface }

func keyAddress(a types.ActionEntry) string { return a.Iface + " " + a.CIDR }

// A default route is one per family: the one set names the family through
// its gateway, the one removed through its family param, 4 when absent.
func keyDefaultRouteSet(a types.ActionEntry) string {
	if IsIPv6(a.Gateway) {
		return "6"
	}
	return "4"
}

func keyDefaultRouteFamily(a types.ActionEntry) string {
	if a.Family == "6" {
		return "6"
	}
	return "4"
}

func keyStaticRoute(a types.ActionEntry) string { return a.DstCIDR + " " + a.Gateway + " " + a.Device }

func keyDstCIDR(a types.ActionEntry) string { return a.DstCIDR }

func keyStaticNeighbor(a types.ActionEntry) string { return a.Iface + " " + a.Neighbor }

func keyNameserver(a types.ActionEntry) string { return a.DNSServer }

func keySearch(a types.ActionEntry) string { return a.DNSDomain }

func keyBridge(a types.ActionEntry) string { return a.Bridge }

func keyBridgeMember(a types.ActionEntry) string { return a.Iface + " " + a.Bridge }

func keyPortForward(a types.ActionEntry) string {
	family := "4"
	if IsIPv6(a.InternalIP) {
		family = "6"
	}
	return a.Iface + " " + a.Protocol + " " + itoa(a.ExternalPort) + " " + family
}

func keyNetworkArea(a types.ActionEntry) string { return a.CIDR + " " + a.OSPFArea }

func keyArea(a types.ActionEntry) string { return a.OSPFArea }

func keyCIDR(a types.ActionEntry) string { return a.CIDR }

func keyFamily(a types.ActionEntry) string { return keyDefaultRouteFamily(a) }

func keyIfaceFamily(a types.ActionEntry) string { return a.Iface + " " + keyFamily(a) }

func keyRedistributeFamily(a types.ActionEntry) string { return a.Redistribute + " " + keyFamily(a) }

func keyRedistribute(a types.ActionEntry) string { return a.Redistribute }

func keyNeighbor(a types.ActionEntry) string { return a.Neighbor }

func keyRedistributeFamilyLevel(a types.ActionEntry) string {
	return keyRedistributeFamily(a) + " " + isisRedistributeLevel(a)
}

func keyFamilyLevel(a types.ActionEntry) string { return keyFamily(a) + " " + isisRedistributeLevel(a) }

func keyLevel(a types.ActionEntry) string { return isisRedistributeLevel(a) }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
