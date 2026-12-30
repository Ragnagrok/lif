// Package oidc is the part of signing in with another's account that goes over the network: OpenID
// Connect, by the authorization code, with PKCE. The tokens are checked by go-oidc, and what it
// leaves to who uses it is here: the nonce, who a token was made for, and what a provider may answer.
package oidc

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"
)

// What a provider says of itself, and its keys, are asked for again after this long: a key that it
// has withdrawn is good for no longer. One that is new is asked for when it is seen.
var keepFor = time.Hour

type known struct {
	provider *oidc.Provider
	auth     oauth2.AuthStyle
	until    time.Time
}

var (
	mu     sync.Mutex
	knowns = map[string]known{}
)

var client = &http.Client{
	Timeout:       10 * time.Second,
	Transport:     short{},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// short reads no more than a megabyte of an answer.
type short struct{}

func (short) RoundTrip(r *http.Request) (*http.Response, error) {
	if !safe(r.URL.String()) {
		return nil, errors.New(r.URL.Host + " has to be asked by https")
	}
	a, err := http.DefaultTransport.RoundTrip(r)
	if err == nil {
		a.Body = struct {
			io.Reader
			io.Closer
		}{io.LimitReader(a.Body, 1<<20), a.Body}
	}
	return a, err
}

// safe says whether an address is of https, or of this same machine, for a trial.
func safe(address string) bool {
	u, err := url.Parse(address)
	if err != nil || u.User != nil {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "https" && u.Host != "" || u.Scheme == "http" && (u.Hostname() == "localhost" || ip != nil && ip.IsLoopback())
}

func find(ctx context.Context, issuer string) (known, error) {
	mu.Lock()
	k, there := knowns[issuer]
	mu.Unlock()
	if there && time.Now().Before(k.until) {
		return k, nil
	}
	p, err := oidc.NewProvider(ctx, issuer)
	if err != nil {
		return known{}, err
	}
	var says struct {
		Methods []string `json:"token_endpoint_auth_methods_supported"`
	}
	if err := p.Claims(&says); err != nil {
		return known{}, err
	}
	if !safe(p.Endpoint().AuthURL) {
		return known{}, errors.New("where people sign in is not of https")
	}
	k = known{provider: p, auth: oauth2.AuthStyleInHeader, until: time.Now().Add(keepFor)}
	if len(says.Methods) > 0 && !slices.Contains(says.Methods, "client_secret_basic") {
		k.auth = oauth2.AuthStyleInParams
	}
	mu.Lock()
	knowns[issuer] = k
	mu.Unlock()
	return k, nil
}

func config(k known, id, secret, back string, scopes []string) *oauth2.Config {
	e := k.provider.Endpoint()
	e.AuthStyle = k.auth
	return &oauth2.Config{ClientID: id, ClientSecret: secret, Endpoint: e, RedirectURL: back, Scopes: scopes}
}

// Leave is the address where a person signs in.
func Leave(ctx context.Context, issuer, id, secret, back, scopes, state, nonce, verifier string) (string, error) {
	ctx = oidc.ClientContext(ctx, client)
	k, err := find(ctx, issuer)
	if err != nil {
		return "", err
	}
	return config(k, id, secret, back, strings.Fields(scopes)).AuthCodeURL(state, oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)), nil
}

// Verifier is a secret of PKCE.
func Verifier() string { return oauth2.GenerateVerifier() }

// Arrive takes a code to who gave it, and gives what the token that it answers says, as JSON, once
// all of it is right: the signature, who made it, for whom, until when, and the nonce.
func Arrive(ctx context.Context, issuer, id, secret, back, code, nonce, verifier string) (string, error) {
	ctx = oidc.ClientContext(ctx, client)
	k, err := find(ctx, issuer)
	if err != nil {
		return "", err
	}
	answer, err := config(k, id, secret, back, nil).Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		var refused *oauth2.RetrieveError
		// what it answers may have more than is to be written in a log
		if errors.As(err, &refused) {
			return "", errors.New("the provider did not take the code: " + word(refused.ErrorCode) + " " + refused.Response.Status)
		}
		return "", err
	}
	raw, _ := answer.Extra("id_token").(string)
	if raw == "" {
		return "", errors.New("the provider gave no id_token")
	}
	token, err := k.provider.Verifier(&oidc.Config{ClientID: id}).Verify(ctx, raw)
	if err != nil {
		return "", err
	}
	if nonce == "" || subtle.ConstantTimeCompare([]byte(token.Nonce), []byte(nonce)) != 1 {
		return "", errors.New("the token has another nonce")
	}
	var says map[string]json.RawMessage
	if err := token.Claims(&says); err != nil {
		return "", err
	}
	var party string
	json.Unmarshal(says["azp"], &party)
	if party != "" && party != id || party == "" && len(token.Audience) > 1 {
		return "", errors.New("the token was given to another program")
	}
	// Google may write its own without https, and it is one
	says["iss"], _ = json.Marshal(issuer)
	b, err := json.Marshal(says)
	return string(b), err
}

// word is what of a text may be written in a log: codes are words.
func word(s string) string {
	s = strings.Map(func(c rune) rune {
		if c >= 'a' && c <= 'z' || c == '_' {
			return c
		}
		return -1
	}, s)
	return s[:min(len(s), 40)]
}
