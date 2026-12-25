package executor

import (
	"encoding/base64"
	"os"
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
	words := strings.Fields(argv[0])
	if len(words) != 7 || words[0] != "echo" || strings.Join(words[2:], " ") != "| base64 -d | /usr/local/bin/kubendt-apply" {
		t.Fatalf("the command: %s", argv[0])
	}
	// Nothing of a row reaches the shell as written.
	file, err := base64.StdEncoding.DecodeString(words[1])
	if err != nil || string(file) != xrConfigFile(rows) {
		t.Errorf("the lines sent are %q (%v)", file, err)
	}
	if _, err := dispatchAsXRApply(XRApplyExecutorName, Command{Kind: CommandKindLine, Line: "hostname x1"}); err == nil {
		t.Error("a line was taken for rows of configuration")
	}
}

// The commit goes through a program of the node image, by the path its
// Dockerfile installs it at.
func TestXRApplyRunsWhatTheImageInstalls(t *testing.T) {
	dockerfile, err := os.ReadFile("../../deploy/custom_images/xrd/Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	argv, _ := dispatchAsXRApply(XRApplyExecutorName, Command{Kind: CommandKindArgs, Args: []string{"hostname x1"}})
	program := argv[0][strings.LastIndex(argv[0], " ")+1:]
	if !strings.Contains(string(dockerfile), "apply.sh "+program+"\n") {
		t.Errorf("the Dockerfile installs nothing at %s", program)
	}
}

// What the image's gNMI client printed for each, on a router of the lab.
func TestXRRefusalSaysTheLineAndTheReason(t *testing.T) {
	const head = `target "127.0.0.1:57400" set request failed: target "127.0.0.1:57400" SetRequest failed: rpc error: code = Internal desc = `
	const tail = "\n\nError: one or more requests failed\n"
	const syntax = head + `{
 "cisco-grpc:errors": {
  "error": [
   {
    "error-type": "application",
    "error-tag": "operation-failed",
    "error-severity": "error",
    "error-message": "\n!! SYNTAX/AUTHORIZATION ERRORS: This configuration failed due to\n!! one or more of the following reasons:\n!!  - the entered commands do not exist,\n!!  - the entered commands have errors in their syntax,\n!!  - the software packages containing the commands are not active,\n!!  - the current user is not a member of a task-group that has \n!!    permissions to use the commands.\n\nrouter static address-family ipv4 unicast 10.99.0.0/24 bogus-word\n\n"
   }
  ]
 }
}` + tail
	const semantic = head + `{ "cisco-grpc:errors": {  "error": [   {    "error-type": "application",    "error-tag": "operation-failed",    "error-severity": "error",    "error-message": "'ipv4-ma' detected the 'warning' condition 'Invalid host address or mask'"   }  ] }}` + tail
	for name, c := range map[string]struct{ output, want string }{
		"a line it cannot read":     {syntax, `XRd did not take "router static address-family ipv4 unicast 10.99.0.0/24 bogus-word"`},
		"a line it reads and fails": {semantic, `XRd refused the commit: 'ipv4-ma' detected the 'warning' condition 'Invalid host address or mask'`},
	} {
		err := xrRefusal(c.output)
		if err == nil || err.Error() != c.want {
			t.Errorf("%s:\n got %v\nwant %s", name, err, c.want)
		}
	}
	// A failure that is not the router's word on the lines is left as it came.
	for _, output := range []string{
		"",
		`target "127.0.0.1:57400", capabilities request failed: "127.0.0.1:57400" CapabilitiesRequest failed: rpc error: code = Unauthenticated desc = authentication failed`,
		`target "127.0.0.1:57400" set request failed: rpc error: code = Unavailable desc = connection error: desc = "transport: Error while dialing: dial tcp 127.0.0.1:57400: connect: connection refused"`,
		"error: unable to upgrade connection: container not found\n",
	} {
		if err := xrRefusal(output); err != nil {
			t.Errorf("%q is no refusal: %v", output, err)
		}
	}
}
