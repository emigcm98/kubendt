package helpers

import "kubendt/types"

// SecretMask stands where a secret is not shown to an account that may only
// look at a lab.
const SecretMask = "********"

// HideActionSecrets masks the secrets an action carries: an OSPF or RIP key,
// a BGP password, WireGuard's keys. It says whether there was any.
func HideActionSecrets(a *types.ActionEntry) bool {
	hidden := false
	for _, field := range []*string{&a.AuthKey, &a.Password, &a.PrivateKey, &a.PresharedKey} {
		if *field != "" {
			*field = SecretMask
			hidden = true
		}
	}
	return hidden
}

// HideHistorySecrets is the history with its actions' secrets masked, on a
// copy: the rows read from the store are left as they are.
func HideHistorySecrets(ops []PersistedDriverOperation) []PersistedDriverOperation {
	out := make([]PersistedDriverOperation, len(ops))
	copy(out, ops)
	for i := range out {
		HideActionSecrets(&out[i].Action)
	}
	return out
}

// HideConfigSecrets masks the secrets of every action of a configuration.
func HideConfigSecrets(conf *types.ConfigureNetworkRequest) {
	for t := range conf.Targets {
		for a := range conf.Targets[t].Actions {
			HideActionSecrets(&conf.Targets[t].Actions[a])
		}
	}
}
