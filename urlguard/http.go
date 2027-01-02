package urlguard

import (
	"errors"
	"net"
	"net/http"
	"time"
)

// Transport wraps the default HTTP transport with the guard's dial-time IP
// checks (DNS rebinding / TOCTOU protection).
func Transport(g *Guard) http.RoundTripper {
	if g == nil {
		return nil
	}
	return &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           g.DialFunc(nil),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
}

// Client returns an http.Client guarded at dial and redirect time. A nil
// guard yields an unguarded client with the requested timeout.
func Client(g *Guard, timeout time.Duration) *http.Client {
	if g == nil {
		return &http.Client{Timeout: timeout}
	}
	return &http.Client{Timeout: timeout, Transport: Transport(g), CheckRedirect: RedirectCheck(g)}
}

// RedirectCheck re-checks every redirect hop against the guard and stops
// after 10 redirects.
func RedirectCheck(g *Guard) func(req *http.Request, via []*http.Request) error {
	return func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return errors.New("urlguard: stopped after 10 redirects")
		}
		return Check(g, req.URL.String())
	}
}

// Check validates a target URL before issuing a request. Dial-time DNS
// revalidation is still performed by Transport.
func Check(g *Guard, rawURL string) error {
	if g == nil {
		return nil
	}
	return g.CheckURL(rawURL)
}

// AddrAllowed verifies an already-established connection's remote address
// against the guard.
func AddrAllowed(g *Guard, conn net.Conn) error {
	if g == nil || conn == nil {
		return nil
	}
	host, _, err := net.SplitHostPort(conn.RemoteAddr().String())
	if err != nil {
		return err
	}
	return g.CheckHost(host)
}
