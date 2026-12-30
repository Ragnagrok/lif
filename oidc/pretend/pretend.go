// Package pretend is a provider of OpenID Connect to try a program with, in the same process or in
// another. Everybody who comes is let in, as who it was told; and it can be told to give a token
// that is wrong. It shares nothing with what checks them. It is not for anything real.
package pretend

import (
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"maps"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type Provider struct {
	Issuer string

	mu     sync.Mutex
	client string
	secret string
	who    map[string]any
	wrong  string
	keys   []key // the last one signs
	old    key   // the one that did before
	codes  map[string]asked
	Asked  int // how many times it was asked for its keys
}

type key struct {
	id string
	*rsa.PrivateKey
}

type asked struct{ nonce, challenge, back string }

// Begin listens at an address, or at any port with none, for one client. claims is what the
// tokens say of who comes in, as JSON.
func Begin(address, client, secret, claims string) (*Provider, error) {
	if address == "" {
		address = "127.0.0.1:0"
	}
	l, err := net.Listen("tcp", address)
	if err != nil {
		return nil, err
	}
	p := &Provider{Issuer: "http://" + l.Addr().String(), client: client, secret: secret, codes: map[string]asked{}}
	p.Rotate(false)
	p.Is(claims)
	m := http.NewServeMux()
	m.HandleFunc("GET /.well-known/openid-configuration", p.says)
	m.HandleFunc("GET /keys", p.shows)
	m.HandleFunc("GET /authorize", p.authorize)
	m.HandleFunc("POST /token", p.token)
	go http.Serve(l, m)
	return p, nil
}

// Address is the issuer.
func (p *Provider) Address() string { return p.Issuer }

// Is says who comes in from now on.
func (p *Provider) Is(claims string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.who = map[string]any{}
	if err := json.Unmarshal([]byte(claims), &p.who); err != nil {
		panic(err)
	}
}

// Wrong says what is wrong in the tokens from now on, or nothing. See token.
func (p *Provider) Wrong(what string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.wrong = what
}

// Rotate signs with a new key from now on. The old ones are shown still, if they are kept.
func (p *Provider) Rotate(keep bool) {
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		panic(err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if n := len(p.keys); n > 0 {
		p.old = p.keys[n-1]
	}
	if !keep {
		p.keys = nil
	}
	p.keys = append(p.keys, key{text(6), k})
}

// Visit is a person who goes to an address of the provider and comes in: where they are sent back.
func Visit(address string) (string, error) {
	c := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	a, err := c.Get(address)
	if err != nil {
		return "", err
	}
	defer a.Body.Close()
	u, err := a.Location()
	if err != nil {
		return "", errors.New(a.Status)
	}
	return u.String(), nil
}

func text(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func writes(w http.ResponseWriter, status int, x any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(x)
}

func (p *Provider) says(w http.ResponseWriter, r *http.Request) {
	writes(w, 200, map[string]any{
		"issuer": p.Issuer, "authorization_endpoint": p.Issuer + "/authorize", "token_endpoint": p.Issuer + "/token", "jwks_uri": p.Issuer + "/keys",
		"response_types_supported": []string{"code"}, "subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"}, "code_challenge_methods_supported": []string{"S256"},
	})
}

func (p *Provider) shows(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Asked++
	keys := []any{}
	for _, k := range p.keys {
		keys = append(keys, map[string]any{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": k.id,
			"n": base64.RawURLEncoding.EncodeToString(k.N.Bytes()), "e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(k.E)).Bytes())})
	}
	writes(w, 200, map[string]any{"keys": keys})
}

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	back, err := url.Parse(q.Get("redirect_uri"))
	if err != nil || q.Get("client_id") != p.client || q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) != 43 || q.Get("state") == "" {
		http.Error(w, "it was not asked for as it should", 400)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	answer := url.Values{"state": {q.Get("state")}, "iss": {p.Issuer}}
	if p.wrong == "refused" {
		answer.Set("error", "access_denied")
	} else {
		code := text(24)
		p.codes[code] = asked{q.Get("nonce"), q.Get("code_challenge"), q.Get("redirect_uri")}
		answer.Set("code", code)
	}
	if p.wrong == "another provider" {
		answer.Set("iss", "https://other.example.com")
	}
	back.RawQuery = answer.Encode()
	http.Redirect(w, r, back.String(), http.StatusFound)
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	id, secret, _ := r.BasicAuth()
	code := r.FormValue("code")
	a, there := p.codes[code]
	// a code is good once, unless it is a provider that does not see to it
	if p.wrong != "codes that last" {
		delete(p.codes, code)
	}
	proof := sha256.Sum256([]byte(r.FormValue("code_verifier")))
	switch {
	case id != p.client || secret != p.secret:
		writes(w, 401, map[string]any{"error": "invalid_client"})
		return
	case !there || r.FormValue("redirect_uri") != a.back || base64.RawURLEncoding.EncodeToString(proof[:]) != a.challenge:
		writes(w, 400, map[string]any{"error": "invalid_grant"})
		return
	}
	now := time.Now().Unix()
	says := maps.Clone(p.who)
	maps.Copy(says, map[string]any{"iss": p.Issuer, "aud": p.client, "nonce": a.nonce, "iat": now, "exp": now + 3600})
	signs := p.keys[len(p.keys)-1]
	head := map[string]any{"alg": "RS256", "kid": signs.id, "typ": "JWT"}
	switch p.wrong {
	case "nonce":
		says["nonce"] = text(16)
	case "no nonce":
		delete(says, "nonce")
	case "audience":
		says["aud"] = "another"
	case "several audiences":
		says["aud"] = []string{p.client, "another"}
	case "party":
		says["azp"] = "another"
	case "issuer":
		says["iss"] = "https://other.example.com"
	case "expired":
		says["exp"] = now - 1
	case "not yet":
		says["nbf"] = now + 3600
	case "no subject":
		delete(says, "sub")
	case "no token":
		writes(w, 200, map[string]any{"access_token": text(12), "token_type": "Bearer"})
		return
	case "the key before":
		signs = p.old
		head["kid"] = signs.id
	case "key":
		// signed by who has not its key
		k, _ := rsa.GenerateKey(rand.Reader, 2048)
		signs = key{signs.id, k}
	}
	switch p.wrong {
	case "unsigned":
		head["alg"] = "none"
	case "secret":
		head["alg"] = "HS256"
	}
	h, _ := json.Marshal(head)
	b, _ := json.Marshal(says)
	body := base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(b)
	sum := sha256.Sum256([]byte(body))
	mark, _ := rsa.SignPKCS1v15(rand.Reader, signs.PrivateKey, crypto.SHA256, sum[:])
	if p.wrong == "changed" {
		says["sub"] = "somebody else"
		b, _ = json.Marshal(says)
		body = base64.RawURLEncoding.EncodeToString(h) + "." + base64.RawURLEncoding.EncodeToString(b)
	}
	jwt := body + "." + base64.RawURLEncoding.EncodeToString(mark)
	switch p.wrong {
	case "unsigned":
		jwt = body + "."
	case "secret":
		// with what is shown to everybody
		m := hmac.New(sha256.New, signs.N.Bytes())
		m.Write([]byte(body))
		jwt = body + "." + base64.RawURLEncoding.EncodeToString(m.Sum(nil))
	}
	writes(w, 200, map[string]any{"access_token": text(12), "token_type": "Bearer", "id_token": jwt})
}
