package helpers

import (
	"reflect"
	"strings"
	"testing"

	"kubendt/types"
)

func TestHideActionSecrets(t *testing.T) {
	a := types.ActionEntry{Type: "wg_add_peer", Iface: "wg0", PublicKey: "pub", PresharedKey: "psk", PrivateKey: "priv", Password: "pw", AuthKey: "key", AuthKeyID: 1}
	if !HideActionSecrets(&a) {
		t.Fatal("an action with secrets should say so")
	}
	if a.PresharedKey != SecretMask || a.PrivateKey != SecretMask || a.Password != SecretMask || a.AuthKey != SecretMask {
		t.Errorf("every secret should be masked: %+v", a)
	}
	if a.PublicKey != "pub" || a.Iface != "wg0" || a.AuthKeyID != 1 {
		t.Errorf("what is no secret stays: %+v", a)
	}
	plain := types.ActionEntry{Type: "replace_ip", Iface: "eth1"}
	if HideActionSecrets(&plain) || plain.Password != "" {
		t.Errorf("an action with none is left alone, with no mask where nothing was: %+v", plain)
	}
}

func TestHideHistorySecretsWorksOnACopy(t *testing.T) {
	ops := []PersistedDriverOperation{{ID: 1, Action: types.ActionEntry{Type: "bgp_add_neighbor", Password: "pw"}}}
	shown := HideHistorySecrets(ops)
	if shown[0].Action.Password != SecretMask || ops[0].Action.Password != "pw" {
		t.Errorf("the copy is masked and the rows read are not: %+v %+v", shown[0].Action, ops[0].Action)
	}
}

// A field added to an action later that reads like a secret has to be either
// masked or listed here as none, or it would be served to a viewer unnoticed.
func TestEverySecretLookingFieldIsAccountedFor(t *testing.T) {
	notSecret := map[string]bool{"auth_key_id": true, "public_key": true}
	filled := types.ActionEntry{}
	v := reflect.ValueOf(&filled).Elem()
	var suspects []string
	for i := 0; i < v.NumField(); i++ {
		tag := strings.Split(v.Type().Field(i).Tag.Get("json"), ",")[0]
		looks := false
		for _, word := range []string{"key", "password", "secret", "psk", "token", "passphrase"} {
			looks = looks || strings.Contains(tag, word)
		}
		if !looks || notSecret[tag] || v.Field(i).Kind() != reflect.String {
			continue
		}
		v.Field(i).SetString("value-of-" + tag)
		suspects = append(suspects, tag)
	}
	HideActionSecrets(&filled)
	for i := 0; i < v.NumField(); i++ {
		if s, ok := v.Field(i).Interface().(string); ok && strings.HasPrefix(s, "value-of-") {
			t.Errorf("%s reads like a secret and is not masked: mask it in HideActionSecrets or list it as none", strings.TrimPrefix(s, "value-of-"))
		}
	}
	if len(suspects) != 4 {
		t.Errorf("expected the four secrets known today, found %v", suspects)
	}
}
