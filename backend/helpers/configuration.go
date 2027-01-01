package helpers

import (
	"errors"
	"fmt"
	"strings"

	"kubendt/types"
)

// Configuring a node through KubeNDT, a driver's actions or a command run as
// given, may be turned off in a namespace by its owner: a lab worked on the
// nodes' own command lines. The Namespace says so itself, and one that says
// nothing has it on.
const (
	ConfigurationAnnotation = "kubendt/configuration"
	configurationOff        = "off"
)

// ErrConfigurationOff is what configuring a node answers where it is off.
var ErrConfigurationOff = errors.New("configuring through KubeNDT is turned off in this namespace")

// staysWhenOff are the actions that work on a lab without configuring it: an
// interface taken down or brought up, and its shaping.
var staysWhenOff = map[string]bool{"link_up": true, "link_down": true, "add_qdisc": true, "del_qdisc": true}

// ConfigurationOn says whether the nodes of a namespace may be configured
// through KubeNDT.
func ConfigurationOn(namespace string) (bool, error) {
	access, err := ReadNamespaceAccess(namespace)
	if err != nil {
		return false, err
	}
	return access.Configuration, nil
}

// CheckConfiguration refuses the actions that configure a node in a namespace
// where that is off. What was applied before stays.
func CheckConfiguration(namespace string, targets []types.PodConfig) error {
	var asked []string
	seen := map[string]bool{}
	for _, t := range targets {
		for _, a := range t.Actions {
			if !staysWhenOff[a.Type] && !seen[a.Type] {
				seen[a.Type] = true
				asked = append(asked, a.Type)
			}
		}
	}
	if len(asked) == 0 {
		return nil
	}
	on, err := ConfigurationOn(namespace)
	if err != nil || on {
		return err
	}
	verb := "configure"
	if len(asked) == 1 {
		verb = "configures"
	}
	// A whole file of them is not read out.
	if len(asked) > 3 {
		asked = append(asked[:3], fmt.Sprintf("%d more", len(asked)-3))
	}
	return fmt.Errorf("%w: %s %s a node. Its owner can turn it on", ErrConfigurationOff, andList(asked), verb)
}

func andList(words []string) string {
	if len(words) < 2 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// SetConfiguration turns configuring through KubeNDT on or off in a namespace,
// for what is asked from then on.
func SetConfiguration(namespace string, on bool) error {
	var v *string
	if !on {
		off := configurationOff
		v = &off
	}
	return patchNamespaceAnnotations(namespace, map[string]*string{ConfigurationAnnotation: v})
}
