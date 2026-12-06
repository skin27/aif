package authtest

import (
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"time"
)

// Browser is an HTTP client with cookies that does not follow redirects, so
// that a test sees each step of a sign-in.
type Browser struct {
	*http.Client
}

// NewBrowser returns a browser with no cookies.
func NewBrowser() *Browser {
	jar, _ := cookiejar.New(nil) // New never fails without options
	return &Browser{Client: &http.Client{
		Jar:     jar,
		Timeout: 30 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

// Step is one answer of a sign-in.
type Step struct {
	Status   int
	Location string
}

// get sends a GET and returns its status and Location.
func (b *Browser) get(raw string) (Step, error) {
	resp, err := b.Get(raw)
	if err != nil {
		return Step{}, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return Step{Status: resp.StatusCode, Location: resp.Header.Get("Location")}, nil
}

// SignIn goes through a sign-in at the Factory at base: /auth/login with
// redirect, the issuer, and /auth/callback. It returns where the callback
// sent the browser. The issuer signs in whoever it was told to.
func (b *Browser) SignIn(base, redirect string) (string, error) {
	callback, err := b.Authorize(base, redirect)
	if err != nil {
		return "", err
	}
	return b.Callback(callback)
}

// Callback sends the browser to the callback URL the issuer gave and returns
// where the Factory sent it.
func (b *Browser) Callback(raw string) (string, error) {
	step, err := b.get(raw)
	if err != nil {
		return "", err
	}
	if step.Status != http.StatusFound {
		return "", fmt.Errorf("/auth/callback answered %d", step.Status)
	}
	return step.Location, nil
}

// Authorize starts a sign-in and goes to the issuer, without going back to
// the Factory: it returns the callback URL the issuer gave.
func (b *Browser) Authorize(base, redirect string) (string, error) {
	login := base + "/auth/login"
	if redirect != "" {
		login += "?redirect=" + url.QueryEscape(redirect)
	}
	step, err := b.get(login)
	if err != nil {
		return "", err
	}
	if step.Status != http.StatusFound {
		return "", fmt.Errorf("/auth/login answered %d", step.Status)
	}
	step, err = b.get(step.Location)
	if err != nil {
		return "", err
	}
	if step.Status != http.StatusFound {
		return "", fmt.Errorf("the issuer answered %d", step.Status)
	}
	return step.Location, nil
}
