package auth

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"kubendt/settings"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// Sign-in with a provider, over OpenID Connect. The provider says who
// somebody is and KubeNDT keeps the account: the same record, the same
// session, the same access to namespaces as an account with a password.
// The provider's groups may decide who signs in and who is an admin; with
// none named, the role is the account's own, changed in KubeNDT.

// SourceOIDC is an account that signs in with the provider and has no
// password here.
const SourceOIDC = "oidc"

const (
	oidcEnabledKey   = "KUBENDT_OIDC_ENABLED"
	oidcNameKey      = "KUBENDT_OIDC_NAME"
	oidcIssuerKey    = "KUBENDT_OIDC_ISSUER"
	oidcClientIDKey  = "KUBENDT_OIDC_CLIENT_ID"
	oidcSecretKey    = "KUBENDT_OIDC_CLIENT_SECRET"
	oidcRedirectKey  = "KUBENDT_OIDC_REDIRECT_URL"
	oidcUsernameKey  = "KUBENDT_OIDC_USERNAME_CLAIM"
	oidcGroupsKey    = "KUBENDT_OIDC_GROUPS_CLAIM"
	oidcAccessGroup  = "KUBENDT_OIDC_ACCESS_GROUP"
	oidcAdminGroup   = "KUBENDT_OIDC_ADMIN_GROUP"
	defaultUserClaim = "preferred_username"
	defaultGroups    = "groups"
)

// Why a sign-in with the provider did not go through, each with a code the
// login page turns into words.
var (
	ErrSSOOff        = errors.New("sign-in with a provider is not set up")
	ErrSSONotMember  = errors.New("the account is not in the group that may use KubeNDT")
	ErrSSOBadName    = errors.New("the provider's name for the account is not one KubeNDT can use")
	ErrSSOLocal      = errors.New("an account with that name signs in with a password here")
	ErrSSOOther      = errors.New("the account belongs to another identity of the provider")
	ErrSSODisabled   = errors.New("the account is disabled")
	ErrSSOState      = errors.New("the sign-in was not started here, or took too long")
	ErrRoleProvider  = errors.New("the provider's groups decide this account's role")
	ErrNoPassword    = errors.New("the account signs in with the provider and has no password here")
	ErrBadSource     = errors.New("the source is local or oidc")
	errSSONoUsername = errors.New("the provider's answer names no account")
)

// SSOCode is the short word for an error, which the login page is sent.
func SSOCode(err error) string {
	switch {
	case errors.Is(err, ErrSSOOff):
		return "off"
	case errors.Is(err, ErrSSONotMember):
		return "not_member"
	case errors.Is(err, ErrSSOBadName):
		return "bad_name"
	case errors.Is(err, ErrSSOLocal):
		return "local_account"
	case errors.Is(err, ErrSSOOther):
		return "other_identity"
	case errors.Is(err, ErrSSODisabled):
		return "disabled"
	case errors.Is(err, ErrSSOState):
		return "state"
	}
	return "failed"
}

// OIDCConfig is the provider as the settings name it.
type OIDCConfig struct {
	Enabled       bool
	Name          string
	Issuer        string
	ClientID      string
	ClientSecret  string
	RedirectURL   string
	UsernameClaim string
	GroupsClaim   string
	AccessGroup   string
	AdminGroup    string
}

// OIDC reads the provider's settings.
func OIDC() OIDCConfig {
	v := func(key string) string { return strings.TrimSpace(settings.Value(key)) }
	c := OIDCConfig{
		Enabled: strings.EqualFold(v(oidcEnabledKey), "true"), Name: v(oidcNameKey), Issuer: v(oidcIssuerKey),
		ClientID: v(oidcClientIDKey), ClientSecret: v(oidcSecretKey), RedirectURL: v(oidcRedirectKey),
		UsernameClaim: v(oidcUsernameKey), GroupsClaim: v(oidcGroupsKey), AccessGroup: v(oidcAccessGroup), AdminGroup: v(oidcAdminGroup),
	}
	if c.Name == "" {
		c.Name = "single sign-on"
	}
	if c.UsernameClaim == "" {
		c.UsernameClaim = defaultUserClaim
	}
	if c.GroupsClaim == "" {
		c.GroupsClaim = defaultGroups
	}
	return c
}

// Missing lists the settings a switched-on provider still lacks.
func (c OIDCConfig) Missing() []string {
	var out []string
	for key, value := range map[string]string{oidcIssuerKey: c.Issuer, oidcClientIDKey: c.ClientID, oidcSecretKey: c.ClientSecret, oidcRedirectKey: c.RedirectURL} {
		if value == "" {
			out = append(out, key)
		}
	}
	slices.Sort(out)
	return out
}

// Usable says the provider is switched on and has what a sign-in needs.
func (c OIDCConfig) Usable() bool { return c.Enabled && len(c.Missing()) == 0 }

// RolesFromProvider says the provider's groups decide who is an admin, which
// they do only while the provider signs anybody in.
func (c OIDCConfig) RolesFromProvider() bool { return c.Usable() && c.groupsDecide() }

func (c OIDCConfig) groupsDecide() bool { return c.AdminGroup != "" }

func checkURL(v string) error {
	if v == "" {
		return nil
	}
	u, err := url.Parse(v)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return fmt.Errorf("a full address that starts with https:// or http://")
	}
	return nil
}

func checkClaim(v string) error {
	if strings.ContainsAny(v, " \t") {
		return fmt.Errorf("one name, with no spaces")
	}
	return nil
}

func init() {
	reg := func(order int, key, label, hint string, more func(*settings.Setting)) {
		s := settings.Setting{Key: key, Group: settings.GroupSignIn, Label: label, Hint: hint, Order: order, Text: true}
		if more != nil {
			more(&s)
		}
		settings.Register(s)
	}
	reg(1, oidcEnabledKey, "Sign-in with a provider", "The login page offers it once the issuer, the client ID, the secret and the callback address are set. Accounts with a password keep signing in.", func(s *settings.Setting) {
		s.Default, s.Options = "false", []string{"false", "true"}
	})
	reg(2, oidcNameKey, "Provider's name", "What the login page's button says after \"Sign in with\".", nil)
	reg(3, oidcIssuerKey, "Issuer address", "The provider's OpenID Connect address for this application, the one that serves /.well-known/openid-configuration.", func(s *settings.Setting) { s.Check = checkURL })
	reg(4, oidcClientIDKey, "Client ID", "The provider's identifier for this application.", nil)
	reg(5, oidcSecretKey, "Client secret", "The provider's secret for this application. Kept in a Secret and never shown again.", func(s *settings.Setting) { s.Secret = true })
	reg(6, oidcRedirectKey, "Callback address", "This backend's /auth/sso/callback as a browser reaches it, the address registered in the provider: https://<host>/api/auth/sso/callback behind the UI's proxy.", func(s *settings.Setting) { s.Check = checkURL })
	reg(7, oidcAccessGroup, "Group that may sign in", "Only its members sign in. Empty, anyone the provider signs in does.", nil)
	reg(8, oidcAdminGroup, "Group of admins", "Its members are admins and the rest users, looked at on every sign-in, and the role of such an account is not changed here. Empty, roles are kept in KubeNDT.", nil)
	reg(9, oidcUsernameKey, "Claim with the username", "What names the account, which has to be a KubeNDT username: lowercase letters, digits and dashes.", func(s *settings.Setting) {
		s.Default, s.Check = defaultUserClaim, checkClaim
	})
	reg(10, oidcGroupsKey, "Claim with the groups", "", func(s *settings.Setting) { s.Default, s.Check = defaultGroups, checkClaim })
}

// ── The round trip ──────────────────────────────────────────────────────────

// SSOState is what a sign-in has to bring back: it rides in a cookie of its
// own while the browser is at the provider.
type SSOState struct {
	State    string `json:"s"`
	Nonce    string `json:"n"`
	Verifier string `json:"v"`
	Return   string `json:"r,omitempty"`
	At       int64  `json:"t"`
}

// ssoStateLife is how long somebody has to sign in at the provider.
const ssoStateLife = 10 * time.Minute

const ssoStatePrefix = "kubendt-sso."

// SealSSOState signs the state with the sessions' key.
func SealSSOState(st SSOState) (string, error) {
	payload, err := json.Marshal(st)
	if err != nil {
		return "", err
	}
	body := base64.RawURLEncoding.EncodeToString(payload)
	return ssoStatePrefix + body + "." + base64.RawURLEncoding.EncodeToString(ssoMAC(body)), nil
}

// OpenSSOState reads a sealed state that is ours and not too old.
func OpenSSOState(raw string) (SSOState, bool) {
	var st SSOState
	body, sig, ok := strings.Cut(strings.TrimPrefix(raw, ssoStatePrefix), ".")
	if !ok || !strings.HasPrefix(raw, ssoStatePrefix) {
		return st, false
	}
	got, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil || !hmac.Equal(got, ssoMAC(body)) {
		return st, false
	}
	payload, err := base64.RawURLEncoding.DecodeString(body)
	if err != nil || json.Unmarshal(payload, &st) != nil {
		return st, false
	}
	return st, time.Since(time.Unix(st.At, 0)) <= ssoStateLife
}

func ssoMAC(body string) []byte {
	mu.RLock()
	key := sessionKey
	mu.RUnlock()
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("sso-state:" + body))
	return mac.Sum(nil)
}

type oidcHandle struct {
	key      string
	provider *oidc.Provider
	madeAt   time.Time
}

var (
	oidcMu    sync.Mutex
	oidcLast  *oidcHandle
	ssoSignIn sync.Mutex
)

// oidcHTTP is the client that talks to the provider, with a bound on how
// long a sign-in waits for it.
var oidcHTTP = &http.Client{Timeout: 15 * time.Second}

// providerOf is the provider's discovery, read once for a configuration and
// again every hour, when its keys or addresses may have moved.
func providerOf(ctx context.Context, c OIDCConfig) (*oidc.Provider, error) {
	oidcMu.Lock()
	defer oidcMu.Unlock()
	if oidcLast != nil && oidcLast.key == c.Issuer && time.Since(oidcLast.madeAt) < time.Hour {
		return oidcLast.provider, nil
	}
	p, err := oidc.NewProvider(oidc.ClientContext(ctx, oidcHTTP), c.Issuer)
	if err != nil {
		return nil, fmt.Errorf("the provider at %s did not answer as an OpenID Connect issuer: %w", c.Issuer, err)
	}
	oidcLast = &oidcHandle{key: c.Issuer, provider: p, madeAt: time.Now()}
	return p, nil
}

func oauthOf(c OIDCConfig, p *oidc.Provider) *oauth2.Config {
	return &oauth2.Config{ClientID: c.ClientID, ClientSecret: c.ClientSecret, Endpoint: p.Endpoint(), RedirectURL: c.RedirectURL,
		Scopes: []string{oidc.ScopeOpenID, "profile", "email"}}
}

// SSOStart is the provider's address to send the browser to, and the state
// its answer has to match.
func SSOStart(ctx context.Context, returnTo string) (string, SSOState, error) {
	c := OIDC()
	if !c.Usable() {
		return "", SSOState{}, ErrSSOOff
	}
	p, err := providerOf(ctx, c)
	if err != nil {
		return "", SSOState{}, err
	}
	state, err1 := randomToken(16)
	nonce, err2 := randomToken(16)
	if err := errors.Join(err1, err2); err != nil {
		return "", SSOState{}, err
	}
	st := SSOState{State: state, Nonce: nonce, Verifier: oauth2.GenerateVerifier(), Return: returnTo, At: nowUnix()}
	return oauthOf(c, p).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(st.Verifier)), st, nil
}

// SSOFinish trades the provider's code for who signed in, checks it is the
// answer to this sign-in, and finds or makes the account.
func SSOFinish(ctx context.Context, code string, st SSOState) (*Principal, error) {
	c := OIDC()
	if !c.Usable() {
		return nil, ErrSSOOff
	}
	p, err := providerOf(ctx, c)
	if err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, oidcHTTP)
	token, err := oauthOf(c, p).Exchange(ctx, code, oauth2.VerifierOption(st.Verifier))
	if err != nil {
		return nil, fmt.Errorf("the provider did not take the sign-in's code: %w", err)
	}
	raw, _ := token.Extra("id_token").(string)
	if raw == "" {
		return nil, errors.New("the provider's answer carries no ID token")
	}
	id, err := p.Verifier(&oidc.Config{ClientID: c.ClientID}).Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("the provider's ID token does not hold: %w", err)
	}
	if id.Nonce != st.Nonce {
		return nil, ErrSSOState
	}
	var claims map[string]any
	if err := id.Claims(&claims); err != nil {
		return nil, err
	}
	username, _ := claims[c.UsernameClaim].(string)
	return signInFromProvider(c, id.Subject, strings.TrimSpace(username), claimGroups(claims[c.GroupsClaim]))
}

// claimGroups reads the groups claim, a list of names for most providers and
// one name for some.
func claimGroups(v any) []string {
	switch g := v.(type) {
	case string:
		return []string{g}
	case []any:
		out := make([]string, 0, len(g))
		for _, x := range g {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// groupsSaid is the groups a token carried, as a log line names them.
func groupsSaid(groups []string, claim string) string {
	if len(groups) == 0 {
		return fmt.Sprintf("no groups (the claim %q is empty or missing)", claim)
	}
	const most = 20
	shown := groups
	if len(shown) > most {
		shown = shown[:most]
	}
	out := fmt.Sprintf("%q", shown)
	if len(groups) > most {
		out += fmt.Sprintf(" and %d more", len(groups)-most)
	}
	return out
}

// signInFromProvider is the account of somebody the provider signed in. The
// name has to be a username as it comes, with nothing folded or replaced,
// or two of the provider's accounts could land on one of ours. An account
// with a password is never taken by a sign-in, and one made by a sign-in
// keeps the identity it was made for.
func signInFromProvider(c OIDCConfig, subject, username string, groups []string) (*Principal, error) {
	if !IsBound() {
		return nil, ErrNoStore
	}
	// One at a time: two first sign-ins under one name must not both make it.
	ssoSignIn.Lock()
	defer ssoSignIn.Unlock()
	if username == "" || subject == "" {
		return nil, errSSONoUsername
	}
	if c.AccessGroup != "" && !slices.Contains(groups, c.AccessGroup) {
		// For the log: a missing claim and a group named otherwise look
		// the same from the login page.
		return nil, fmt.Errorf("%w: %q is not in %q, the provider sent %s", ErrSSONotMember, username, c.AccessGroup, groupsSaid(groups, c.GroupsClaim))
	}
	if !usernameRe.MatchString(username) {
		return nil, fmt.Errorf("%w: %q", ErrSSOBadName, username)
	}
	role := RoleUser
	if c.groupsDecide() && slices.Contains(groups, c.AdminGroup) {
		role = RoleAdmin
	}
	if err := reloadStore(); err != nil {
		return nil, err
	}
	mu.RLock()
	current, known := users[username]
	mu.RUnlock()
	if !known {
		// No session older than the account counts, as for any new one.
		now := nowUnix()
		u := &userRecord{Name: username, Role: role, Source: SourceOIDC, Subject: subject, CreatedAt: now, SessionsValidAfter: now}
		err := keepNewUser(u)
		if err == nil {
			return principalOf(u, "sso"), nil
		}
		if !errors.Is(err, ErrUserExists) {
			return nil, err
		}
		// Made meanwhile by somebody else: it is judged as any known account.
		if err := reloadStore(); err != nil {
			return nil, err
		}
		mu.RLock()
		current, known = users[username]
		mu.RUnlock()
		if !known {
			return nil, ErrUserExists
		}
	}
	if current.Source != SourceOIDC {
		return nil, ErrSSOLocal
	}
	if current.Subject != "" && current.Subject != subject {
		return nil, ErrSSOOther
	}
	if current.Disabled {
		return nil, ErrSSODisabled
	}
	u := *current
	u.Subject = subject
	if c.groupsDecide() {
		u.Role = role
	}
	if u != *current {
		if err := writeUser(&u); err != nil {
			return nil, err
		}
		mu.Lock()
		users[username] = &u
		mu.Unlock()
	}
	return principalOf(&u, "sso"), nil
}
