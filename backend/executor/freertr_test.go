package executor

import (
	"strings"
	"testing"
)

// A row that enters a mode leaves it, so the row after starts from the top,
// and what the URL would read as something else is escaped.
func TestFreeRtrConfigRequest(t *testing.T) {
	argv, err := dispatchAsFreeRtrConfig("freertr_config", NewArgsCommand([]string{
		"interface ethernet1 / ipv6 address 2001:db8::1 ffff:ffff:ffff:ffff:: / description a+b?",
		"ipv4 route v1 10.0.0.0 255.0.0.0 10.1.1.2 id 7",
	}))
	want := FreeRtrAPI + "config/interface+ethernet1/ipv6+address+2001%3Adb8%3A%3A1+ffff%3Affff%3Affff%3Affff%3A%3A/description+a%2Bb%3F/exit/ipv4+route+v1+10.0.0.0+255.0.0.0+10.1.1.2+id+7"
	if err != nil || len(argv) != 1 || argv[0] != want {
		t.Errorf("got %q (%v)\nwant %q", argv, err, want)
	}
	for name, row := range map[string]string{
		"a slash in a line": "router bgp4 1 / advertise 10.0.0.0/8",
		"an empty line":     "interface ethernet1 /  / shutdown",
	} {
		if _, err := dispatchAsFreeRtrConfig("freertr_config", NewArgsCommand([]string{row})); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestFreeRtrExecRequest(t *testing.T) {
	argv, err := dispatchAsFreeRtrExec("freertr_exec", NewArgsCommand([]string{"show", "ipv4", "route", "v1"}))
	if want := FreeRtrAPI + "exec/show+ipv4+route+v1"; err != nil || len(argv) != 1 || argv[0] != want {
		t.Errorf("got %q (%v), want %q", argv, err, want)
	}
}

// The router answers 200 to everything: what it refused is in the text.
func TestFreeRtrRefusals(t *testing.T) {
	if err := freertrRefusals("#interface loopback7 \r\n#vrf forwarding v1 \r\n#exit \r\n"); err != nil {
		t.Errorf("a reply with every line taken: %v", err)
	}
	err := freertrRefusals("#interface loopback8 \r\n#ipv4 secondary-network 8.8.8.8 255.255.255.255 \r\n% no vrf membership selected\r\nbad: ipv4 bogus 1\r\n#exit \r\n")
	want := `freeRtr refused "ipv4 secondary-network 8.8.8.8 255.255.255.255": no vrf membership selected; "ipv4 bogus 1" is no command there`
	if err == nil || err.Error() != want {
		t.Errorf("got %v\nwant %s", err, want)
	}
}

// Rows stay whole when a long list of them is split into requests.
func TestFreeRtrRequestsSplitBetweenRows(t *testing.T) {
	rows := make([]string, 400)
	for i := range rows {
		rows[i] = "interface ethernet1 / ipv4 host-static 10.0.0.9 0200.0000.0001"
	}
	requests := freertrRequests(rows)
	if len(requests) < 2 {
		t.Fatalf("400 rows went in %d request(s)", len(requests))
	}
	total := 0
	for _, r := range requests {
		total += len(r)
		argv, err := dispatchAsFreeRtrConfig("freertr_config", NewArgsCommand(r))
		if err != nil || len(argv[0]) > freertrRequestMax+len(FreeRtrAPI)+len("config/") {
			t.Fatalf("a request of %d bytes (%v)", len(argv[0]), err)
		}
		if !strings.HasSuffix(argv[0], "/exit") {
			t.Errorf("a request ends inside a row: ...%s", argv[0][len(argv[0])-40:])
		}
	}
	if total != len(rows) {
		t.Errorf("%d rows in, %d out", len(rows), total)
	}
}
