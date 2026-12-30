package oidc

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Ragnagrok/lif/oidc/pretend"
)

const back = "http://localhost:1/back"

func begin(t *testing.T) *pretend.Provider {
	t.Helper()
	p, err := pretend.Begin("", "shop", "s3cret", `{"sub":"1","email":"ana@example.com","email_verified":true}`)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// A person who goes there and comes back: what came in the address, and the secret of PKCE.
func gone(t *testing.T, p *pretend.Provider, nonce string) (url.Values, string) {
	t.Helper()
	verifier := Verifier()
	to, err := Leave(context.Background(), p.Issuer, "shop", "s3cret", back, "openid email", "a state", nonce, verifier)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(to, verifier) || strings.Contains(to, "s3cret") {
		t.Error("a secret goes in the address")
	}
	a, err := client.Get(to)
	if err != nil {
		t.Fatal(err)
	}
	a.Body.Close()
	u, err := a.Location()
	if err != nil {
		t.Fatal(a.Status, err)
	}
	return u.Query(), verifier
}

func TestArrive(t *testing.T) {
	p := begin(t)
	come := func(id, secret string) (string, error) {
		q, verifier := gone(t, p, "n1")
		if q.Get("state") != "a state" {
			t.Error("another state")
		}
		return Arrive(context.Background(), p.Issuer, id, secret, back, q.Get("code"), "n1", verifier)
	}
	says, err := come("shop", "s3cret")
	var who struct{ Iss, Sub, Email string }
	if json.Unmarshal([]byte(says), &who); err != nil || who.Iss != p.Issuer || who.Sub != "1" || who.Email != "ana@example.com" {
		t.Fatal(says, err)
	}
	// what is wrong, and what is said of it
	for wrong, why := range map[string]string{
		"nonce": "nonce", "no nonce": "nonce", "audience": "audience", "several audiences": "another program", "party": "another program", "issuer": "different provider",
		"expired": "expired", "not yet": "nbf", "no token": "id_token", "key": "signature", "changed": "signature", "unsigned": "malformed", "secret": "malformed",
	} {
		p.Wrong(wrong)
		if says, err := come("shop", "s3cret"); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %q %v", wrong, says, err)
		}
	}
	p.Wrong("")
	if _, err := come("shop", "another"); err == nil || !strings.Contains(err.Error(), "invalid_client") || strings.Contains(err.Error(), "s3cret") {
		t.Error("another secret:", err)
	}
	// a code is of who asked for it
	q, verifier := gone(t, p, "n1")
	if _, err := Arrive(context.Background(), p.Issuer, "shop", "s3cret", back, q.Get("code"), "n1", Verifier()); err == nil {
		t.Error("with another verifier")
	}
	q, verifier = gone(t, p, "")
	if _, err := Arrive(context.Background(), p.Issuer, "shop", "s3cret", back, q.Get("code"), "", verifier); err == nil {
		t.Error("with no nonce at all")
	}
}

// A new key is known when it is seen, and one that was withdrawn is good only for as long as they are kept.
func TestRotate(t *testing.T) {
	p := begin(t)
	come := func() error {
		q, verifier := gone(t, p, "n1")
		_, err := Arrive(context.Background(), p.Issuer, "shop", "s3cret", back, q.Get("code"), "n1", verifier)
		return err
	}
	for i := range 3 {
		if err := come(); err != nil {
			t.Fatal(i, err)
		}
	}
	if p.Asked != 1 {
		t.Error("its keys were asked for", p.Asked, "times")
	}
	p.Rotate(true)
	if err := come(); err != nil {
		t.Error("a new key:", err)
	}
	p.Rotate(false)
	if err := come(); err != nil {
		t.Error("a new key alone:", err)
	}
	// it signs with the one that it had before, and shows it no more
	p.Rotate(false)
	p.Wrong("the key before")
	if err := come(); err != nil {
		t.Error("the key that is known:", err)
	}
	mu.Lock()
	k := knowns[p.Issuer]
	k.until = time.Now()
	knowns[p.Issuer] = k
	mu.Unlock()
	if err := come(); err == nil {
		t.Error("a key that was withdrawn")
	}
}

func TestSafe(t *testing.T) {
	for address, want := range map[string]bool{
		"https://accounts.google.com": true, "http://localhost:8080/x": true, "http://127.0.0.1:1": true, "http://[::1]:1": true,
		"http://accounts.google.com": false, "http://localhost.example.com": false, "http://127.0.0.1@example.com": false, "ftp://localhost": false, "https://": false, "": false,
	} {
		if safe(address) != want {
			t.Error(address)
		}
	}
	if _, err := Leave(context.Background(), "http://example.com", "a", "b", back, "openid", "s", "n", "v"); err == nil || !strings.Contains(err.Error(), "https") {
		t.Error(err)
	}
}

// One that says that it is another, or that sends to somewhere else, is not asked.
func TestAnotherIssuer(t *testing.T) {
	p := begin(t)
	liar := http.NewServeMux()
	liar.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, p.Issuer+r.URL.Path, http.StatusFound)
	})
	other := httptest.NewServer(liar)
	defer other.Close()
	for _, issuer := range []string{other.URL, strings.Replace(p.Issuer, "127.0.0.1", "localhost", 1)} {
		if to, err := Leave(context.Background(), issuer, "shop", "s3cret", back, "openid", "s", "n", "v"); err == nil {
			t.Error(issuer, to)
		}
	}
}
