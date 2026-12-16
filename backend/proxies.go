package main

import (
	"fmt"
	"net"
	"strings"
)

// trustedProxiesEnv lists whose X-Forwarded-For is believed: the UI's nginx
// and whatever proxy a site puts in front of it. The login limit counts by
// client address, so with nobody trusted every user is the proxy.
const trustedProxiesEnv = "KUBENDT_TRUSTED_PROXIES"

// privateNetworks is the default, loopback and the private ranges: where the
// UI of either install sits, and a site's own proxy more often than not.
var privateNetworks = []string{"127.0.0.0/8", "::1/128", "10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16", "100.64.0.0/10", "fc00::/7"}

// trustedProxies reads the setting: empty or "private" for the default,
// "none" for a backend reached with no proxy, or addresses and prefixes,
// "private" among them to add to the default.
func trustedProxies(value string) ([]string, error) {
	var parts []string
	for _, p := range strings.Split(value, ",") {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return privateNetworks, nil
	}
	var out []string
	for _, p := range parts {
		switch {
		case p == "none":
			if len(parts) > 1 {
				return nil, fmt.Errorf("\"none\" goes alone, got %q", value)
			}
			return nil, nil
		case p == "private":
			out = append(out, privateNetworks...)
		case net.ParseIP(p) != nil:
			out = append(out, p)
		default:
			if _, _, err := net.ParseCIDR(p); err != nil {
				return nil, fmt.Errorf("%q is not an address, a prefix, \"private\" or \"none\"", p)
			}
			out = append(out, p)
		}
	}
	return out, nil
}
