package auth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

func ssoStore(t *testing.T) {
	t.Helper()
	fakeCluster(t, true)
	t.Setenv("KUBENDT_ADMIN_PASSWORD", "pw")
	if err := Init(); err != nil {
		t.Fatal(err)
	}
	prevCost := passwordCost
	passwordCost = 4
	t.Cleanup(func() { passwordCost = prevCost })
}

// providerOn sets a provider up as far as the settings go, with no issuer
// behind it.
func providerOn(t *testing.T) {
	t.Helper()
	t.Setenv(oidcEnabledKey, "true")
	t.Setenv(oidcIssuerKey, "https://idp.example.org/application/o/kubendt/")
	t.Setenv(oidcClientIDKey, "kubendt")
	t.Setenv(oidcSecretKey, "the-secret")
	t.Setenv(oidcRedirectKey, "https://kubendt.example.org/api/auth/sso/callback")
}

// Who the provider signs in becomes an account of ours by its name alone,
// and never one that has a password here.
func TestProviderAccountRules(t *testing.T) {
	ssoStore(t)
	open := OIDCConfig{}

	p, err := signInFromProvider(open, "sub-bob", "bob", nil)
	if err != nil || p.Identity != "bob" || p.Role != RoleUser || p.Method != "sso" {
		t.Fatalf("a first sign-in makes a plain user: %+v %v", p, err)
	}
	if u, ok := GetUser("bob"); !ok || u.Source != SourceOIDC || u.CanCreateNamespaces {
		t.Errorf("the account made: %+v", u)
	}
	if _, ok := Authenticate("bob", ""); ok {
		t.Error("an account of the provider signed in with a password")
	}
	if _, err := signInFromProvider(open, "sub-bob", "bob", nil); err != nil {
		t.Errorf("the same identity again: %v", err)
	}
	if _, err := signInFromProvider(open, "sub-somebody-else", "bob", nil); !errors.Is(err, ErrSSOOther) {
		t.Errorf("another identity under the name: %v", err)
	}

	if _, err := CreateUser(owner(), "carla", "Correct-horse-9", RoleUser, false, [3]int{}); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]error{"carla": ErrSSOLocal, OwnerAccount: ErrSSOLocal, "Erin.Smith": ErrSSOBadName, "erin@example.org": ErrSSOBadName, "": errSSONoUsername} {
		if _, err := signInFromProvider(open, "sub-x", name, nil); !errors.Is(err, want) {
			t.Errorf("%q: got %v, want %v", name, err, want)
		}
	}
	if _, ok := GetUser("erin-smith"); ok {
		t.Error("a name was folded into another")
	}

	off := true
	if err := UpdateUser(owner(), "bob", UserPatch{Disabled: &off}); err != nil {
		t.Fatal(err)
	}
	if _, err := signInFromProvider(open, "sub-bob", "bob", nil); !errors.Is(err, ErrSSODisabled) {
		t.Errorf("a disabled account: %v", err)
	}
}

// With groups named, the provider decides who signs in and who is an admin,
// at every sign-in, and the role is not changed here meanwhile.
func TestProviderGroupsDecide(t *testing.T) {
	ssoStore(t)
	groups := OIDCConfig{AccessGroup: "kubendt", AdminGroup: "kubendt-admins"}
	providerOn(t)
	t.Setenv(oidcAdminGroup, "kubendt-admins")

	for name, member := range map[string][]string{"carol": nil, "dave": {"kubendt-admins"}} {
		if _, err := signInFromProvider(groups, "sub-"+name, name, member); !errors.Is(err, ErrSSONotMember) {
			t.Errorf("%s, outside the group that may sign in: %v", name, err)
		}
		if _, ok := GetUser(name); ok {
			t.Errorf("%s got an account", name)
		}
	}
	p, err := signInFromProvider(groups, "sub-alice", "alice", []string{"staff", "kubendt", "kubendt-admins"})
	if err != nil || p.Role != RoleAdmin {
		t.Fatalf("a member of both groups is an admin: %+v %v", p, err)
	}
	p, err = signInFromProvider(groups, "sub-bob", "bob", []string{"kubendt"})
	if err != nil || p.Role != RoleUser {
		t.Fatalf("a member of the first alone is a user: %+v %v", p, err)
	}

	admin := RoleAdmin
	if err := UpdateUser(owner(), "bob", UserPatch{Role: &admin}); !errors.Is(err, ErrRoleProvider) {
		t.Errorf("the role changed here while the provider decides it: %v", err)
	}
	// Out of the admins' group at the provider, a user at the next sign-in.
	p, err = signInFromProvider(groups, "sub-alice", "alice", []string{"kubendt"})
	if err != nil || p.Role != RoleUser {
		t.Fatalf("alice after leaving the admins: %+v %v", p, err)
	}
	if u, _ := GetUser("alice"); u.Role != RoleUser {
		t.Errorf("her record: %+v", u)
	}
	if _, err := signInFromProvider(groups, "sub-alice", "alice", nil); !errors.Is(err, ErrSSONotMember) {
		t.Errorf("alice after leaving both: %v", err)
	}

	// An account made for the provider, or moved to it, is a user until its
	// groups say otherwise.
	if err := CreateProviderUser(owner(), "eve", RoleAdmin, false, [3]int{}); !errors.Is(err, ErrRoleProvider) {
		t.Errorf("an admin made here for the provider: %v", err)
	}
	if _, err := CreateUser(owner(), "carla", "Correct-horse-9", RoleAdmin, false, [3]int{}); err != nil {
		t.Fatal(err)
	}
	oidcSource := SourceOIDC
	if err := UpdateUser(owner(), "carla", UserPatch{Role: &admin, Source: &oidcSource}); err != nil {
		t.Fatalf("an admin moved to the provider, her role named as it was: %v", err)
	}
	if u, _ := GetUser("carla"); u.Role != RoleUser || u.Source != SourceOIDC {
		t.Errorf("moved, she waits for her groups as a user: %+v", u)
	}
	if _, err := CreateUser(owner(), "dana", "Correct-horse-9", RoleUser, false, [3]int{}); err != nil {
		t.Fatal(err)
	}
	if err := UpdateUser(owner(), "dana", UserPatch{Role: &admin, Source: &oidcSource}); !errors.Is(err, ErrRoleProvider) {
		t.Errorf("a role given on the way to the provider: %v", err)
	}

	// Switched off the provider gives no role, so the account's own stands.
	t.Setenv(oidcEnabledKey, "false")
	if err := UpdateUser(owner(), "bob", UserPatch{Role: &admin}); err != nil {
		t.Errorf("the provider off, the role changed here: %v", err)
	}
	user := RoleUser
	if err := UpdateUser(owner(), "bob", UserPatch{Role: &user}); err != nil {
		t.Fatal(err)
	}
	t.Setenv(oidcEnabledKey, "true")

	// With no admins' group the role is the account's own again.
	t.Setenv(oidcAdminGroup, "")
	if err := UpdateUser(owner(), "bob", UserPatch{Role: &admin}); err != nil {
		t.Fatalf("the role kept in KubeNDT: %v", err)
	}
	if p, err := signInFromProvider(OIDCConfig{AccessGroup: "kubendt"}, "sub-bob", "bob", []string{"kubendt"}); err != nil || p.Role != RoleAdmin {
		t.Errorf("bob keeps the role given here: %+v %v", p, err)
	}
}

// An account moves between a password here and the provider by an admin's
// hand, and has one way in at a time.
func TestAccountMovesBetweenPasswordAndProvider(t *testing.T) {
	ssoStore(t)
	if _, err := CreateUser(owner(), "carla", "Correct-horse-9", RoleUser, true, [3]int{}); err != nil {
		t.Fatal(err)
	}
	// An account of two minutes ago with a session of one: the cut is by
	// the second.
	mu.Lock()
	aged := *users["carla"]
	aged.SessionsValidAfter = nowUnix() - 120
	users["carla"] = &aged
	mu.Unlock()
	if err := writeUser(&aged); err != nil {
		t.Fatal(err)
	}
	session, _ := signSession(sessionClaims{Identity: "carla", IssuedAt: nowUnix() - 60, SeenAt: nowUnix() - 60})
	if _, _, ok := ValidateSession(session); !ok {
		t.Fatal("her session before the move")
	}
	token, err := CreateAPIToken("carla", "her-script", 0)
	if err != nil {
		t.Fatal(err)
	}
	oidcSource, localSource := SourceOIDC, SourceLocal
	if err := UpdateUser(owner(), "carla", UserPatch{Source: &oidcSource}); err != nil {
		t.Fatal(err)
	}
	if _, ok := Authenticate("carla", "Correct-horse-9"); ok {
		t.Error("her password still signs in")
	}
	if _, ok := ValidateAPIToken(token); ok {
		t.Error("a token of before the move still acts as her")
	}
	if _, _, ok := ValidateSession(session); ok {
		t.Error("a session of before the move still counts")
	}
	if u, _ := GetUser("carla"); u.Source != SourceOIDC || !u.CanCreateNamespaces || u.MustChangePassword {
		t.Errorf("moved to the provider, the rest kept: %+v", u)
	}
	if p, err := signInFromProvider(OIDCConfig{}, "sub-carla", "carla", nil); err != nil || p.Identity != "carla" {
		t.Fatalf("she signs in with the provider: %+v %v", p, err)
	}
	if _, err := ResetPassword(owner(), "carla", ""); !errors.Is(err, ErrNoPassword) {
		t.Errorf("a password for an account of the provider: %v", err)
	}
	if err := ChangePassword("carla", "", "Another-horse-10"); !errors.Is(err, ErrNoPassword) {
		t.Errorf("she changes a password she has not: %v", err)
	}
	bad := "ldap"
	if err := UpdateUser(owner(), "carla", UserPatch{Source: &bad}); !errors.Is(err, ErrBadSource) {
		t.Errorf("an unknown source: %v", err)
	}
	if err := UpdateUser(owner(), OwnerAccount, UserPatch{Source: &oidcSource}); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("the owner moved to the provider: %v", err)
	}

	token, err = CreateAPIToken("carla", "from-the-provider", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := UpdateUser(owner(), "carla", UserPatch{Source: &localSource}); err != nil {
		t.Fatal(err)
	}
	if _, ok := ValidateAPIToken(token); ok {
		t.Error("a token of the provider's days still acts as her")
	}
	if _, err := signInFromProvider(OIDCConfig{}, "sub-carla", "carla", nil); !errors.Is(err, ErrSSOLocal) {
		t.Errorf("back to a password, the provider still signs her in: %v", err)
	}
	generated, err := ResetPassword(owner(), "carla", "")
	if err != nil || generated == "" {
		t.Fatalf("a password for her again: %q %v", generated, err)
	}
	if _, ok := Authenticate("carla", generated); !ok {
		t.Error("the new password does not sign in")
	}
}

// An account made ahead of its first sign-in has no password, and whoever
// the provider signs in under its name finds it as it was left.
func TestAccountMadeAheadOfItsSignIn(t *testing.T) {
	ssoStore(t)
	if err := CreateProviderUser(owner(), "bob", RoleUser, true, [3]int{2, 0, 0}); err != nil {
		t.Fatal(err)
	}
	if err := CreateProviderUser(owner(), "bob", RoleUser, false, [3]int{}); !errors.Is(err, ErrUserExists) {
		t.Errorf("made twice: %v", err)
	}
	admin := &Principal{Identity: "ada", Role: RoleAdmin, Roles: []string{RoleAdmin}}
	if err := CreateProviderUser(admin, "eve", RoleAdmin, false, [3]int{}); !errors.Is(err, ErrNotAllowed) {
		t.Errorf("an admin made by an admin: %v", err)
	}
	if _, ok := Authenticate("bob", ""); ok {
		t.Error("it signs in with no password")
	}
	p, err := signInFromProvider(OIDCConfig{}, "sub-bob", "bob", nil)
	if err != nil || p.Identity != "bob" {
		t.Fatalf("its first sign-in: %+v %v", p, err)
	}
	if u, _ := GetUser("bob"); !u.CanCreateNamespaces || u.QuotaNamespaces != 2 || u.Source != SourceOIDC || u.MustChangePassword {
		t.Errorf("what it was given is kept: %+v", u)
	}
	if _, err := signInFromProvider(OIDCConfig{}, "sub-other", "bob", nil); !errors.Is(err, ErrSSOOther) {
		t.Errorf("another identity after the first: %v", err)
	}
}

// A name used again is another account: nothing of who had it before, a
// session least of all, is the new one's.
func TestANameUsedAgainStartsClean(t *testing.T) {
	ssoStore(t)
	if _, err := CreateUser(owner(), "bob", "Correct-horse-9", RoleUser, false, [3]int{}); err != nil {
		t.Fatal(err)
	}
	old, _ := signSession(sessionClaims{Identity: "bob", IssuedAt: nowUnix() - 60, SeenAt: nowUnix() - 60})
	if err := DeleteUser(owner(), "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := signInFromProvider(OIDCConfig{}, "sub-bob", "bob", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := ValidateSession(old); ok {
		t.Error("a session of the deleted account is the provider's bob's")
	}
	fresh, _ := CreateSession("bob")
	if _, _, ok := ValidateSession(fresh); !ok {
		t.Error("his own session does not count")
	}

	if err := DeleteUser(owner(), "bob"); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateUser(owner(), "bob", "Correct-horse-9", RoleUser, false, [3]int{}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := ValidateSession(old); ok {
		t.Error("a session of the deleted account is the new local bob's")
	}

	// And an account is made once: a second making leaves the first as it was.
	if err := createUser(&userRecord{Name: "bob", Role: RoleAdmin, Source: SourceOIDC}); !errors.Is(err, ErrUserExists) {
		t.Errorf("made over an account that is there: %v", err)
	}
	if err := reloadStore(); err != nil {
		t.Fatal(err)
	}
	if u, _ := GetUser("bob"); u.Role != RoleUser || u.Source != SourceLocal {
		t.Errorf("the account that was there: %+v", u)
	}
}

// A password is changed on what the cluster has now: an account another
// backend moved to the provider does not get one back from an older copy.
func TestPasswordChangeReadsTheAccountAnew(t *testing.T) {
	ssoStore(t)
	if _, err := CreateUser(owner(), "gina", "Correct-horse-9", RoleUser, false, [3]int{}); err != nil {
		t.Fatal(err)
	}
	mu.RLock()
	moved := *users["gina"]
	mu.RUnlock()
	// As another backend would leave it, this one's copy still the old.
	moved.Source, moved.Hash = SourceOIDC, ""
	if err := writeUser(&moved); err != nil {
		t.Fatal(err)
	}
	if err := ChangePassword("gina", "Correct-horse-9", "Another-horse-10"); !errors.Is(err, ErrNoPassword) {
		t.Errorf("a password changed from a copy of before the move: %v", err)
	}
	if _, ok := Authenticate("gina", "Another-horse-10"); ok {
		t.Error("she signs in with a password again")
	}
}

func TestSSOStateIsSealed(t *testing.T) {
	ssoStore(t)
	st := SSOState{State: "s", Nonce: "n", Verifier: "v", Return: "http://localhost:3000", At: nowUnix()}
	raw, err := SealSSOState(st)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := OpenSSOState(raw); !ok || got != st {
		t.Errorf("round trip: %+v %v", got, ok)
	}
	if _, ok := OpenSSOState(raw[:len(raw)-3] + "abc"); ok {
		t.Error("a state with another signature opened")
	}
	if _, ok := OpenSSOState(""); ok {
		t.Error("no state opened")
	}
	st.At = time.Now().Add(-ssoStateLife - time.Minute).Unix()
	old, _ := SealSSOState(st)
	if _, ok := OpenSSOState(old); ok {
		t.Error("a state too old opened")
	}
	// A session's cookie is no state, though the same key signs both.
	session, _ := CreateSession(OwnerAccount)
	if _, ok := OpenSSOState(session); ok {
		t.Error("a session opened as a state")
	}
}

// fakeProvider is an OpenID Connect issuer as far as a sign-in goes: its
// discovery, its keys and a token endpoint that answers one code with an ID
// token of the claims given, checking the PKCE verifier against the
// challenge the sign-in started with.
type fakeProvider struct {
	server    *httptest.Server
	key       *rsa.PrivateKey
	signWith  *rsa.PrivateKey
	challenge string
	claims    map[string]any
}

func newFakeProvider(t *testing.T) *fakeProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeProvider{key: key, signWith: key}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer": f.server.URL, "authorization_endpoint": f.server.URL + "/authorize", "token_endpoint": f.server.URL + "/token",
			"jwks_uri": f.server.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &f.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		sum := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if r.Form.Get("code") != "the-code" || base64.RawURLEncoding.EncodeToString(sum[:]) != f.challenge {
			http.Error(w, `{"error":"invalid_grant"}`, http.StatusBadRequest)
			return
		}
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: jose.JSONWebKey{Key: f.signWith, KeyID: "k1"}}, (&jose.SignerOptions{}).WithType("JWT"))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		payload, _ := json.Marshal(f.claims)
		signed, _ := signer.Sign(payload)
		token, _ := signed.CompactSerialize()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 300, "id_token": token})
	})
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	oidcMu.Lock()
	oidcLast = nil
	oidcMu.Unlock()
	t.Setenv(oidcEnabledKey, "true")
	t.Setenv(oidcIssuerKey, f.server.URL)
	t.Setenv(oidcClientIDKey, "kubendt")
	t.Setenv(oidcSecretKey, "the-secret")
	t.Setenv(oidcRedirectKey, "http://localhost:8080/auth/sso/callback")
	return f
}

// start begins a sign-in and has the provider answer it as username.
func (f *fakeProvider) start(t *testing.T, username string, groups []string) SSOState {
	t.Helper()
	target, st, err := SSOStart(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("state") != st.State || q.Get("nonce") != st.Nonce || q.Get("code_challenge_method") != "S256" || q.Get("client_id") != "kubendt" ||
		q.Get("redirect_uri") != "http://localhost:8080/auth/sso/callback" || q.Get("scope") != "openid profile email" {
		t.Fatalf("the address the browser is sent to: %s", target)
	}
	f.challenge = q.Get("code_challenge")
	now := time.Now().Unix()
	f.claims = map[string]any{"iss": f.server.URL, "aud": "kubendt", "sub": "sub-" + username, "iat": now, "exp": now + 300,
		"nonce": st.Nonce, "preferred_username": username, "groups": groups}
	return st
}

func TestSSORoundTrip(t *testing.T) {
	ssoStore(t)
	f := newFakeProvider(t)
	ctx := context.Background()

	st := f.start(t, "alice", []string{"kubendt"})
	p, err := SSOFinish(ctx, "the-code", st)
	if err != nil || p.Identity != "alice" || p.Role != RoleUser {
		t.Fatalf("a sign-in: %+v %v", p, err)
	}

	// The groups decide once they are named.
	t.Setenv(oidcAccessGroup, "kubendt")
	t.Setenv(oidcAdminGroup, "kubendt-admins")
	st = f.start(t, "alice", []string{"kubendt", "kubendt-admins"})
	if p, err := SSOFinish(ctx, "the-code", st); err != nil || p.Role != RoleAdmin {
		t.Fatalf("an admin by her group: %+v %v", p, err)
	}
	st = f.start(t, "carol", []string{"students"})
	if _, err := SSOFinish(ctx, "the-code", st); !errors.Is(err, ErrSSONotMember) {
		t.Errorf("outside the group: %v", err)
	}

	// An answer to another sign-in, a code that is not the provider's, a
	// token for another application and one signed by somebody else.
	st = f.start(t, "alice", []string{"kubendt"})
	other := st
	other.Nonce = "another"
	if _, err := SSOFinish(ctx, "the-code", other); !errors.Is(err, ErrSSOState) {
		t.Errorf("another sign-in's nonce: %v", err)
	}
	if _, err := SSOFinish(ctx, "a-guess", st); err == nil {
		t.Error("a code the provider never gave")
	}
	other = st
	other.Verifier = "not-the-one-this-sign-in-started-with-0123456789"
	if _, err := SSOFinish(ctx, "the-code", other); err == nil {
		t.Error("a verifier that is not this sign-in's")
	}
	st = f.start(t, "alice", []string{"kubendt"})
	f.claims["aud"] = "another-application"
	if _, err := SSOFinish(ctx, "the-code", st); err == nil {
		t.Error("a token for another application")
	}
	st = f.start(t, "alice", []string{"kubendt"})
	f.signWith, _ = rsa.GenerateKey(rand.Reader, 2048)
	if _, err := SSOFinish(ctx, "the-code", st); err == nil {
		t.Error("a token signed with a key that is not the provider's")
	}
	f.signWith = f.key
	st = f.start(t, "alice", []string{"kubendt"})
	f.claims["exp"] = time.Now().Add(-time.Hour).Unix()
	if _, err := SSOFinish(ctx, "the-code", st); err == nil {
		t.Error("a token that has expired")
	}

	// Switched off, or short of a setting, nothing starts.
	t.Setenv(oidcEnabledKey, "false")
	if _, _, err := SSOStart(ctx, ""); !errors.Is(err, ErrSSOOff) {
		t.Errorf("switched off: %v", err)
	}
	t.Setenv(oidcEnabledKey, "true")
	t.Setenv(oidcSecretKey, "")
	if _, _, err := SSOStart(ctx, ""); !errors.Is(err, ErrSSOOff) {
		t.Errorf("with no secret: %v", err)
	}
	if got := OIDC().Missing(); len(got) != 1 || got[0] != oidcSecretKey {
		t.Errorf("what is missing: %v", got)
	}
}

// A refusal by the group says, for the log, what the provider did send.
func TestRefusalNamesTheGroupsSent(t *testing.T) {
	ssoStore(t)
	c := OIDCConfig{AccessGroup: "kubendt-users", GroupsClaim: "groups"}
	_, err := signInFromProvider(c, "sub-bob", "bob", []string{"staff", "Kubendt-Users"})
	if !errors.Is(err, ErrSSONotMember) || !strings.Contains(err.Error(), `"bob" is not in "kubendt-users", the provider sent ["staff" "Kubendt-Users"]`) {
		t.Errorf("with other groups: %v", err)
	}
	_, err = signInFromProvider(c, "sub-bob", "bob", nil)
	if !errors.Is(err, ErrSSONotMember) || !strings.Contains(err.Error(), `no groups (the claim "groups" is empty or missing)`) {
		t.Errorf("with none: %v", err)
	}
	many := make([]string, 25)
	for i := range many {
		many[i] = "g"
	}
	if got := groupsSaid(many, "groups"); !strings.HasSuffix(got, " and 5 more") {
		t.Errorf("a long list: %s", got)
	}
	if SSOCode(err) != "not_member" {
		t.Errorf("the word for the login page: %s", SSOCode(err))
	}
}

func TestClaimGroups(t *testing.T) {
	for name, c := range map[string]struct {
		in   any
		want int
	}{"a list": {[]any{"a", "b", 3}, 2}, "one name": {"a", 1}, "none": {nil, 0}, "a number": {7, 0}} {
		if got := claimGroups(c.in); len(got) != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
