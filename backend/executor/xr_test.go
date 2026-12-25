package executor

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestXRConfigFileStartsEachRowFromTheTop(t *testing.T) {
	got := xrConfigFile([]string{"interface GigabitEthernet0/0/0/1 shutdown", "route-policy PASS\n  pass\nend-policy\n"})
	want := "interface GigabitEthernet0/0/0/1 shutdown\nroot\nroute-policy PASS\n  pass\nend-policy\nroot\n"
	if got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestXRApplySendsOneCommit(t *testing.T) {
	rows := []string{"hostname x1", `interface Loopback0 description "it's $HOME"`}
	argv, err := dispatchAsXRApply(XRApplyExecutorName, Command{Kind: CommandKindArgs, Args: rows})
	if err != nil || len(argv) != 1 {
		t.Fatalf("argv %v, err %v", argv, err)
	}
	m := strings.Fields(argv[0])
	var file []byte
	for i, word := range m {
		if word == "echo" && i+1 < len(m) {
			file, err = base64.StdEncoding.DecodeString(m[i+1])
		}
	}
	if err != nil || string(file) != xrConfigFile(rows) {
		t.Errorf("the file sent is %q (%v)", file, err)
	}
	// Nothing of a row reaches the shell as written.
	if strings.Contains(argv[0], "$HOME") || strings.Count(argv[0], "xrapply $f") != 1 {
		t.Errorf("the script: %s", argv[0])
	}
	if _, err := dispatchAsXRApply(XRApplyExecutorName, Command{Kind: CommandKindLine, Line: "hostname x1"}); err == nil {
		t.Error("a line was taken for rows of configuration")
	}
}

// What the image's helper printed for each, on a router of the lab.
func TestXRRefusalSaysTheLineAndTheReason(t *testing.T) {
	const syntax = `!! SYNTAX/AUTHORIZATION ERRORS: This configuration failed due to
!! one or more of the following reasons:
!!  - the entered commands do not exist,
!!  - the entered commands have errors in their syntax,
!!  - the software packages containing the commands are not active,
!!  - the current user is not a member of a task-group that has 
!!    permissions to use the commands.

router static address-family ipv4 unicast 10.77.0.0/24 bogus-word

command terminated with exit code 1
`
	const semantic = `!! SEMANTIC ERRORS: This configuration was rejected by 
!! the system due to semantic errors. The individual 
!! errors with each failed configuration command can be 
!! found below.


interface Loopback21
 ipv4 address 127.0.0.1 255.0.0.0
!!% 'ipv4-ma' detected the 'warning' condition 'Invalid host address or mask'
!
end

`
	const block = `!! SEMANTIC ERRORS: This configuration was rejected by 
!! the system due to semantic errors. The individual 
!! errors with each failed configuration command can be 
!! found below.


router bgp 65002
!!% The instance name is used already: asn 0.65001 inst-name default
 bgp router-id 10.0.0.1
!!% The instance name is used already: asn 0.65001 inst-name default
!
end
`
	const unseen = "Configuration failed due to verify/apply errors cannot be displayed.\nError - 'No such file or directory'\n"
	for name, c := range map[string]struct{ output, want string }{
		"a line it cannot read":     {syntax, `XRd did not take "router static address-family ipv4 unicast 10.77.0.0/24 bogus-word"`},
		"a line it reads and fails": {semantic, `XRd did not take "interface Loopback21 ipv4 address 127.0.0.1 255.0.0.0": 'ipv4-ma' detected the 'warning' condition 'Invalid host address or mask'`},
		"a block with one reason":   {block, `XRd did not take "router bgp 65002; router bgp 65002 bgp router-id 10.0.0.1": The instance name is used already: asn 0.65001 inst-name default`},
		"a failure it cannot show":  {unseen, "XRd refused part of the commit and could not show which lines"},
	} {
		err := xrRefusal(c.output)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s:\n got %v\nwant %s", name, err, c.want)
		}
	}
	// A failure that is not the router's is left as it came.
	for _, output := range []string{"\n!\n", "error: unable to upgrade connection: container not found\n"} {
		if err := xrRefusal(output); err != nil {
			t.Errorf("%q is no refusal: %v", output, err)
		}
	}
}
