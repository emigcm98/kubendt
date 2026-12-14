package drivers

import (
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"kubendt/actions"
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
	frr := NewFRRRouterDriver()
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
// or reads, while the bridge itself is.
func TestOpenWrtDeclinesWhatItsBridgesCannotKeep(t *testing.T) {
	d, frr := NewOpenWrtRouterDriver(), NewFRRRouterDriver()
	offered := func(driver any) map[string]bool {
		out := map[string]bool{}
		for _, c := range actions.ForDriver(driver) {
			out[c.ID] = true
		}
		return out
	}
	mine, its := offered(d), offered(frr)
	for _, c := range []string{"VLANCapable", "STPCapable"} {
		if mine[c] || !its[c] {
			t.Errorf("%s: OpenWrt offers it %v, FRR %v", c, mine[c], its[c])
		}
		delete(its, c)
	}
	if !reflect.DeepEqual(mine, its) {
		t.Errorf("beyond those two it offers another set than FRR:\n OpenWrt %v\n FRR     %v", mine, its)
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
	body := func(name string) string { return strings.TrimPrefix(scripts[name][0][2], uciFirewallLib) }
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
		"removed, its zone goes when nothing is left":         {body("disable_dnat"), `unzone "$i"; fapply`},
		"a device that went takes only the zones made for it": {body("forget_device"), `s/^firewall\.\(kubendt_[^.=]*\)=zone$/\1/p`},
		"its subinterfaces' with it":                          {body("forget_device"), `in *" $i "*|*" $i."*) ;;`},
	} {
		if !strings.Contains(c.in, c.want) {
			t.Errorf("%s: no %q in\n%s", name, c.want, c.in)
		}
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
	if got := uciNATRules("firewall.cfg01e63d=defaults\n"); len(got) != 0 {
		t.Errorf("no NAT: %v", got)
	}
}
