package capabilities

import (
	"strings"
	"testing"

	"kubendt/actions"
	"kubendt/types"
)

// isisStub answers the IS-IS methods the checks let through.
type isisStub struct{ ISISCapable }

func (isisStub) ISISOriginateDefault(level string, v6 bool) [][]string {
	return [][]string{{level}}
}
func (isisStub) ISISSetTimers(string, int, int) [][]string { return [][]string{{"timers"}} }
func (isisStub) ISISSetAuthentication(string, string, string) [][]string {
	return [][]string{{"key"}}
}
func (isisStub) ISISSetAreaAuthentication(level, _, _ string) [][]string {
	return [][]string{{level}}
}
func (isisStub) ISISRemoveAreaAuthentication(level string) [][]string {
	return [][]string{{level}}
}

func TestISISActionChecks(t *testing.T) {
	for name, tc := range map[string]struct {
		action types.ActionEntry
		want   string // a word of the error, or of the first command when it goes through
		ok     bool
	}{
		"a default, level-2 unless told": {types.ActionEntry{Type: "isis_originate_default"}, "level-2", true},
		"a default into level-1":         {types.ActionEntry{Type: "isis_originate_default", Level: "level-1", Family: "6"}, "level-1", true},
		"a default into both levels":     {types.ActionEntry{Type: "isis_originate_default", Level: "level-1-2"}, "level must be one of", false},
		"timers":                         {types.ActionEntry{Type: "isis_set_timers", Iface: "eth1", HelloInterval: 1, HelloMultiplier: 3}, "timers", true},
		"a multiplier of one":            {types.ActionEntry{Type: "isis_set_timers", Iface: "eth1", HelloInterval: 1, HelloMultiplier: 1}, "hello_multiplier must be", false},
		"a hello past ten minutes":       {types.ActionEntry{Type: "isis_set_timers", Iface: "eth1", HelloInterval: 601, HelloMultiplier: 3}, "hello_interval must be", false},
		"an interface key":               {types.ActionEntry{Type: "isis_set_authentication", Iface: "eth1", AuthType: "md5", AuthKey: "s3cret"}, "key", true},
		"a kind of key that is none":     {types.ActionEntry{Type: "isis_set_authentication", Iface: "eth1", AuthType: "sha", AuthKey: "s3cret"}, "auth_type must be one of", false},
		"a key with a space":             {types.ActionEntry{Type: "isis_set_authentication", Iface: "eth1", AuthType: "plain", AuthKey: "two words"}, "auth_key takes", false},
		"the domain's key, level-2":      {types.ActionEntry{Type: "isis_set_area_authentication", AuthType: "md5", AuthKey: "s3cret"}, "level-2", true},
		"the area's key, level-1":        {types.ActionEntry{Type: "isis_set_area_authentication", Level: "level-1", AuthType: "plain", AuthKey: "s3cret"}, "level-1", true},
		"taking the area's key away":     {types.ActionEntry{Type: "isis_remove_area_authentication", Level: "level-1"}, "level-1", true},
		"a key for both levels at once":  {types.ActionEntry{Type: "isis_set_area_authentication", Level: "level-1-2", AuthType: "md5", AuthKey: "s3cret"}, "level must be one of", false},
	} {
		d, ok := actions.Lookup(tc.action.Type)
		if !ok {
			t.Fatalf("%s: %s is not registered", name, tc.action.Type)
		}
		var cmds [][]string
		err := d.Validate(tc.action)
		if err == nil {
			cmds, err = d.Run(isisStub{}, tc.action)
		}
		switch {
		case tc.ok && (err != nil || len(cmds) == 0 || cmds[0][0] != tc.want):
			t.Errorf("%s: got %v %v, want %q", name, cmds, err, tc.want)
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: got %v, want an error with %q", name, err, tc.want)
		}
	}
}
