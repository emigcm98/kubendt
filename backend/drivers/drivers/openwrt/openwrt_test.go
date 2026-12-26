package openwrt

import (
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/capabilities"
	frrdriver "kubendt/drivers/drivers/frr"
	"kubendt/types"
)

// An OpenWrt router is its own node by name, start and image, and the FRR
// router in what it is told to route.
func TestOpenWrtIsTheFRRRouterOnItsOwnSystem(t *testing.T) {
	d, frr := NewOpenWrtRouterDriver(), frrdriver.NewFRRRouterDriver()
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
	raw, err := os.ReadFile("../../../../deploy/custom_images/openwrt/Dockerfile")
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
	for _, d := range frrdriver.Daemons {
		// LDP and a PCE's paths are declined with the rest of MPLS, and
		// their daemons stay out.
		if d == "ldpd" || d == "pathd" {
			continue
		}
		if !on[d] {
			t.Errorf("%s is not enabled in the image", d)
		}
		if !strings.Contains(dockerfile, " frr-"+d+" ") {
			t.Errorf("frr-%s is not installed in the image", d)
		}
	}
}

// What goes through UCI: one script each, that is a shell script, starts with
// the library and leaves a device made with ip to the Linux way.
func TestOpenWrtUCI(t *testing.T) {
	d := NewOpenWrtRouterDriver()
	scripts := map[string][][]string{
		"set_ip":          d.SetIP("eth1", "192.168.1.1/24"),
		"replace_ip":      d.ReplaceIP("eth1", "192.168.1.1/24"),
		"remove_ip":       d.RemoveIP("eth1", "192.168.1.1/24"),
		"adopt":           d.AdoptLinks([]string{"eth1", "eth2"}),
		"add_subif":       d.AddVLANSubinterface("eth1", 10, "192.168.10.1/24"),
		"add_subif_plain": d.AddVLANSubinterface("eth1", 10, ""),
		"setup_bridge":    d.SetupBridge("br0", []string{"eth3", "eth4"}),
		"bridge_alone":    d.SetupBridge("br0", nil),
		"add_port":        d.AddInterfaceToBridge("eth5", "br0"),
		"remove_port":     d.RemoveInterfaceFromBridge("eth5", "br0"),
	}
	for name, rows := range scripts {
		if len(rows) != 1 || rows[0][0] != "sh" || rows[0][1] != "-c" || !strings.HasPrefix(rows[0][2], uciLib) {
			t.Errorf("%s is not one script over the library: %q", name, rows)
			continue
		}
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(rows[0][2])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s is not a shell script: %v: %s", name, err, out)
		}
	}
	body := func(rows [][]string) string { return strings.TrimPrefix(rows[0][2], uciLib) }
	frr := frrdriver.NewFRRRouterDriver()
	for name, c := range map[string]struct{ got, want string }{
		"an address goes to its family's list, as netifd writes it": {body(d.SetIP("eth1", "FD00:0:0:1:0::1/64")), "i=eth1; a=fd00:0:0:1::1/64; l=ip6addr\n"},
		"one with no prefix length is a host's":                     {body(d.SetIP("eth1", "10.0.0.1")), "i=eth1; a=10.0.0.1/32; l=ipaddr\n"},
		"and so an IPv6 one":                                        {body(d.RemoveIP("eth1", "fd00::1")), "i=eth1; a=fd00::1/128; l=ip6addr\n"},
		"a subinterface names its parent, itself and its VLAN":      {body(d.AddVLANSubinterface("eth1", 10, "192.168.10.1/24")), "p=eth1; i=eth1.10; v=10; a=192.168.10.1/24; l=ipaddr\n"},
		"with no address it has none to wait for":                   {body(d.AddVLANSubinterface("eth1", 10, "")), "p=eth1; i=eth1.10; v=10; a=; l=ipaddr\n"},
		"the links are taken in by name":                            {body(d.AdoptLinks([]string{"eth1", "eth2"})), "for i in eth1 eth2; do"},
		"a bridge names itself and its ports":                       {body(d.SetupBridge("br0", []string{"eth3", "eth4"})), `b=br0; ports="eth3 eth4"; d=$(bsec "$b")` + "\n"},
		"and may have none":                                         {body(d.SetupBridge("br0", nil)), `b=br0; ports=""; d=$(bsec "$b")` + "\n"},
		"a port joins by the bridge's name":                         {body(d.AddInterfaceToBridge("eth5", "br0")), `b=br0; ports=eth5; d=$(bsec "$b")` + "\n"},
		"and leaves by it":                                          {body(d.RemoveInterfaceFromBridge("eth5", "br0")), `b=br0; p=eth5; d=$(bsec "$b")`},
	} {
		if !strings.HasPrefix(c.got, c.want) {
			t.Errorf("%s: got %q", name, c.got[:min(len(c.got), 80)])
		}
	}
	for name, script := range map[string]string{"set_ip": body(d.SetIP("eth1", "10.0.0.1/24")), "replace_ip": body(d.ReplaceIP("eth1", "10.0.0.1/24")), "remove_ip": body(d.RemoveIP("eth1", "10.0.0.1/24"))} {
		// A bridge or a loopback made with ip is not netifd's to take.
		if !strings.Contains(script, `if ofkernel "$i"; then`) {
			t.Errorf("%s has no way for a device of the kernel's", name)
		}
	}
	// The parent goes into UCI with its addresses before netifd starts to use
	// it for the VLAN, or it clears them.
	sub := body(d.AddVLANSubinterface("eth1", 10, ""))
	if keep, made := strings.Index(sub, `keep "$p"`), strings.Index(sub, `network.$s.device="$i"`); keep < 0 || made < keep {
		t.Errorf("the parent is not taken in ahead of its subinterface:\n%s", sub)
	}
	// A replace keeps the loopback's own address.
	if !strings.Contains(body(d.ReplaceIP("lo", "10.0.0.1/32")), `[ "$i" != lo ] || uci add_list network.$s.ipaddr=127.0.0.1/8`) {
		t.Error("replace_ip on lo takes 127.0.0.1 with it")
	}

	// The port of a bridge is left where it is when the links are taken in,
	// by what the kernel says and by what the configuration lists.
	if adopt := body(d.AdoptLinks([]string{"eth1"})); !strings.Contains(adopt, `ofkernel "$i" || [ -n "$(bof "$i")" ] || adopt "$i"`) {
		t.Errorf("the links are taken in with no look at the bridges: %s", adopt)
	}
	if !strings.Contains(uciLib, `[ -d "/sys/class/net/$1/brport" ] && return 0`) || !strings.Contains(uciLib, `[ -d "/sys/class/net/$1/bridge" ] && [ -z "$(bsec "$1")" ] && return 0`) {
		t.Error("a port of a bridge, or a bridge the configuration does not have, is not left to the kernel")
	}
	// A port is checked before anything is written, and a bridge is made
	// even with none, with an interface on it from the start.
	setup := body(d.SetupBridge("br0", []string{"eth3"}))
	if check, write := strings.Index(setup, uciPorts), strings.Index(setup, "uci set network.$d=device"); check < 0 || write < check ||
		!strings.Contains(setup, "bridge_empty=1") || !strings.Contains(setup, `uci set network.$s.device="$b"; uci set network.$s.proto=static`) {
		t.Errorf("setup_bridge:\n%s", setup)
	}
	// A bridge torn down takes its sections and gives each port one, and FRR
	// lets go of it as on the FRR router. One made with ip goes the Linux way.
	down := d.TeardownBridge("br0")
	if len(down) != 3 || !strings.Contains(down[0][2], `[ -n "$d" ] || { ip link set "$b" down; ip link del "$b" type bridge; exit; }`) ||
		!strings.Contains(down[0][2], `for p in $ports; do [ ! -d "/sys/class/net/$p" ] || adopt "$p"; done; apply`) || !reflect.DeepEqual(down[1:2], frr.ReleaseInterface("br0")) || !reflect.DeepEqual(down[2:], uciForgetNAT("br0")) {
		t.Errorf("teardown_bridge: %q", down)
	}
	if out, err := func() ([]byte, error) {
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(down[0][2])
		return cmd.CombinedOutput()
	}(); err != nil {
		t.Errorf("teardown_bridge is not a shell script: %v: %s", err, out)
	}

	// Removing a subinterface, and an interface whose link went: the section
	// first or with it, and FRR lets go as on the FRR router.
	rm := d.RemoveVLANSubinterface("eth1", 10)
	if len(rm) != 3 || !strings.Contains(rm[0][2], `i=eth1.10; s=$(sec "$i"); [ -n "$s" ] || { ip link del "$i"; exit; }`) || !reflect.DeepEqual(rm[1:2], frr.ReleaseInterface("eth1.10")) || !reflect.DeepEqual(rm[2:], uciForgetNAT("eth1.10")) {
		t.Errorf("remove subinterface: %q", rm)
	}
	gone := d.ReleaseInterface("eth1")
	if len(gone) != 3 || !reflect.DeepEqual(gone[2:], uciForgetNAT("eth1")) || !reflect.DeepEqual(gone[:1], frr.ReleaseInterface("eth1")) || !strings.Contains(gone[1][2], `.device='eth1\(\.[0-9]*\)\{0,1\}'$`) || !strings.HasSuffix(gone[1][2], `o=$(bof eth1); [ -z "$o" ] || { uci del_list network.$o.ports=eth1; changed=1; }; apply`) {
		t.Errorf("release: %q", gone)
	}
	for name, rows := range map[string][][]string{"remove subinterface": rm[:1], "release": gone[1:]} {
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(rows[0][2])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s is not a shell script: %v: %s", name, err, out)
		}
	}
}

// VLAN filtering and spanning tree on a bridge are the FRR router's, with the
// Linux tools, and are not this node's: nothing of them is on offer, actions
// or reads, while the bridge itself is. Nor is a GRE tunnel, which netifd has
// no protocol for in the image.
func TestOpenWrtDeclinesWhatItsBridgesCannotKeep(t *testing.T) {
	d, frr := NewOpenWrtRouterDriver(), frrdriver.NewFRRRouterDriver()
	offered := func(driver any) map[string]bool {
		out := map[string]bool{}
		for _, c := range actions.ForDriver(driver) {
			out[c.ID] = true
		}
		return out
	}
	mine, its := offered(d), offered(frr)
	for _, c := range []string{"VLANCapable", "STPCapable", "GRECapable", "VXLANCapable", "MPLSCapable", "StaticLabelCapable", "LDPCapable", "SegmentRoutingCapable", "TrafficEngineeringCapable", "SRPolicyCapable"} {
		if mine[c] || !its[c] {
			t.Errorf("%s: OpenWrt offers it %v, FRR %v", c, mine[c], its[c])
		}
		delete(its, c)
	}
	// What it adds of its own, which the FRR router has no daemon for.
	for _, c := range []string{"DHCPServerCapable", "DNSServerCapable", "WireGuardCapable"} {
		if !mine[c] || its[c] {
			t.Errorf("%s: OpenWrt offers it %v, FRR %v", c, mine[c], its[c])
		}
		delete(mine, c)
	}
	if !reflect.DeepEqual(mine, its) {
		t.Errorf("beyond those it offers another set than FRR:\n OpenWrt %v\n FRR     %v", mine, its)
	}
	for _, typ := range []string{"vlan_set_access", "stp_enable", "setup_bridge"} {
		desc, _ := actions.Lookup(typ)
		if got, want := desc.Supports(d), typ == "setup_bridge"; got != want {
			t.Errorf("%s supported on OpenWrt: %v", typ, got)
		}
	}
}

// NAT is the firewall's zones and redirects: one script each over its
// library, the zone of an interface made when it has none.
func TestOpenWrtNAT(t *testing.T) {
	d := NewOpenWrtRouterDriver()
	scripts := map[string][][]string{
		"enable_snat":   d.EnableSNAT("eth2", false),
		"enable_snat6":  d.EnableSNAT("eth2", true),
		"disable_snat":  d.DisableSNAT("eth2", false),
		"enable_dnat":   d.EnableDNAT("eth2", 8080, "192.168.1.10", 80, "tcp", false),
		"enable_dnat6":  d.EnableDNAT("eth2", 8080, "FD00:0:0:1:0::10", 80, "tcp", true),
		"disable_dnat":  d.DisableDNAT("eth2", 8080, "192.168.1.10", 80, "tcp", false),
		"forget_device": uciForgetNAT("eth2"),
	}
	for name, rows := range scripts {
		if len(rows) != 1 || rows[0][0] != "sh" || !strings.HasPrefix(rows[0][2], uciFirewallLib) {
			t.Errorf("%s is not one script over the firewall's library: %q", name, rows)
			continue
		}
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(rows[0][2])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s is not a shell script: %v: %s", name, err, out)
		}
	}
	body := func(name string) string {
		return strings.TrimPrefix(strings.TrimPrefix(scripts[name][0][2], uciFirewallLib), uciNATIn)
	}
	for name, c := range map[string]struct{ in, want string }{
		"a family masquerades by its own option":              {body("enable_snat"), "i=eth2; o=masq\n"},
		"and the other by its own":                            {body("enable_snat6"), "i=eth2; o=masq6\n"},
		"the firewall is asked whether it took it":            {body("enable_snat6"), `grep -q "nfproto ipv6 masquerade"`},
		"a port forward is a section of its own":              {body("enable_dnat"), "i=eth2; r=kubendt_dnat_eth2_tcp_8080_4\n"},
		"with its destination as it is to be compared":        {body("enable_dnat"), `want="DNAT $zn ipv4 tcp 8080 192.168.1.10 80"`},
		"an IPv6 one is written the way the kernel does":      {body("enable_dnat6"), `want="DNAT $zn ipv6 tcp 8080 fd00:0:0:1::10 80"`},
		"and is another section than the IPv4 one":            {body("enable_dnat6"), "r=kubendt_dnat_eth2_tcp_8080_6\n"},
		"an interface that is not there takes no zone":        {body("enable_snat"), "o=masq\n" + uciNoInterface + `zoned "$i"`},
		"nor a port forward":                                  {body("enable_dnat"), "_4\n" + uciNoInterface + `zoned "$i"`},
		"removed, its zone goes when nothing is left":         {body("disable_dnat"), `unzone "$i"; natin; fapply`},
		"a forward settles what the cluster interface's need": {body("enable_dnat"), `natin; fapply; nft list chain inet fw4 dstnat_$zn`},
		"which masquerade what they send in":                  {uciNATIn, `echo 'iifname "eth0" ct status dnat masquerade comment "kubendt-forwarded-in"' > $f`},
		"as a rule the firewall includes in its own chain":    {uciNATIn, `uci set $s.position=chain-prepend; uci set $s.chain=srcnat; fchanged=1`},
		"while a forward from that interface's zone is there": {uciNATIn, `if [ -n "$zi" ] && uci -X -q show firewall | grep -q "\.src='$zi'$"; then`},
		"and no longer": {uciNATIn, `[ -z "$(uci -q get $s)" ] || { uci delete $s; rm -f $f; fchanged=1; }`},
		"a device that went takes only the zones made for it": {body("forget_device"), `s/^firewall\.\(kubendt_[^.=]*\)=zone$/\1/p`},
		"its subinterfaces' with it":                          {body("forget_device"), `in *" $i "*|*" $i."*) ;;`},
	} {
		if !strings.Contains(c.in, c.want) {
			t.Errorf("%s: no %q in\n%s", name, c.want, c.in)
		}
	}
	// A change of NAT forgets the connections, with the tool the image carries.
	if !strings.Contains(uciFirewallLib, `[ -z "$fchanged" ] || conntrack -F >/dev/null 2>&1`) {
		t.Error("a change of NAT leaves the connections that began before it")
	}
	if raw, err := os.ReadFile("../../../../deploy/custom_images/openwrt/Dockerfile"); err != nil || !strings.Contains(string(raw), " conntrack ") {
		t.Errorf("the image's Dockerfile installs no conntrack: %v", err)
	}
	// A zone's name takes eleven characters, a device's fifteen.
	if !strings.Contains(uciFirewallLib, `[ ${#zn} -le 11 ] || zn=k$(printf %s "$1" | md5sum | cut -c1-8)`) {
		t.Error("a long device name is not shortened for its zone")
	}
	if got := uciRedirect("eth1.10", 53, "udp", true); got != "kubendt_dnat_eth1_10_udp_53_6" {
		t.Errorf("a subinterface's port forward: %s", got)
	}

	// The firewall's configuration as uci shows it: the image's zone for the
	// pod's own interface, masquerading, one made for eth2 with both
	// families, one over two devices with none, and two port forwards.
	out := `firewall.cfg01e63d=defaults
firewall.cfg01e63d.input='ACCEPT'
firewall.cfg02dc81=zone
firewall.cfg02dc81.name='cluster'
firewall.cfg02dc81.device='eth0'
firewall.cfg02dc81.input='REJECT'
firewall.cfg02dc81.masq='1'
firewall.kubendt_eth2=zone
firewall.kubendt_eth2.name='eth2'
firewall.kubendt_eth2.device='eth2'
firewall.kubendt_eth2.masq='1'
firewall.kubendt_eth2.masq6='1'
firewall.byhand=zone
firewall.byhand.name='lan'
firewall.byhand.device='eth1' 'br0'
firewall.kubendt_dnat_eth2_tcp_8080_4=redirect
firewall.kubendt_dnat_eth2_tcp_8080_4.target='DNAT'
firewall.kubendt_dnat_eth2_tcp_8080_4.src='eth2'
firewall.kubendt_dnat_eth2_tcp_8080_4.family='ipv4'
firewall.kubendt_dnat_eth2_tcp_8080_4.proto='tcp'
firewall.kubendt_dnat_eth2_tcp_8080_4.src_dport='8080'
firewall.kubendt_dnat_eth2_tcp_8080_4.dest_ip='192.168.1.10'
firewall.kubendt_dnat_eth2_tcp_8080_4.dest_port='80'
firewall.six=redirect
firewall.six.target='DNAT'
firewall.six.src='lan'
firewall.six.family='ipv6'
firewall.six.proto='udp'
firewall.six.src_dport='53'
firewall.six.dest_ip='fd00::10'
firewall.six.dest_port='5353'
firewall.other=redirect
firewall.other.target='SNAT'
`
	want := capabilities.Rows{
		{"family": "4", "chain": "source", "rule": "out eth0, masquerade"},
		{"family": "4", "chain": "source", "rule": "out eth2, masquerade"},
		{"family": "6", "chain": "source", "rule": "out eth2, masquerade"},
		{"family": "4", "chain": "destination", "rule": "in eth2, tcp port 8080, to 192.168.1.10:80"},
		{"family": "6", "chain": "destination", "rule": "in eth1, br0, udp port 53, to [fd00::10]:5353"},
	}
	if got := uciNATRules(out); !reflect.DeepEqual(got, want) {
		t.Errorf("NAT rules:\n got  %v\n want %v", got, want)
	}
	// Every interface that masquerades, for the summary to pick the way out.
	if got := uciSNATInterfaces(out); !reflect.DeepEqual(got, []string{"eth0", "eth2"}) {
		t.Errorf("masqueraded interfaces: %v", got)
	}
	if got := uciNATRules("firewall.cfg01e63d=defaults\n"); len(got) != 0 {
		t.Errorf("no NAT: %v", got)
	}
}

// DHCP and DNS are dnsmasq's: a pool is a section on the interface of its
// subnet, with its range counted from the network address.
func TestOpenWrtDHCPAndDNS(t *testing.T) {
	d := NewOpenWrtRouterDriver()
	pool := capabilities.DHCPPool{Subnet: "192.168.10.0/24", RangeStart: "192.168.10.100", RangeEnd: "192.168.10.199", Gateway: "192.168.10.1",
		DNSServers: []string{"192.168.10.1", "9.9.9.9"}, Domain: "home", Lifetime: 120,
		Static: []types.DHCPStaticLease{{Hostname: "printer", MAC: "02:00:00:00:00:01", Address: "192.168.10.20"}, {Hostname: "tv", MAC: "02:00:00:00:00:02", Address: "192.168.10.21"}}}
	scripts := map[string][][]string{
		"add_pool":      d.DHCPAddPool(pool),
		"static_pool":   d.DHCPAddPool(capabilities.DHCPPool{Subnet: "10.0.0.0/8", Static: pool.Static[:1]}),
		"wide_pool":     d.DHCPAddPool(capabilities.DHCPPool{Subnet: "10.0.0.0/8", RangeStart: "10.1.2.3", RangeEnd: "10.1.3.2"}),
		"remove_pool":   d.DHCPRemovePool("192.168.10.0/24"),
		"set_server":    d.DNSSetServer(capabilities.DNSServer{Addresses: []string{"192.168.10.1", "fd00::1"}, AllowFrom: []string{"192.168.10.0/24"}, Upstream: []string{"10.0.0.2"}}),
		"open_server":   d.DNSSetServer(capabilities.DNSServer{Addresses: []string{"192.168.10.1", "fd00::1"}}),
		"remove_server": d.DNSRemoveServer(),
		"add_host":      d.DNSAddHost("my-nas.lan", []string{"192.168.10.50", "fd00::50"}),
		"remove_host":   d.DNSRemoveHost("my-nas.lan"),
	}
	for name, rows := range scripts {
		if len(rows) != 1 || rows[0][0] != "sh" {
			t.Errorf("%s is not one script: %q", name, rows)
			continue
		}
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(rows[0][2])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s is not a shell script: %v: %s", name, err, out)
		}
	}
	body := func(name string) string { return scripts[name][0][2] }
	for name, c := range map[string]struct {
		in, want string
		there    bool
	}{
		"a pool is a section named after its subnet":                 {body("add_pool"), "n=192.168.10.0/24; p=kubendt_192_168_10_0_24\n", true},
		"on the interface that is on it":                             {body("add_pool"), `dev=$(ip -4 -o route show exact "$n" scope link`, true},
		"whose first network it has to be":                           {body("add_pool"), `[ "$NETWORK/$PREFIX" = "$n" ] || {`, true},
		"written whole":                                              {body("add_pool"), "unpool $p $n; uci set dhcp.$p=dhcp\n", true},
		"its range counted from the network address":                 {body("add_pool"), "uci set dhcp.$p.start=100\nuci set dhcp.$p.limit=100\n", true},
		"in a wide subnet too":                                       {body("wide_pool"), "uci set dhcp.$p.start=66051\nuci set dhcp.$p.limit=256\n", true},
		"its lease time in seconds":                                  {body("add_pool"), "uci set dhcp.$p.leasetime=120\n", true},
		"the server's own with none":                                 {body("wide_pool"), "leasetime", false},
		"its gateway and its resolvers":                              {body("add_pool"), "uci add_list dhcp.$p.dhcp_option=3,192.168.10.1; uci add_list dhcp.$p.dhcp_option=6,192.168.10.1,9.9.9.9\n", true},
		"neither when it names none":                                 {body("wide_pool"), "uci add_list dhcp.$p.dhcp_option=3; uci add_list dhcp.$p.dhcp_option=6\n", true},
		"its domain, which UCI has no place for":                     {body("add_pool"), `echo "domain=home,$n" >> /etc/dnsmasq.conf`, true},
		"a static lease is a host section of the pool":               {body("add_pool"), "uci set dhcp.${p}_h1=host; uci set dhcp.${p}_h1.name=tv; uci set dhcp.${p}_h1.mac=02:00:00:00:00:02; uci set dhcp.${p}_h1.ip=192.168.10.21\n", true},
		"static leases alone hand out no range":                      {body("static_pool"), "uci set dhcp.$p.dynamicdhcp=0\n", true},
		"and dnsmasq is asked whether it took the pool":              {body("add_pool"), `grep -q "^dhcp-range=set:$net," /var/etc/dnsmasq.conf.*`, true},
		"a pool removed takes its leases and its domain":             {body("remove_pool"), "unpool kubendt_192_168_10_0_24 192.168.10.0/24; dapply", true},
		"the DNS server listens":                                     {body("set_server"), "uci -q delete $d.port; asks; uci set $d.noresolv=1; uci set $d.rebind_protection=0; uci set $d.localservice=0\nuci add_list $d.server=10.0.0.2\n", true},
		"the firewall lets in its address from its network":          {body("set_server"), "uci add_list firewall.kubendt_dns_4.dest_ip=192.168.10.1; uci add_list firewall.kubendt_dns_4.src_ip=192.168.10.0/24; uci set firewall.kubendt_dns_4.family=ipv4\n", true},
		"not a family none of the networks is of":                    {body("set_server"), "kubendt_dns_6=rule", false},
		"and refuses the rest":                                       {body("set_server"), "uci set firewall.kubendt_dns_rest.target=REJECT", true},
		"with no network named, both families from anywhere":         {body("open_server"), "uci add_list firewall.kubendt_dns_6.dest_ip=fd00::1; uci set firewall.kubendt_dns_6.family=ipv6\n", true},
		"removed, its port is none":                                  {body("remove_server"), "uci set $d.port=0; asks\n" + uciDNSRules, true},
		"a name is a section for each address":                       {body("add_host"), "uci set dhcp.kubendt_n_my__nas_lan_1=domain; uci set dhcp.kubendt_n_my__nas_lan_1.name=my-nas.lan; uci set dhcp.kubendt_n_my__nas_lan_1.ip=fd00::50\n", true},
		"after the ones it had went":                                 {body("add_host"), uciDHCPLib + uciForgetName("my-nas.lan") + "uci add_list $d.server=/my-nas.lan/\nuci set", true},
		"which leaves the list of names the node does not ask about": {body("remove_host"), "uci -q del_list $d.server=/my-nas.lan/\n", true},
		"a pool's domain is the node's alone too":                    {uciDHCPLib, `kl=$(sed -n 's#^domain=\([^,]*\),.*#local=/\1/#p' /etc/dnsmasq.conf | sort -u)`, true},
		"the servers upstream go, the names stay":                    {uciDHCPLib, `case "$v" in /*) ;; *) uci del_list $d.server="$v" ;; esac`, true},
		"removed, they go":                                           {body("remove_host"), uciForgetName("my-nas.lan") + "dapply", true},
	} {
		if strings.Contains(c.in, c.want) != c.there {
			t.Errorf("%s: %q in it is %v\n%s", name, c.want, !c.there, c.in)
		}
	}
	if a, b := uciDNSName("a-b"), uciDNSName("a.b"); a == b {
		t.Errorf("two names share a section: %s", a)
	}
	if subnet, ok := uciPoolSubnet(uciPool("10.20.0.0/16")); !ok || subnet != "10.20.0.0/16" {
		t.Errorf("a pool's section read back: %s %v", subnet, ok)
	}
	if _, ok := uciPoolSubnet("kubendt_n_nas_lan_0"); ok {
		t.Error("a name's section read as a pool")
	}

	// The configuration, then the lease file, then the clock: two pools,
	// a lease in each, one of a pool that went and one that ran out.
	out := `dhcp.@dnsmasq[0]=dnsmasq
dhcp.@dnsmasq[0].domain='lan'
dhcp.kubendt_192_168_10_0_24=dhcp
dhcp.kubendt_192_168_10_0_24.interface='eth1'
dhcp.kubendt_192_168_10_0_24_h0=host
dhcp.kubendt_192_168_20_0_24=dhcp
dhcp.kubendt_n_nas_lan_0=domain

1797300003 ee:17:dc:df:4c:ab 192.168.20.183 h3-0 01:ee:17:dc:df:4c:ab
1797256919 5A:bb:5f:11:6d:57 192.168.10.20 printer 01:5a:bb:5f:11:6d:57
1797256917 5a:df:a0:c4:db:6d 192.168.10.131 * *
1797256000 5a:df:a0:c4:db:6e 192.168.10.132 late *
1797256917 5a:df:a0:c4:db:6f 192.168.30.5 gone *
duid 00:01:00:01:2f:aa:bb:cc:00:11:22:33:44:55
1797256804
`
	want := capabilities.Rows{
		capabilities.DHCPLeaseRow("192.168.10.20", "5a:bb:5f:11:6d:57", "printer", "192.168.10.0/24", "active", "115"),
		capabilities.DHCPLeaseRow("192.168.10.131", "5a:df:a0:c4:db:6d", "", "192.168.10.0/24", "active", "113"),
		capabilities.DHCPLeaseRow("192.168.10.132", "5a:df:a0:c4:db:6e", "late", "192.168.10.0/24", "expired", "0"),
		capabilities.DHCPLeaseRow("192.168.20.183", "ee:17:dc:df:4c:ab", "h3-0", "192.168.20.0/24", "active", "43199"),
	}
	if got, err := uciDHCPLeaseRows(out); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("leases: %v\n got  %v\n want %v", err, got, want)
	}
	if got, err := uciDHCPLeaseRows("dhcp.@dnsmasq[0]=dnsmasq\n\n1797256804\n"); err != nil || len(got) != 0 {
		t.Errorf("no pool and no lease: %v %v", got, err)
	}
	if _, err := uciDHCPLeaseRows("sh: uci: not found"); err == nil {
		t.Error("an answer that is no lease file is read as one")
	}
}

// WireGuard is netifd's protocol: an interface section, a section for each
// peer, and the peer set on the running interface too.
func TestOpenWrtWireGuard(t *testing.T) {
	d, frr := NewOpenWrtRouterDriver(), frrdriver.NewFRRRouterDriver()
	const private, public = "OGGW7r4sQ0ZsYq0dHQmvV9kF1oB4yq1y2b6cQH0mXkE=", "Mz25PzvqLX5q+XEWpgveN3Hw9HL3blD9Vfcz8CdqA2I="
	peer := capabilities.WGPeer{Iface: "wg0", Name: "laptop", PublicKey: public, EndpointHost: "2001:db8::2", EndpointPort: 51820,
		AllowedIPs: []string{"10.8.0.2/32", "192.168.1.0/24"}, Keepalive: 25}
	quiet := capabilities.WGPeer{Iface: "wg0", PublicKey: public, PresharedKey: private, AllowedIPs: []string{"10.8.0.2/32"}, NoRoute: true}
	scripts := map[string][][]string{
		"add_interface": d.WGAddInterface(capabilities.WGInterface{Iface: "wg0", PrivateKey: private, ListenPort: 51820, CIDR: "10.8.0.1/24"}),
		"add_bare":      d.WGAddInterface(capabilities.WGInterface{Iface: "wg1"}),
		"add_peer":      d.WGAddPeer(peer),
		"add_quiet":     d.WGAddPeer(quiet),
		"remove_peer":   d.WGRemovePeer("wg0", public),
		"set_ip":        d.SetIP("wg0", "FD00:8::1/64"),
		"replace_ip":    d.ReplaceIP("wg0", "10.9.0.1/24"),
		"remove_ip":     d.RemoveIP("wg0", "10.8.0.1/24"),
	}
	gone := d.WGRemoveInterface("wg0")
	scripts["remove_interface"] = gone[:1]
	if len(gone) != 3 || !reflect.DeepEqual(gone[1:2], frr.ReleaseInterface("wg0")) || !reflect.DeepEqual(gone[2:], uciForgetNAT("wg0")) {
		t.Errorf("an interface that goes does not take what FRR and the firewall held of it: %q", gone[1:])
	}
	for name, rows := range scripts {
		if len(rows) != 1 || rows[0][0] != "sh" || !strings.HasPrefix(rows[0][2], uciLib) {
			t.Errorf("%s is not one script over the library: %q", name, rows)
			continue
		}
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(rows[0][2])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s is not a shell script: %v: %s", name, err, out)
		}
	}
	body := func(name string) string { return strings.TrimPrefix(scripts[name][0][2], uciLib) }
	section := uciWGPeer("wg0", public)
	for name, c := range map[string]struct {
		in, want string
		there    bool
	}{
		"the interface is a section of its protocol":      {body("add_interface"), `uci set network.$i=interface; uci set network.$i.proto=wireguard; uci set network.$i.private_key="$k"`, true},
		"with the key it is given":                        {body("add_interface"), "k='" + private + "'\n", true},
		"or the one it has, or one made":                  {body("add_bare"), `k=$(uci -q get network.$i.private_key); [ -n "$k" ] || k=$(wg genkey)`, true},
		"its port":                                        {body("add_interface"), "uci set network.$i.listen_port=51820\n", true},
		"none when it only calls":                         {body("add_bare"), "uci -q delete network.$i.listen_port\n", true},
		"an MTU that fits the node's links":               {body("add_interface"), `m=$(cat /sys/class/net/eth*/mtu | sort -n | head -1)` + "\n" + `uci set network.$i=interface`, true},
		"and its address, kept when sent again":           {body("add_interface"), `lists $i addresses "10.8.0.1/24" || wgaddr $i add "10.8.0.1/24"`, true},
		"it says its public key":                          {body("add_interface"), `echo "$i: public key $(wg show "$i" public-key)"`, true},
		"a name that is something else is refused":        {body("add_interface"), `is in the node's configuration already, and is not a WireGuard interface`, true},
		"a peer is a section of its interface":            {body("add_peer"), "s=" + section + "; k='" + public + "'; new='10.8.0.2/32 192.168.1.0/24'\n", true},
		"written whole":                                   {body("add_peer"), "uci -q delete network.$s; uci set network.$s=wireguard_$i\n", true},
		"with its name, networks, endpoint and keepalive": {body("add_peer"), "uci set network.$s.description=laptop\nuci add_list network.$s.allowed_ips=10.8.0.2/32\nuci add_list network.$s.allowed_ips=192.168.1.0/24\nuci set network.$s.route_allowed_ips=1\nuci set network.$s.endpoint_host=2001:db8::2\nuci set network.$s.endpoint_port=51820\nuci set network.$s.persistent_keepalive=25\n", true},
		"set on the running interface too":                {body("add_peer"), `wg set "$i" peer "$k" allowed-ips 10.8.0.2/32,192.168.1.0/24 endpoint [2001:db8::2]:51820 persistent-keepalive 25 preshared-key /dev/null ||`, true},
		"and routed":                                      {body("add_peer"), `for n in $new; do ip route replace "$n" dev "$i"`, true},
		"the routes of networks it lost go":               {body("add_peer"), uciWGUnroute, true},
		"a peer that says not is not routed":              {body("add_quiet"), "ip route replace", false},
		"a preshared key never shows in the process list": {body("add_quiet"), "echo '" + private + `' | wg set "$i" peer "$k" allowed-ips 10.8.0.2/32 persistent-keepalive 0 preshared-key /dev/stdin`, true},
		"a peer on an interface that is not one":          {body("add_peer"), uciWGInterface, true},
		"a peer removed leaves both":                      {body("remove_peer"), `uci -q delete network.$s && uci commit network; wg set "$i" peer "$k" remove`, true},
		"an interface removed takes its peers":            {body("remove_interface"), `sed -n "s/^network\.\([^.=]*\)=wireguard_$i$/\1/p"); do uci delete network.$s; done; uci delete network.$i`, true},
		"an address goes into the interface's one option": {body("set_ip"), `if iswg "$i"; then lists $i addresses "$a" || { wgaddr $i add "$a"; changed=1; }; else adopt "$i";`, true},
		"written the way the kernel does":                 {body("set_ip"), "a=fd00:8::1/64;", true},
		"replaced, the option holds it alone":             {body("replace_ip"), `uci set network.$i.addresses="$a"; changed=1; }; apply && shows "$i" "$a"`, true},
		"removed, it leaves the option":                   {body("remove_ip"), `if iswg "$i"; then ! lists $i addresses "$a" || { wgaddr $i del "$a"; changed=1; }; else keep "$i";`, true},
	} {
		if strings.Contains(c.in, c.want) != c.there {
			t.Errorf("%s: %q in it is %v\n%s", name, c.want, !c.there, c.in)
		}
	}
	if a, b := uciWGPeer("wg0", public), uciWGPeer("wg1", public); a == b || !regexp.MustCompile(`^kubendt_wg0_[0-9a-f]{8}$`).MatchString(a) {
		t.Errorf("a peer's section: %s and %s", a, b)
	}

	// The running interfaces, the clock and the configuration, which names the peers.
	out := "wg0\t" + private + "\tPUBLIC0\t51820\toff\n" +
		"wg0\t" + public + "\t(none)\t203.0.113.2:60142\t10.8.0.2/32\t1797268982\t1204\t988\t25\n" +
		"---\n1797268990\n" +
		"network.wg0=interface\nnetwork.wg0.proto='wireguard'\nnetwork.wg0.private_key='" + private + "'\n" +
		"network." + section + "=wireguard_wg0\nnetwork." + section + ".public_key='" + public + "'\nnetwork." + section + ".description='laptop'\n"
	interfaces, peers := uciWGParse(out)
	if want := (capabilities.Rows{{"interface": "wg0", "public_key": "PUBLIC0", "listen_port": "51820", "peers": "1"}}); !reflect.DeepEqual(interfaces, want) {
		t.Errorf("interfaces: %v", interfaces)
	}
	if len(peers) != 1 || peers[0]["name"] != "laptop" || peers[0]["handshake"] != "8" || peers[0]["endpoint"] != "203.0.113.2:60142" {
		t.Errorf("peers: %v", peers)
	}
	if i, p := uciWGParse("---\n1797268990\nnetwork.loopback=interface\n"); len(i) != 0 || len(p) != 0 {
		t.Errorf("no interface: %v %v", i, p)
	}

	// The image carries the tools the driver calls.
	if raw, err := os.ReadFile("../../../../deploy/custom_images/openwrt/Dockerfile"); err != nil || !strings.Contains(string(raw), " wireguard-tools ") {
		t.Errorf("the image's Dockerfile installs no wireguard-tools: %v", err)
	}
}

// The firewall rules are fw4's own, nftables, kept in files it includes at
// the head of its chains and counted by counters a reload leaves alone.
func TestOpenWrtFirewall(t *testing.T) {
	d := NewOpenWrtRouterDriver()
	rule := capabilities.FirewallRule{Chain: "forward", Number: 10, Action: "drop", InIface: "wg0", OutIface: "eth2.20", Source: "10.8.0.3/32", Destination: "10.20.20.7/24",
		Protocol: "tcp", DstPort: 443, States: []string{"new", "established"}}
	scripts := map[string][][]string{
		"add":        d.AddFirewallRule(rule),
		"add6":       d.AddFirewallRule(capabilities.FirewallRule{V6: true, Chain: "input", Number: 5, Action: "reject", Protocol: "icmp", Source: "fd00::/64"}),
		"remove":     d.RemoveFirewallRule(false, "forward", 10),
		"policy":     d.SetFirewallPolicy(true, "forward", "drop"),
		"policy_off": d.SetFirewallPolicy(false, "output", "accept"),
	}
	for name, rows := range scripts {
		if len(rows) != 1 || rows[0][0] != "sh" || !strings.HasPrefix(rows[0][2], uciRulesLib+capabilities.BridgeNetfilterOff) {
			t.Errorf("%s is not one script over the rules' library: %q", name, rows)
			continue
		}
		cmd := exec.Command("sh", "-n")
		cmd.Stdin = strings.NewReader(rows[0][2])
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("%s is not a shell script: %v: %s", name, err, out)
		}
	}
	body := func(name string) string {
		return strings.TrimPrefix(scripts[name][0][2], uciRulesLib+capabilities.BridgeNetfilterOff+"\n")
	}
	for name, c := range map[string]struct{ in, want string }{
		"a rule in nftables' words, a network without its host bits": {body("add"), `fwset forward 10 4 drop 'meta nfproto ipv4 iifname "wg0" oifname "eth2.20" ip saddr 10.8.0.3/32 ip daddr 10.20.20.0/24 tcp dport 443 ct state new,established'`},
		"written anew it counts from nothing":                        {body("add"), "fwinit; nft reset counter inet fw4 $(fwname forward 4 10) >/dev/null 2>&1\n"},
		"the other family has its own words":                         {body("add6"), `fwset input 5 6 reject 'meta nfproto ipv6 ip6 saddr fd00::/64 meta l4proto ipv6-icmp'`},
		"removed, its counter goes after the rule":                   {body("remove"), "fwinit; fwset forward 10 4 || exit 1\nnft delete counter inet fw4 $(fwname forward 4 10) 2>/dev/null; true"},
		"a policy of drop is the family's last rule":                 {body("policy"), "fwinit; fwset forward 99999 6 drop 'meta nfproto ipv6'"},
		"one of accept is that rule gone":                            {body("policy_off"), "fwinit; fwset output 99999 4 || exit 1\n"},
	} {
		if !strings.Contains(c.in, c.want) {
			t.Errorf("%s: no %q in\n%s", name, c.want, c.in)
		}
	}
	for name, want := range map[string]string{
		"fw4 includes a file per chain at its head":   `uci set firewall.$s.position=chain-prepend; uci set firewall.$s.chain=$c`,
		"and the counters ahead of the chains":        `if [ $c = objects ]; then uci set firewall.$s.position=table-prepend`,
		"the rules go in by number, then family":      `sort -n -k1,1 -k2,2 $fw/$c | while read -r n f v m; do`,
		"each with a counter of its own and its name": `echo "$m counter name \"$o\" $v comment \"kubendt-$f-${o##*_}\""`,
		"fw4 is asked before it is loaded":            `if ferr=$(fw4 check 2>&1 >/dev/null); then rm -f $fw/$1.was; /etc/init.d/firewall reload >/dev/null 2>&1; return 0; fi`,
		"a rule it will not take leaves the others":   `mv $fw/$1.was $fw/$1; fwgen; echo "the firewall did not take it: $ferr"; return 1`,
	} {
		if !strings.Contains(uciRulesLib, want) {
			t.Errorf("%s: no %q in the library", name, want)
		}
	}
	if got := nftMatch(capabilities.FirewallRule{Chain: "output", Protocol: "udp", Destination: "9.9.9.9"}); got != "meta nfproto ipv4 ip daddr 9.9.9.9 meta l4proto udp" {
		t.Errorf("a protocol with no port: %s", got)
	}

	// The three chains as nftables lists them and the counters: two numbered
	// rules and fw4's own in forward, a policy of drop for IPv6 there, and
	// nothing of ours in input or output.
	out := `== forward
table inet fw4 {
	chain forward {
		type filter hook forward priority filter; policy accept;
		iifname "wg0" oifname "eth2.20" ip saddr 10.8.0.3 tcp dport 443 ct state established,new counter name "kubendt_4_forward_10" drop comment "kubendt-4-10"
		meta nfproto ipv4 iifname "eth1" counter name "kubendt_4_forward_20" reject with icmp port-unreachable comment "kubendt-4-20"
		meta nfproto ipv6 counter name "kubendt_6_forward_policy" drop comment "kubendt-6-policy"
		ct state vmap { established : accept, related : accept } comment "!fw4: Handle forwarded flows"
		iifname "eth0" jump forward_cluster comment "!fw4: Handle cluster IPv4/IPv6 forward traffic"
	}
}
== input
table inet fw4 {
	chain input {
		type filter hook input priority filter; policy accept;
		iif "lo" accept comment "!fw4: Accept traffic from loopback"
		ip daddr 192.168.1.1 udp dport 53 counter packets 7 bytes 420 accept comment "!fw4: DNS answers"
	}
}
== output
table inet fw4 {
	chain output {
		type filter hook output priority filter; policy accept;
	}
}
== counters
table inet fw4 {
	counter kubendt_4_forward_10 {
		packets 3 bytes 252
	}
	counter kubendt_4_forward_20 {
		packets 0 bytes 0
	}
	counter kubendt_6_forward_policy {
		packets 12 bytes 960
	}
}
`
	row := func(family, chain, rule, match, action, packets, bytes string) map[string]string {
		return map[string]string{"family": family, "chain": chain, "rule": rule, "match": match, "action": action, "packets": packets, "bytes": bytes}
	}
	want := capabilities.Rows{
		row("4", "forward", "policy", "", "accept", "", ""),
		row("6", "forward", "policy", "", "drop", "12", "960"),
		row("4", "forward", "10", `iifname "wg0" oifname "eth2.20" ip saddr 10.8.0.3 tcp dport 443 ct state established,new`, "drop", "3", "252"),
		row("4", "forward", "20", `iifname "eth1"`, "reject", "0", "0"),
		row("", "forward", "", "ct state vmap { established : accept, related : accept }", "", "", ""),
		row("", "forward", "", `iifname "eth0"`, "jump forward_cluster", "", ""),
		row("4", "input", "policy", "", "accept", "", ""),
		row("6", "input", "policy", "", "accept", "", ""),
		row("", "input", "", `iif "lo"`, "accept", "", ""),
		row("", "input", "", "ip daddr 192.168.1.1 udp dport 53", "accept", "7", "420"),
		row("4", "output", "policy", "", "accept", "", ""),
		row("6", "output", "policy", "", "accept", "", ""),
	}
	got := uciFirewallRows(out)
	if !reflect.DeepEqual(got, want) {
		for i := 0; i < len(got) || i < len(want); i++ {
			var g, w map[string]string
			if i < len(got) {
				g = got[i]
			}
			if i < len(want) {
				w = want[i]
			}
			if !reflect.DeepEqual(g, w) {
				t.Errorf("row %d:\n got  %v\n want %v", i, g, w)
			}
		}
	}
	if rows := uciFirewallRows(""); len(rows) != 0 {
		t.Errorf("a firewall that does not answer: %v", rows)
	}
}
