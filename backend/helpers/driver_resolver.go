package helpers

import (
	"fmt"
	"kubendt/applog"
	drivers_meta "kubendt/drivers/meta"
	drivers_registry "kubendt/drivers/registry"
	"kubendt/types"
	"strings"
)

// FillNodeType gives a node that names only its driver the driver's type, so
// a file may name either or both, and checks the type is one of the three.
func FillNodeType(n *types.NodeSpec) error {
	if strings.TrimSpace(n.Type) == "" && strings.TrimSpace(n.Driver) != "" {
		t, ok := drivers_registry.TypeOf(n.Driver)
		if !ok {
			return fmt.Errorf("node '%s': driver %q is not registered. Valid drivers: %v", n.Name, n.Driver, drivers_registry.ValidDrivers())
		}
		n.Type = t
	}
	switch n.Type {
	case "host", "switch", "router":
		return nil
	case "":
		return fmt.Errorf("node '%s' names neither a type nor a driver", n.Name)
	}
	return fmt.Errorf("node '%s' has invalid type '%s' (expected: host|switch|router)", n.Name, n.Type)
}

// ResolveDriversForNodes resolves each request node's Driver field (assigning
// the type default when empty, validating registration and type consistency)
// and derives the runtime (Qemu flag) from the resolved driver. The runtime
// is intentionally NOT user-input: users can no longer flag a pod as qemu;
// they pick a driver and that driver declares its execution model. A
// deprecated alias is rewritten to its driver and reported as a warning.
func ResolveDriversForNodes(requestNodes []types.NodeSpec) ([]types.Warning, error) {
	var warnings []types.Warning
	for i := range requestNodes {
		if err := FillNodeType(&requestNodes[i]); err != nil {
			return nil, err
		}
		n := requestNodes[i]
		typ := n.Type

		// If no driver, assign the type default.
		if strings.TrimSpace(n.Driver) == "" {
			def, err := drivers_registry.ResolveDefaultForType(typ)
			if err != nil {
				return nil, fmt.Errorf("node %q: %v", n.Name, err)
			}
			requestNodes[i].Driver = def
		} else {
			if !drivers_registry.IsRegistered(n.Driver) {
				valid := drivers_registry.ValidDriversForType(typ)
				return nil, fmt.Errorf("node %q: driver %q not registered. Valid drivers for type=%q: %v",
					n.Name, n.Driver, n.Type, valid)
			}
			if driverType, ok := drivers_registry.TypeOf(n.Driver); ok && driverType != typ {
				validDrivers := drivers_registry.ValidDriversForType(typ)
				return nil, fmt.Errorf("node %q: driver %q is for type=%q but node is type=%q. Valid drivers: %v",
					n.Name, n.Driver, driverType, typ, validDrivers)
			}
			if canonical, deprecated := drivers_registry.Canonical(n.Driver); deprecated {
				applog.Warnf("Node %q names driver %q, a deprecated alias of %q that goes in the next version", n.Name, n.Driver, canonical)
				warnings = append(warnings, types.Warning{Node: n.Name, Kind: "driver_deprecated",
					Detail: fmt.Sprintf("driver %q is a deprecated alias of %q and goes in the next version; name %q or drop the field", n.Driver, canonical, canonical)})
				requestNodes[i].Driver = canonical
			}
		}

		// Derive the runtime from the resolved driver. Drivers that don't
		// implement RuntimeProvider default to native execution.
		requestNodes[i].Qemu = false
		requestNodes[i].GuestDataplane = false
		if inst, err := drivers_registry.NewByName(requestNodes[i].Driver); err == nil {
			requestNodes[i].Qemu = drivers_meta.IsGuestVM(inst)
			requestNodes[i].GuestDataplane = drivers_meta.IsGuest(inst) && !requestNodes[i].Qemu
			if w := untestedImage(n.Name, n.Image, requestNodes[i].Driver, inst); w != nil {
				warnings = append(warnings, *w)
			}
			if w := missingImage(requestNodes[i]); w != nil {
				warnings = append(warnings, *w)
			}
		}
	}
	return warnings, nil
}

// untestedImage is the warning for a node whose image is not one its driver
// was tried with; nil when the driver lists none or the image is known.
func untestedImage(node, image, driver string, inst any) *types.Warning {
	kp, ok := inst.(drivers_meta.KnownImagesProvider)
	if !ok || image == "" {
		return nil
	}
	known := kp.KnownImages()
	if len(known) == 0 || ImageKnown(known, image) {
		return nil
	}
	applog.Warnf("Node %q runs %q, not an image %s was tried with", node, image, driver)
	return &types.Warning{Node: node, Kind: "image_untested",
		Detail: fmt.Sprintf("image %q is not one %s was tried with (%s); it may work, nothing was checked on it", image, driver, strings.Join(known, ", "))}
}
