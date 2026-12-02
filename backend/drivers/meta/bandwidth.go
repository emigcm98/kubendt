package drivers_meta

// LinkBandwidthSetter is implemented by drivers whose node reckons with the
// speed of its links, as a routing daemon's costs do. The platform tells it
// the speed a link's kind gives each interface, in kbit/s, 0 to forget it.
// Not an action: like the MTU it is the platform's and never enters the
// operation history.
type LinkBandwidthSetter interface {
	LinkBandwidthCommands(kbit map[string]int) [][]string
}
