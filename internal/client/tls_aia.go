package client

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	maxAIADepth        = 2
	maxAIAURLsPerCert  = 2
	maxAIACertBytes    = 64 << 10 // 64 KiB cap per fetched intermediate certificate
	aiaFetchTimeout    = 3 * time.Second
	aiaCacheTTL        = 6 * time.Hour
	aiaCacheMaxEntries = 64
)

type aiaCertFetcher func(ctx context.Context, rawURL string) (*x509.Certificate, error)

type aiaCacheEntry struct {
	cert      *x509.Certificate
	expiresAt time.Time
}

type aiaCertCache struct {
	mu      sync.Mutex
	entries map[string]aiaCacheEntry
	ttl     time.Duration
	maxSize int
	now     func() time.Time
}

func newAIACertCache() *aiaCertCache {
	return &aiaCertCache{
		entries: make(map[string]aiaCacheEntry),
		ttl:     aiaCacheTTL,
		maxSize: aiaCacheMaxEntries,
		now:     time.Now,
	}
}

func (c *aiaCertCache) Get(rawURL string) (*x509.Certificate, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[rawURL]
	if !ok {
		return nil, false
	}
	if c.now().After(entry.expiresAt) {
		delete(c.entries, rawURL)
		return nil, false
	}
	return entry.cert, true
}

func (c *aiaCertCache) Set(rawURL string, cert *x509.Certificate) {
	if c == nil || cert == nil {
		return
	}
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.entries[rawURL]; !exists && len(c.entries) >= c.maxSize {
		// Evict expired entries first, then the entry closest to expiry.
		var oldestKey string
		var oldestExp time.Time
		for k, v := range c.entries {
			if now.After(v.expiresAt) {
				delete(c.entries, k)
				continue
			}
			if oldestKey == "" || v.expiresAt.Before(oldestExp) {
				oldestKey = k
				oldestExp = v.expiresAt
			}
		}
		if len(c.entries) >= c.maxSize && oldestKey != "" {
			delete(c.entries, oldestKey)
		}
	}
	c.entries[rawURL] = aiaCacheEntry{
		cert:      cert,
		expiresAt: now.Add(c.ttl),
	}
}

var (
	publicAIAOnce    sync.Once
	publicAIAFetcher aiaCertFetcher
)

func sharedPublicAIAFetcher() aiaCertFetcher {
	publicAIAOnce.Do(func() {
		publicAIAFetcher = newAIAFetcher(false, newAIACertCache())
	})
	return publicAIAFetcher
}

func newAIAHTTPClient(allowPrivate bool) *http.Client {
	dialer := &net.Dialer{
		Timeout:   aiaFetchTimeout,
		KeepAlive: 15 * time.Second,
	}
	if !allowPrivate {
		dialer.ControlContext = controlPublicSocketIP
	}

	transport := &http.Transport{
		Proxy:                 nil, // prevent proxy bypass of SSRF IP validation
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   4,
		MaxConnsPerHost:       8,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   aiaFetchTimeout,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: aiaFetchTimeout,
		TLSClientConfig: &tls.Config{
			MinVersion: tls.VersionTLS12, // standard verification; never recursive AIA
		},
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if allowPrivate {
				return dialer.DialContext(ctx, network, addr)
			}
			return dialPublicIPs(ctx, dialer, aiaFetchTimeout, network, addr)
		},
	}

	return &http.Client{
		Timeout:   aiaFetchTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 1 {
				return fmt.Errorf("%w: too many AIA redirects", ErrUnsafeURL)
			}
			return validatePreviewURL(req.URL, allowPrivate)
		},
	}
}

func newAIAFetcher(allowPrivate bool, cache *aiaCertCache) aiaCertFetcher {
	httpClient := newAIAHTTPClient(allowPrivate)
	return func(ctx context.Context, rawURL string) (*x509.Certificate, error) {
		trimmed := strings.TrimSpace(rawURL)
		if trimmed == "" {
			return nil, fmt.Errorf("%w: empty AIA url", ErrUnsafeURL)
		}
		parsed, err := url.Parse(trimmed)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid AIA url", ErrUnsafeURL)
		}
		if err := validatePreviewURL(parsed, allowPrivate); err != nil {
			return nil, err
		}
		normalized := parsed.String()
		if cached, ok := cache.Get(normalized); ok {
			return cached, nil
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, normalized, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", DefaultUserAgent)

		resp, err := httpClient.Do(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, fmt.Errorf("AIA fetch HTTP %d", resp.StatusCode)
		}

		body, err := readBodyLimited(resp.Body, maxAIACertBytes)
		if err != nil {
			return nil, err
		}
		cert, err := parseDEROrPEMCert(body)
		if err != nil {
			return nil, err
		}
		if !cert.IsCA {
			return nil, errors.New("AIA certificate is not a CA")
		}
		cache.Set(normalized, cert)
		return cert, nil
	}
}

func parseDEROrPEMCert(data []byte) (*x509.Certificate, error) {
	if cert, err := x509.ParseCertificate(data); err == nil {
		return cert, nil
	}
	block, _ := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" {
		return nil, errors.New("invalid DER/PEM certificate")
	}
	return x509.ParseCertificate(block.Bytes)
}

var errMissingTLSServerName = errors.New("tls: missing server name for certificate verification")

type tlsHandshakeTimeoutError struct {
	err error
}

func (e *tlsHandshakeTimeoutError) Error() string {
	return "tls: handshake timed out: " + e.err.Error()
}

func (e *tlsHandshakeTimeoutError) Unwrap() error {
	return e.err
}

func (e *tlsHandshakeTimeoutError) Timeout() bool {
	return true
}

// newTLSDialerWithAIA returns an http.Transport DialTLSContext function that preserves
// the exact target host (including IP literals omitted from RFC 6066 SNI), enforces a
// bounded TLS handshake timeout, negotiates ALPN ("h2", "http/1.1") when enableHTTP2 is
// true, and chases missing intermediate CA certificates via RFC 5280 AIA using the
// caller's request context.
func newTLSDialerWithAIA(
	rawDial func(ctx context.Context, network, addr string) (net.Conn, error),
	handshakeTimeout time.Duration,
	enableHTTP2 bool,
	roots *x509.CertPool,
	fetcher aiaCertFetcher,
) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("%w: invalid TLS address %q", ErrUnsafeURL, addr)
		}
		host = strings.Trim(strings.TrimSpace(host), "[]")
		if host == "" {
			return nil, errMissingTLSServerName
		}

		rawConn, err := rawDial(ctx, network, addr)
		if err != nil {
			return nil, err
		}

		handshakeCtx := ctx
		var cancel context.CancelFunc
		if handshakeTimeout > 0 {
			handshakeCtx, cancel = context.WithTimeout(ctx, handshakeTimeout)
			defer cancel()
		}

		var nextProtos []string
		if enableHTTP2 {
			nextProtos = []string{"h2", "http/1.1"}
		}

		tlsCfg := &tls.Config{
			MinVersion: tls.VersionTLS12,
			ServerName: host,
			NextProtos: nextProtos,
			// InsecureSkipVerify is set solely so VerifyConnection runs even when the peer
			// omits a required intermediate CA; VerifyConnection ALWAYS enforces full x509
			// chain + exact host/IP SAN verification against trusted roots.
			InsecureSkipVerify: true, //nolint:gosec // verified unconditionally against host in VerifyConnection
			VerifyConnection: func(cs tls.ConnectionState) error {
				return verifyPeerChainWithAIA(handshakeCtx, host, cs, roots, fetcher)
			},
		}

		tlsConn := tls.Client(rawConn, tlsCfg)
		if err := tlsConn.HandshakeContext(handshakeCtx); err != nil {
			_ = rawConn.Close()
			if ctx.Err() == nil && isTimeoutError(err) {
				return nil, &tlsHandshakeTimeoutError{err: err}
			}
			return nil, err
		}
		return tlsConn, nil
	}
}

func verifyPeerChainWithAIA(
	ctx context.Context,
	expectedHost string,
	cs tls.ConnectionState,
	roots *x509.CertPool,
	fetcher aiaCertFetcher,
) error {
	expectedHost = strings.Trim(strings.TrimSpace(expectedHost), "[]")
	if expectedHost == "" {
		return errMissingTLSServerName
	}
	if len(cs.PeerCertificates) == 0 {
		return errors.New("tls: server sent no certificates")
	}
	leaf := cs.PeerCertificates[0]
	intermediates := x509.NewCertPool()
	for _, cert := range cs.PeerCertificates[1:] {
		intermediates.AddCert(cert)
	}

	opts := x509.VerifyOptions{
		DNSName:       expectedHost,
		Intermediates: intermediates,
		Roots:         roots,
	}
	_, verifyErr := leaf.Verify(opts)
	if verifyErr == nil {
		return nil
	}

	var unknownAuth x509.UnknownAuthorityError
	if !errors.As(verifyErr, &unknownAuth) || fetcher == nil {
		return verifyErr
	}

	if ctx == nil {
		ctx = context.Background()
	}
	seenURLs := make(map[string]struct{})
	queue := []*x509.Certificate{leaf}
	for depth := 0; depth < maxAIADepth && len(queue) > 0; depth++ {
		var next []*x509.Certificate
		for _, cur := range queue {
			urlCount := 0
			for _, rawURL := range cur.IssuingCertificateURL {
				if urlCount >= maxAIAURLsPerCert {
					break
				}
				trimmed := strings.TrimSpace(rawURL)
				if trimmed == "" {
					continue
				}
				if _, dup := seenURLs[trimmed]; dup {
					continue
				}
				seenURLs[trimmed] = struct{}{}
				urlCount++

				if ctx.Err() != nil {
					return verifyErr
				}
				aiaCtx, cancel := context.WithTimeout(ctx, aiaFetchTimeout)
				fetched, fetchErr := fetcher(aiaCtx, trimmed)
				cancel()
				if fetchErr != nil || fetched == nil {
					continue
				}

				intermediates.AddCert(fetched)
				if _, err := leaf.Verify(opts); err == nil {
					return nil
				}
				next = append(next, fetched)
			}
		}
		queue = next
	}

	return verifyErr
}

// IsTLSCertError reports whether err represents a TLS X.509 certificate verification failure.
func IsTLSCertError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, errMissingTLSServerName) {
		return true
	}
	var (
		unknownAuth x509.UnknownAuthorityError
		certInvalid x509.CertificateInvalidError
		hostErr     x509.HostnameError
		verifyErr   *tls.CertificateVerificationError
	)
	return errors.As(err, &unknownAuth) ||
		errors.As(err, &certInvalid) ||
		errors.As(err, &hostErr) ||
		errors.As(err, &verifyErr)
}
