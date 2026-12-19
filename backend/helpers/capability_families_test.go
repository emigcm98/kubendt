package helpers_test

import (
	"testing"

	"kubendt/actions"
)

// Every capability a driver lists names one of the known families, and what
// runs on any node outside the driver is the platform's.
func TestEveryCapabilityNamesAFamily(t *testing.T) {
	known := map[string]bool{}
	for _, f := range actions.Families {
		known[f.ID] = true
	}
	seen := map[string]string{}
	for _, name := range plannedDrivers {
		rank := -1
		for _, c := range actions.ForDriver(loadDriver(t, name)) {
			seen[c.ID] = c.Family.ID
			if !known[c.Family.ID] {
				t.Errorf("%s names the family %q, not one of the known ones", c.ID, c.Family.ID)
			}
			universal := len(c.Actions) > 0 && c.Actions[0].Universal
			if universal != (c.Family.ID == actions.FamilyPlatform.ID) {
				t.Errorf("%s: universal %v under the family %q", c.ID, universal, c.Family.ID)
			}
			at := 0
			for i, f := range actions.Families {
				if f.ID == c.Family.ID {
					at = i
				}
			}
			if at < rank {
				t.Errorf("%s lists %s out of its family's place", name, c.ID)
			}
			rank = at
		}
	}
	if len(seen) < 27 {
		t.Errorf("%d capabilities seen through the drivers, 27 expected at least", len(seen))
	}
}
