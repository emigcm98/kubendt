package drivers

import (
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strings"

	"kubendt/capabilities"
	drivers_meta "kubendt/drivers/meta"
	"kubendt/executor"
)

type XRDRouterDriver struct {
	drivers_meta.Meta
	executor.ExecutorMeta
	capabilities.L2Base
}

// XRd maps its interfaces when it starts.
func (XRDRouterDriver) TakesLinksLive() bool { return false }

func NewXRDRouterDriver() *XRDRouterDriver {
	return &XRDRouterDriver{
		Meta: drivers_meta.NewMeta("XRDRouterDriver", "router"),
		// Actions are configure blocks applied through xr_apply, xr_cli only
		// speaks op-mode and the reads pick it on their own.
		ExecutorMeta: executor.NewExecutorMeta(executor.XRApplyExecutorName),
	}
}

var _ capabilities.L2Capable = (*XRDRouterDriver)(nil)
var _ capabilities.L3Capable = (*XRDRouterDriver)(nil)
var _ drivers_meta.EffectiveInterfaceInspector = (*XRDRouterDriver)(nil)
var _ drivers_meta.PodBoundPlanner = (*XRDRouterDriver)(nil)
var _ drivers_meta.EffectiveSingleInterfaceInspector = (*XRDRouterDriver)(nil)
var _ drivers_meta.EffectiveInterfaceStateInspector = (*XRDRouterDriver)(nil)
var _ drivers_meta.GuestInterfaceMapper = (*XRDRouterDriver)(nil)
var _ drivers_meta.ReadinessProbeProvider = (*XRDRouterDriver)(nil)
var _ drivers_meta.DeviceProvider = (*XRDRouterDriver)(nil)

// ReadinessProbeCommands gates pod readiness on Loopback0 being up, that
// only happens once XR has applied the generated startup-config.
//
// Timings: tight Period=5s catches the ready flip quickly; Timeout=15s
// because xr_cli can take >8s while startup-config is processing (8s was
// counting busy-but-alive XR as failed, ~18s wasted per false negative);
// envelope ≈ 170s, matching the VyOS probe.
func (XRDRouterDriver) ReadinessProbeCommands() drivers_meta.ReadinessProbeSpec {
	return drivers_meta.ReadinessProbeSpec{
		Command: []string{"sh", "-c",
			`/pkg/bin/xr_cli "show interfaces Loopback0" 2>&1 | grep -q "Loopback0 is up, line protocol is up"`,
		},
		InitialDelaySeconds: 20,
		PeriodSeconds:       5,
		TimeoutSeconds:      15,
		FailureThreshold:    30,
	}
}

// ─── L2 ──────────────────────────────────────────────────────────────────────

// LinkUp/LinkDown define the native IOS-XR payloads for interface state changes.
func (XRDRouterDriver) LinkUp(iface string) [][]string {
	return [][]string{{"interface " + iface, "no shutdown"}}
}

func (XRDRouterDriver) LinkDown(iface string) [][]string {
	return [][]string{{"interface " + iface, "shutdown"}}
}

func (XRDRouterDriver) SetMAC(iface, mac string) [][]string {
	return [][]string{{"interface " + iface, " mac-address " + xrMAC(mac)}}
}

// xrMAC writes a MAC the IOS XR way, three groups of four hex digits.
func xrMAC(mac string) string {
	hex := strings.ToLower(strings.NewReplacer(":", "", "-", "", ".", "").Replace(mac))
	if len(hex) != 12 {
		return mac
	}
	return hex[0:4] + "." + hex[4:8] + "." + hex[8:12]
}

// ─── L3 ──────────────────────────────────────────────────────────────────────
//
// IOS-XR does not accept CIDR in "ipv4 address", it requires IP + dotted-decimal mask.
// L3Capable methods delegate to internal helpers after the conversion.

func (d XRDRouterDriver) SetIP(iface, cidr string) [][]string {
	ip, mask, err := xrCIDRToIPMask(cidr)
	if err != nil {
		return nil
	}
	return [][]string{{"interface " + iface, " ipv4 address " + ip + " " + mask}}
}

func (d XRDRouterDriver) ReplaceIP(iface, cidr string) [][]string {
	// IOS-XR replaces the address when "ipv4 address" is applied again.
	return d.SetIP(iface, cidr)
}

func (d XRDRouterDriver) RemoveIP(iface, cidr string) [][]string {
	return [][]string{{"interface " + iface, " no ipv4 address"}}
}

func (XRDRouterDriver) SetDefaultRoute(gateway string) [][]string {
	return [][]string{{"router static", "address-family ipv4 unicast", " 0.0.0.0/0 " + gateway, "!"}}
}

func (XRDRouterDriver) RemoveDefaultRoute() [][]string {
	return [][]string{{"router static", "address-family ipv4 unicast", " no 0.0.0.0/0", "!"}}
}

func xrStaticRoute(dstCIDR, hop string, distance int) [][]string {
	line := " " + dstCIDR + " " + hop
	if distance > 0 {
		line += fmt.Sprintf(" %d", distance)
	}
	return [][]string{{"router static", "address-family ipv4 unicast", line, "!"}}
}

func (XRDRouterDriver) AddStaticRoute(dstCIDR, via, dev string, distance int) [][]string {
	return xrStaticRoute(dstCIDR, via, distance)
}

func (XRDRouterDriver) AddBlackholeRoute(dstCIDR string, distance int) [][]string {
	return xrStaticRoute(dstCIDR, "Null0", distance)
}

func (XRDRouterDriver) RemoveBlackholeRoute(dstCIDR string) [][]string {
	return [][]string{{"router static", "address-family ipv4 unicast", " no " + dstCIDR + " Null0", "!"}}
}

func (XRDRouterDriver) RemoveStaticRoute(dstCIDR, via, dev string) [][]string {
	return [][]string{{"router static", "address-family ipv4 unicast", " no " + dstCIDR, "!"}}
}

// IOS XR keys a static ARP entry by address, not by interface.
func (XRDRouterDriver) AddStaticNeighbor(iface, address, mac string) [][]string {
	return [][]string{{"arp " + address + " " + xrMAC(mac) + " arpa"}}
}

func (XRDRouterDriver) RemoveStaticNeighbor(iface, address string) [][]string {
	return [][]string{{"no arp " + address}}
}

func (XRDRouterDriver) AddDNSNameserver(server string) [][]string {
	return [][]string{{"domain name-server " + server}}
}

func (XRDRouterDriver) RemoveDNSNameserver(server string) [][]string {
	return [][]string{{"no domain name-server " + server}}
}

func (XRDRouterDriver) AddDNSSearch(domain string) [][]string {
	return [][]string{{"domain list " + domain}}
}

func (XRDRouterDriver) RemoveDNSSearch(domain string) [][]string {
	return [][]string{{"no domain list " + domain}}
}

func (XRDRouterDriver) SetDNS(servers, search []string) [][]string {
	var cmds [][]string
	for _, s := range servers {
		cmds = append(cmds, []string{"domain name-server " + s})
	}
	for _, d := range search {
		cmds = append(cmds, []string{"domain list " + d})
	}
	return cmds
}

func (XRDRouterDriver) ClearDNS() [][]string {
	return [][]string{{"no domain name-server"}, {"no domain list"}}
}

// GuestInterface maps a pod interface to the XR name the entrypoint recorded
// at boot (eth1 to GigabitEthernet0/0/0/0), so actions address the guest.
func (d *XRDRouterDriver) GuestInterface(namespace, podName, podInterface string) (string, error) {
	ifaceMap, err := d.readIfaceMap(namespace, podName)
	if err != nil {
		return "", err
	}
	g, ok := ifaceMap[podInterface]
	if !ok {
		return "", fmt.Errorf("interface %q not found in iface-map for pod %s/%s", podInterface, namespace, podName)
	}
	return g, nil
}

// PlansFromPod: the XR interface names come from the pod's map, so no
// action resolves without one.
func (*XRDRouterDriver) PlansFromPod() bool { return true }

// xrCIDRToIPMask convierte "10.0.0.1/24" a ("10.0.0.1", "255.255.255.0", nil).
// IOS-XR does not accept CIDR notation in interface commands.
func xrCIDRToIPMask(cidr string) (ip, mask string, err error) {
	parts := strings.SplitN(cidr, "/", 2)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("invalid CIDR %q: expected IP/prefix", cidr)
	}
	ip = parts[0]
	_, ipNet, err := net.ParseCIDR(cidr)
	if err != nil {
		return "", "", fmt.Errorf("parsing CIDR %q: %w", cidr, err)
	}
	m := ipNet.Mask
	mask = fmt.Sprintf("%d.%d.%d.%d", m[0], m[1], m[2], m[3])
	return
}

// xrdIfaceMapPath is the file written by the entrypoint at boot,
// mapping pod interface names to XR guest interface names.
// when XRd init starts and manages its namespaces.
const xrdIfaceMapPath = "/var/lib/xrd/iface-map.json"

// GetEffectiveInterfaces implements drivers_meta.EffectiveInterfaceInspector.
// It reads the interface map written by the XRD entrypoint at boot,
// then queries XR once and parses all GigabitEthernet interfaces in bulk.
// This method is read-only and never persists anything.
func (d *XRDRouterDriver) GetEffectiveInterfaces(namespace, podName string) ([]map[string]string, error) {
	ifaceMap, err := d.readIfaceMap(namespace, podName)
	if err != nil {
		return nil, err
	}

	xrExec, err := executor.Get(executor.XRCLIExecutorName)
	if err != nil {
		return nil, fmt.Errorf("xr_cli executor not found: %w", err)
	}

	bulkOut, bulkErr := xrExec.ExecCommandAndGet(podName, namespace,
		executor.NewLineCommand("show interfaces GigabitEthernet*"))
	bulkByGuest := map[string]map[string]string{}
	if bulkErr == nil {
		bulkByGuest = parseXRBulkGigabitInterfaces(bulkOut)
	}

	var result []map[string]string
	for podIntf, guestIntf := range ifaceMap {
		entry := map[string]string{
			"interface":      podIntf,
			"guestInterface": guestIntf,
		}

		if details, ok := bulkByGuest[guestIntf]; ok {
			if state := details["state"]; state != "" {
				entry["state"] = state
			}
			if mac := details["mac"]; mac != "" {
				entry["mac"] = mac
			}
			if ip := details["ipv4"]; ip != "" {
				entry["ipv4"] = ip
			}
		} else {
			// Fallback for parser misses or wildcard command behavior changes.
			fallbackEntry, _ := d.inspectGuestInterface(namespace, podName, podIntf, guestIntf)
			if fallbackEntry != nil {
				if mac := fallbackEntry["mac"]; mac != "" {
					entry["mac"] = mac
				}
				if ip := fallbackEntry["ipv4"]; ip != "" {
					entry["ipv4"] = ip
				}
			}
		}

		result = append(result, entry)
	}

	sort.Slice(result, func(i, j int) bool {
		return result[i]["interface"] < result[j]["interface"]
	})

	return result, nil
}

// GetEffectiveInterfaceStates returns pod-interface keyed up/down states based
// on guest XR interface states.
func (d *XRDRouterDriver) GetEffectiveInterfaceStates(namespace, podName string) (map[string]bool, error) {
	ifaceMap, err := d.readIfaceMap(namespace, podName)
	if err != nil {
		return nil, err
	}

	xrExec, err := executor.Get(executor.XRCLIExecutorName)
	if err != nil {
		return nil, fmt.Errorf("xr_cli executor not found: %w", err)
	}

	bulkOut, err := xrExec.ExecCommandAndGet(podName, namespace,
		executor.NewLineCommand("show interfaces GigabitEthernet*"))
	if err != nil {
		return nil, err
	}

	guestStates := parseXRBulkGigabitStates(bulkOut)
	podStates := make(map[string]bool, len(ifaceMap))
	for podIntf, guestIntf := range ifaceMap {
		if up, ok := guestStates[guestIntf]; ok {
			podStates[podIntf] = up
		}
	}

	return podStates, nil
}

// GetEffectiveInterface resolves only one pod interface and is intended for
// low-overhead, tooltip-style lookups.
func (d *XRDRouterDriver) GetEffectiveInterface(namespace, podName, podInterface string) (map[string]string, error) {
	ifaceMap, err := d.readIfaceMap(namespace, podName)
	if err != nil {
		return nil, err
	}

	guestIntf, ok := ifaceMap[podInterface]
	if !ok {
		return nil, fmt.Errorf("interface %q not found in iface-map for pod %s/%s", podInterface, namespace, podName)
	}

	entry, err := d.inspectGuestInterface(namespace, podName, podInterface, guestIntf)
	if err != nil {
		return nil, err
	}
	return entry, nil
}

func (d *XRDRouterDriver) readIfaceMap(namespace, podName string) (map[string]string, error) {
	// Read iface-map.json from the pod container filesystem via kubectl exec (not xr_cli).
	kubectlExec, err := executor.Get(executor.DefaultExecutorName)
	if err != nil {
		return nil, fmt.Errorf("kubectl executor not found: %w", err)
	}

	ifaceMapRaw, err := kubectlExec.ExecCommandAndGet(podName, namespace,
		executor.NewArgsCommand([]string{"cat", xrdIfaceMapPath}))
	if err != nil {
		return nil, fmt.Errorf("iface-map.json not yet available in pod %s/%s: %w", namespace, podName, err)
	}

	// podIntf -> guestIntf, e.g. "eth1" -> "GigabitEthernet0/0/0/0"
	var ifaceMap map[string]string
	if err := json.Unmarshal([]byte(strings.TrimSpace(ifaceMapRaw)), &ifaceMap); err != nil {
		return nil, fmt.Errorf("parsing iface-map.json: %w", err)
	}

	return ifaceMap, nil
}

func (d *XRDRouterDriver) inspectGuestInterface(namespace, podName, podIntf, guestIntf string) (map[string]string, error) {
	entry := map[string]string{
		"interface":      podIntf,
		"guestInterface": guestIntf,
	}

	xrExec, err := executor.Get(executor.XRCLIExecutorName)
	if err != nil {
		return nil, fmt.Errorf("xr_cli executor not found: %w", err)
	}

	// Query XR CLI for IP and MAC on this guest interface (read-only).
	xrOut, err := xrExec.ExecCommandAndGet(podName, namespace,
		executor.NewLineCommand(fmt.Sprintf("show interfaces %s", guestIntf)))
	if err != nil {
		return nil, err
	}

	if mac := parseXRMac(xrOut); mac != "" {
		entry["mac"] = mac
	}
	if ip := parseXRIPv4(xrOut); ip != "" {
		entry["ipv4"] = ip
	}

	return entry, nil
}

var xrIntfLineRe = regexp.MustCompile(`^(GigabitEthernet[^ ]+) is `)
var xrIntfStateLineRe = regexp.MustCompile(`^(GigabitEthernet[^ ]+) is ([^,]+), line protocol is ([^ ]+)`)

// parseXRBulkGigabitInterfaces parses output from "show interfaces GigabitEthernet*"
// and returns guest interface details keyed by guest interface name.
func parseXRBulkGigabitInterfaces(output string) map[string]map[string]string {
	byGuest := map[string]map[string]string{}
	currentIntf := ""

	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}

		if m := xrIntfLineRe.FindStringSubmatch(line); len(m) > 1 {
			currentIntf = m[1]
			if _, ok := byGuest[currentIntf]; !ok {
				byGuest[currentIntf] = map[string]string{}
			}
			if stateMatch := xrIntfStateLineRe.FindStringSubmatch(line); len(stateMatch) > 3 {
				adminUp := strings.EqualFold(stateMatch[2], "up")
				lineUp := strings.EqualFold(stateMatch[3], "up")
				if adminUp && lineUp {
					byGuest[currentIntf]["state"] = "up"
				} else {
					byGuest[currentIntf]["state"] = "down"
				}
			}
			continue
		}

		if currentIntf == "" {
			continue
		}

		if mac := parseXRMac(line); mac != "" {
			byGuest[currentIntf]["mac"] = mac
		}
		if ip := parseXRIPv4(line); ip != "" {
			byGuest[currentIntf]["ipv4"] = ip
		}
	}

	return byGuest
}

func parseXRBulkGigabitStates(output string) map[string]bool {
	states := map[string]bool{}
	for _, rawLine := range strings.Split(output, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		m := xrIntfStateLineRe.FindStringSubmatch(line)
		if len(m) < 4 {
			continue
		}
		adminUp := strings.EqualFold(m[2], "up")
		lineUp := strings.EqualFold(m[3], "up")
		states[m[1]] = adminUp && lineUp
	}
	return states
}

// xrMacRe matches the hardware MAC address in XR "show interfaces" output.
// XR format: "address is 0252.8a52.64f3 (bia ...)"
var xrMacRe = regexp.MustCompile(`address is ([0-9a-fA-F]{4}\.[0-9a-fA-F]{4}\.[0-9a-fA-F]{4})`)

// parseXRMac extracts and converts the XR MAC format "0252.8a52.64f3" to "02:52:8a:52:64:f3".
func parseXRMac(output string) string {
	m := xrMacRe.FindStringSubmatch(output)
	if len(m) < 2 {
		return ""
	}
	raw := strings.ReplaceAll(m[1], ".", "")
	if len(raw) != 12 {
		return ""
	}
	return fmt.Sprintf("%s:%s:%s:%s:%s:%s",
		raw[0:2], raw[2:4], raw[4:6], raw[6:8], raw[8:10], raw[10:12])
}

// xrIPv4Re matches the IPv4 address in XR "show interfaces" output.
// XR format: "Internet address is 10.0.0.1/24"
var xrIPv4Re = regexp.MustCompile(`Internet address is (\d+\.\d+\.\d+\.\d+/\d+)`)

// parseXRIPv4 extracts the IPv4 address with prefix from XR "show interfaces" output.
func parseXRIPv4(output string) string {
	m := xrIPv4Re.FindStringSubmatch(output)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// Devices: the dataplane opens taps and mounts a fuse filesystem.
func (XRDRouterDriver) Devices() []string { return []string{"/dev/net/tun", "/dev/fuse"} }
