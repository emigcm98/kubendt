package executor

import "testing"

func TestVyOSConfigureOps(t *testing.T) {
	got, err := VyOSConfigureOpsJSON([]string{
		"set  protocols bgp system-as 65001",
		`set policy route-map kubendt-10-0-0-2-out rule 10 set as-path prepend "65001 65001"`,
		"delete policy route-map kubendt-10-0-0-2-in",
	})
	want := `[{"op":"set","path":["protocols","bgp","system-as","65001"]},` +
		`{"op":"set","path":["policy","route-map","kubendt-10-0-0-2-out","rule","10","set","as-path","prepend","65001 65001"]},` +
		`{"op":"delete","path":["policy","route-map","kubendt-10-0-0-2-in"]}]`
	if err != nil || got != want {
		t.Errorf("got %s (%v)\nwant %s", got, err, want)
	}
	for name, lines := range map[string][]string{
		"an open quote":      {`set policy route-map x rule 10 set as-path prepend "65001 65001`},
		"a verb alone":       {"set"},
		"an unknown verb":    {"commit now"},
		"nothing to send":    {},
		"only spaces a line": {"   "},
	} {
		if _, err := VyOSConfigureOpsJSON(lines); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The ssh path hands the lines to vbash inside $'...', where a double quote
// is a plain character and reaches the CLI as its own quoting.
func TestVyOSApplyKeepsQuotedValues(t *testing.T) {
	argv, err := dispatchAsVyOSApply("vyos_ssh_apply", Command{Kind: CommandKindArgs, Args: []string{`set policy route-map x rule 10 set as-path prepend "65001 65001"`}})
	want := `ssh_qemu /bin/vbash -s <<< $'source /opt/vyatta/etc/functions/script-template\nconfigure\nset policy route-map x rule 10 set as-path prepend "65001 65001"\ncommit\nexit'`
	if err != nil || len(argv) != 1 || argv[0] != want {
		t.Errorf("got %q (%v)\nwant %q", argv, err, want)
	}
}
