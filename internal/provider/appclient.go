package provider

import (
	"net/http"
	"time"
)

// appClient is an HTTP client of magpie's own for one vendor's calls: a
// timeout, and the redirect check that keeps a sign-in's credentials where
// they were sent (nil for none).
//
// It is a file of its own so that the provider files that use it call one
// function: a client here was a package variable each before, kept for the
// life of the process and never bounded by the request that made it.
func appClient(timeout time.Duration, checkRedirect func(*http.Request, []*http.Request) error) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: checkRedirect}
}
