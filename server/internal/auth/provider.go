// SPDX-License-Identifier: AGPL-3.0-or-later

package auth

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// providerAge is how long a provider's description is kept before it is read again.
const providerAge = time.Hour

// Providers talks to OpenID Connect providers.
type Providers struct {
	// HTTP connects only to addresses that the operator allows.
	HTTP *http.Client

	mu    sync.Mutex
	known map[string]knownProvider
}

type knownProvider struct {
	*oidc.Provider
	readAt time.Time
}

// provider is an org's account at a provider.
type provider struct {
	issuer, clientID, clientSecret string
}

// identity is who the provider says that someone is.
type identity struct {
	subject    string
	email      string    // empty unless the provider verified it
	unverified bool      // there is an address, but the provider did not verify it
	signedInAt time.Time // when they last proved it to the provider; zero if it does not say
}

// find reads the provider's description, or returns the one that it read a short time ago.
func (p *Providers) find(ctx context.Context, issuer string, now time.Time) (*oidc.Provider, error) {
	p.mu.Lock()
	known, ok := p.known[issuer]
	p.mu.Unlock()
	if ok && now.Sub(known.readAt) < providerAge {
		return known.Provider, nil
	}
	found, err := oidc.NewProvider(oidc.ClientContext(ctx, p.HTTP), issuer)
	if err != nil {
		return nil, err
	}
	var addresses struct {
		Authorization string `json:"authorization_endpoint"`
		Token         string `json:"token_endpoint"`
		Keys          string `json:"jwks_uri"`
	}
	if err := found.Claims(&addresses); err != nil {
		return nil, err
	}
	for _, address := range []string{addresses.Authorization, addresses.Token, addresses.Keys} {
		if !strings.HasPrefix(address, "https://") {
			return nil, fmt.Errorf("the provider's description has the address %q, which is not https", address)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.known == nil {
		p.known = map[string]knownProvider{}
	}
	p.known[issuer] = knownProvider{found, now}
	return found, nil
}

func (a provider) config(found *oidc.Provider, redirectURI string) *oauth2.Config {
	return &oauth2.Config{
		ClientID: a.clientID, ClientSecret: a.clientSecret, Endpoint: found.Endpoint(),
		RedirectURL: redirectURI, Scopes: []string{oidc.ScopeOpenID, "email"},
	}
}

// identify trades the provider's code for an ID token, and checks it: the signature, issuer,
// audience, expiry and nonce.
func (p *Providers) identify(ctx context.Context, a provider, redirectURI, code, verifier, nonce string, now func() time.Time) (identity, error) {
	found, err := p.find(ctx, a.issuer, now())
	if err != nil {
		return identity{}, err
	}
	ctx = oidc.ClientContext(ctx, p.HTTP)
	tokens, err := a.config(found, redirectURI).Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if refused, ok := errors.AsType[*oauth2.RetrieveError](err); ok {
		return identity{}, fmt.Errorf("the provider refused the code: %q", refused.ErrorCode) // the whole answer could hold a secret
	}
	if err != nil {
		return identity{}, err
	}
	raw, ok := tokens.Extra("id_token").(string)
	if !ok {
		return identity{}, errors.New("the provider sent no ID token")
	}
	token, err := found.Verifier(&oidc.Config{ClientID: a.clientID, Now: now}).Verify(ctx, raw)
	if err != nil {
		return identity{}, err
	}
	if subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(nonce)) == 0 {
		return identity{}, errors.New("the ID token has another nonce")
	}
	var claims struct {
		AuthorizedParty string       `json:"azp"`
		Email           string       `json:"email"`
		EmailVerified   looseBool    `json:"email_verified"`
		AuthTime        *json.Number `json:"auth_time"`
	}
	if err := token.Claims(&claims); err != nil {
		return identity{}, err
	}
	if claims.AuthorizedParty != "" && claims.AuthorizedParty != a.clientID {
		return identity{}, errors.New("the ID token was issued to another client")
	}
	if token.Subject == "" {
		return identity{}, errors.New("the ID token names nobody")
	}
	// Some providers give the address only here.
	if claims.Email == "" && found.UserInfoEndpoint() != "" {
		info, err := found.UserInfo(ctx, oauth2.StaticTokenSource(tokens))
		if err != nil {
			return identity{}, err
		}
		if info.Subject != token.Subject {
			return identity{}, errors.New("the user info is about someone else")
		}
		claims.Email, claims.EmailVerified = info.Email, looseBool(info.EmailVerified)
	}
	who := identity{subject: token.Subject}
	if claims.EmailVerified {
		who.email = strings.ToLower(strings.TrimSpace(claims.Email))
	} else {
		who.unverified = claims.Email != ""
	}
	if claims.AuthTime != nil {
		seconds, err := claims.AuthTime.Float64()
		if err != nil {
			return identity{}, err
		}
		who.signedInAt = time.Unix(int64(seconds), 0)
	}
	return who, nil
}

// looseBool also reads "true" as a text, which some providers send.
type looseBool bool

func (b *looseBool) UnmarshalJSON(data []byte) error {
	value, err := strconv.ParseBool(strings.Trim(string(data), `"`))
	*b = looseBool(err == nil && value)
	return nil
}
