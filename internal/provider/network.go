package provider

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/HosniBelfeki/actilo/internal/egress"
)

// transport is shared by the model services. A connection that the network
// dropped without a word (a phone hotspot, a VPN, a laptop that slept) looks
// open until something is sent on it. A ping finds that out in seconds, where
// the system waits for about twenty, and an unused one is not kept for long.
var transport = sync.OnceValue(func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.IdleConnTimeout = 30 * time.Second
	t.TLSHandshakeTimeout = 10 * time.Second
	t.HTTP2 = &http.HTTP2Config{SendPingTimeout: 5 * time.Second, PingTimeout: 5 * time.Second}
	return t
})

// serviceClient returns a client that reaches only the host of baseURL.
func serviceClient(baseURL string) *http.Client {
	return egress.FromEnv(baseURL).Client(&http.Client{Timeout: 90 * time.Second, Transport: transport()})
}

// Unreachable is returned when the connection to a service failed. Nothing is
// wrong with the request, so the same one can work a moment later.
type Unreachable struct {
	Service string
	Cause   error
}

func (u Unreachable) Error() string {
	var dns *net.DNSError
	if errors.As(u.Cause, &dns) {
		return fmt.Sprintf("%s could not be found. Check your internet connection and try again", u.Service)
	}
	return fmt.Sprintf("The connection to %s was lost. Check your internet connection and try again", u.Service)
}

func (u Unreachable) Unwrap() error { return u.Cause }

// lostConnection reports whether err comes from the network, and not from the
// request, a time limit, a stop, or a certificate that nobody should trust.
func lostConnection(err error) bool {
	var (
		blocked egress.ErrBlocked
		cert    *tls.CertificateVerificationError
		host    x509.HostnameError
		unknown x509.UnknownAuthorityError
	)
	switch {
	case err == nil, errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded),
		errors.As(err, &blocked), errors.As(err, &cert), errors.As(err, &host), errors.As(err, &unknown):
		return false
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return true
	}
	var ne net.Error
	if errors.As(err, &ne) {
		return true
	}
	// HTTP/2 keeps these errors to itself.
	text := err.Error()
	for _, s := range []string{"http2: client connection lost", "http2: client connection force closed", "GOAWAY", "stream error", "server closed idle connection", "connection reset", "broken pipe"} {
		if strings.Contains(text, s) {
			return true
		}
	}
	return false
}

// streamError describes an answer that stopped in the middle.
func streamError(name string, err error) error {
	if lostConnection(err) {
		return Unreachable{Service: serviceName(name), Cause: err}
	}
	return err
}
