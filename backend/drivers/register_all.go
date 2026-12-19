// pkg/drivers/register_all.go
package drivers_base

import (
	"os"

	drivers "kubendt/drivers/drivers"
	drivers_registry "kubendt/drivers/registry"
)

// ExperimentalDriversEnv, set to "true", also registers the drivers that are
// still being written. Without it they do not exist for the platform: out
// of the catalogue, and a topology that names one is refused like any
// unknown driver.
const ExperimentalDriversEnv = "KUBENDT_EXPERIMENTAL_DRIVERS"

func RegisterAllDrivers() {
	drivers_registry.Register(drivers.NewHostDriver)
	drivers_registry.Register(drivers.NewFaucetControllerDriver)
	drivers_registry.Register(drivers.NewLinuxSwitchDriver)
	drivers_registry.Register(drivers.NewOpenVSwitchDriver)
	drivers_registry.Register(drivers.NewP4SwitchDriver)
	drivers_registry.Register(drivers.NewEXOSSwitchDriver)
	drivers_registry.Register(drivers.NewLinuxRouterDriver)
	drivers_registry.Register(drivers.NewFRRRouterDriver)
	drivers_registry.Register(drivers.NewVyOSRouterDriver)
	drivers_registry.Register(drivers.NewOpenWrtRouterDriver)
	drivers_registry.Register(drivers.NewFreeRtrRouterDriver)

	if os.Getenv(ExperimentalDriversEnv) == "true" {
		registerExperimental()
	}
}

// registerExperimental registers the drivers not ready for a lab: part of
// their capabilities, no golden plan of their actions yet.
func registerExperimental() {
	drivers_registry.Register(drivers.NewXRDRouterDriver)
}
