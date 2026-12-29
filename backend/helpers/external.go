package helpers

import (
	"errors"
	"fmt"
	"strings"

	"kubendt/settings"
	"kubendt/types"
)

// A link to the external network puts a node on an interface of its worker, so
// an admin may turn them off in a namespace. The Namespace says so itself, and
// one that says nothing has them on.
const (
	ExternalAnnotation = "kubendt/external"
	externalOn         = "on"
	externalOff        = "off"

	// ExternalEnv is what a new namespace starts with.
	ExternalEnv = "KUBENDT_EXTERNAL_LINKS"
)

func init() {
	settings.Register(settings.Setting{
		Key: ExternalEnv, Group: settings.GroupLabs, Label: "External network",
		Default: externalOn, Options: []string{externalOn, externalOff},
		Hint: "Whether the nodes of a new namespace may link to an interface of their worker. An admin turns it on or off in each one.",
		Check: func(v string) error {
			if v != "" && v != externalOn && v != externalOff {
				return fmt.Errorf("one of %s or %s, or empty", externalOn, externalOff)
			}
			return nil
		},
	})
}

// externalByDefault takes a word that is neither as off: a site only sets this
// to have it off.
func externalByDefault() bool {
	v := strings.ToLower(strings.TrimSpace(settings.Value(ExternalEnv)))
	return v == "" || v == externalOn
}

// ErrExternalRefused is what a link to the external network answers where they
// are off.
var ErrExternalRefused = errors.New("the external network is turned off in this namespace")

// CheckExternal refuses the new links of a namespace that go to the external
// network when it is off there. What runs already is not asked.
func CheckExternal(namespace string, links []types.LinkSpec) error {
	var ends []string
	for _, l := range links {
		switch externalNodeName {
		case l.PeerNode:
			ends = append(ends, l.Node+":"+l.LocalIntf)
		case l.Node:
			ends = append(ends, l.PeerNode+":"+l.PeerIntf)
		}
	}
	if len(ends) == 0 {
		return nil
	}
	access, err := ReadNamespaceAccess(namespace)
	if err != nil {
		return err
	}
	if access.External {
		return nil
	}
	verb := "links"
	if len(ends) > 1 {
		verb = "link"
	}
	return fmt.Errorf("%w and %s %s to it. An admin can turn it on", ErrExternalRefused, strings.Join(ends, ", "), verb)
}

// SetExternal turns the external network of a namespace on or off for the links
// made from then on.
func SetExternal(namespace string, on bool) error {
	var v *string
	if !on {
		off := externalOff
		v = &off
	}
	return patchNamespaceAnnotations(namespace, map[string]*string{ExternalAnnotation: v})
}
