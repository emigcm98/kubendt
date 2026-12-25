// pkg/drivers/register_all.go
package drivers_base

import (
	"os"

	"kubendt/drivers/drivers/exos"
	"kubendt/drivers/drivers/faucet"
	"kubendt/drivers/drivers/freertr"
	"kubendt/drivers/drivers/frr"
	"kubendt/drivers/drivers/linuxhost"
	"kubendt/drivers/drivers/linuxrouter"
	"kubendt/drivers/drivers/linuxswitch"
	"kubendt/drivers/drivers/openwrt"
	"kubendt/drivers/drivers/ovs"
	"kubendt/drivers/drivers/p4bmv2"
	"kubendt/drivers/drivers/vyos"
	"kubendt/drivers/drivers/xrd"
	drivers_registry "kubendt/drivers/registry"
)

// ExperimentalDriversEnv, set to "true", also registers the drivers that are
// still being written. Without it they do not exist for the platform: out
// of the catalogue, and a topology that names one is refused like any
// unknown driver.
const ExperimentalDriversEnv = "KUBENDT_EXPERIMENTAL_DRIVERS"

func RegisterAllDrivers() {
	drivers_registry.Register(linuxhost.NewHostDriver)
	drivers_registry.Register(faucet.NewFaucetControllerDriver)
	drivers_registry.Register(linuxswitch.NewLinuxSwitchDriver)
	drivers_registry.Register(ovs.NewOpenVSwitchDriver)
	drivers_registry.Register(p4bmv2.NewP4SwitchDriver)
	drivers_registry.Register(exos.NewEXOSSwitchDriver)
	drivers_registry.Register(linuxrouter.NewLinuxRouterDriver)
	drivers_registry.Register(frr.NewFRRRouterDriver)
	drivers_registry.Register(vyos.NewVyOSRouterDriver)
	drivers_registry.Register(openwrt.NewOpenWrtRouterDriver)
	drivers_registry.Register(freertr.NewFreeRtrRouterDriver)
	drivers_registry.Register(xrd.NewXRDRouterDriver)

	if os.Getenv(ExperimentalDriversEnv) == "true" {
		registerExperimental()
	}
}

// registerExperimental registers the drivers not ready for a lab: part of
// their capabilities, no golden plan of their actions yet. None right now.
func registerExperimental() {}
