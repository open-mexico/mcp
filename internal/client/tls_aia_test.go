package client

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type testPKIChain struct {
	rootCert  *x509.Certificate
	rootDER   []byte
	rootKey   *ecdsa.PrivateKey
	interCert *x509.Certificate
	interDER  []byte
	interKey  *ecdsa.PrivateKey
	leafCert  *x509.Certificate
	leafDER   []byte
	leafKey   *ecdsa.PrivateKey
	rootPool  *x509.CertPool
}

func generateTestPKI(t *testing.T, aiaURL string, leafNotAfter time.Time, dnsNames []string) testPKIChain {
	t.Helper()
	now := time.Now()
	if leafNotAfter.IsZero() {
		leafNotAfter = now.Add(time.Hour)
	}
	if len(dnsNames) == 0 {
		dnsNames = []string{"localhost"}
	}

	rootKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate root key: %v", err)
	}
	rootTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "Test Root CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	rootDER, err := x509.CreateCertificate(rand.Reader, rootTmpl, rootTmpl, &rootKey.PublicKey, rootKey)
	if err != nil {
		t.Fatalf("create root cert: %v", err)
	}
	rootCert, err := x509.ParseCertificate(rootDER)
	if err != nil {
		t.Fatalf("parse root cert: %v", err)
	}

	interKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate intermediate key: %v", err)
	}
	interTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(2),
		Subject:               pkix.Name{CommonName: "Test Intermediate CA"},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(12 * time.Hour),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	interDER, err := x509.CreateCertificate(rand.Reader, interTmpl, rootCert, &interKey.PublicKey, rootKey)
	if err != nil {
		t.Fatalf("create intermediate cert: %v", err)
	}
	interCert, err := x509.ParseCertificate(interDER)
	if err != nil {
		t.Fatalf("parse intermediate cert: %v", err)
	}

	leafKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate leaf key: %v", err)
	}
	leafTmpl := &x509.Certificate{
		SerialNumber:          big.NewInt(3),
		Subject:               pkix.Name{CommonName: dnsNames[0]},
		DNSNames:              dnsNames,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore:             now.Add(-2 * time.Hour),
		NotAfter:              leafNotAfter,
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
	}
	if aiaURL != "" {
		leafTmpl.IssuingCertificateURL = []string{aiaURL}
	}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTmpl, interCert, &leafKey.PublicKey, interKey)
	if err != nil {
		t.Fatalf("create leaf cert: %v", err)
	}
	leafCert, err := x509.ParseCertificate(leafDER)
	if err != nil {
		t.Fatalf("parse leaf cert: %v", err)
	}

	pool := x509.NewCertPool()
	pool.AddCert(rootCert)
	return testPKIChain{
		rootCert:  rootCert,
		rootDER:   rootDER,
		rootKey:   rootKey,
		interCert: interCert,
		interDER:  interDER,
		interKey:  interKey,
		leafCert:  leafCert,
		leafDER:   leafDER,
		leafKey:   leafKey,
		rootPool:  pool,
	}
}

func TestAIAVerifyConnection_RecoversMissingAndWrongIntermediate(t *testing.T) {
	tests := []struct {
		name              string
		servePEM          bool
		includeWrongInter bool
	}{
		{name: "missing intermediate DER", servePEM: false, includeWrongInter: false},
		{name: "outdated wrong intermediate PEM", servePEM: true, includeWrongInter: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var aiaHits atomic.Int32
			var interPayload []byte
			aiaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				aiaHits.Add(1)
				w.Header().Set("Content-Type", "application/pkix-cert")
				_, _ = w.Write(interPayload)
			}))
			defer aiaSrv.Close()

			pki := generateTestPKI(t, aiaSrv.URL+"/intermediate.crt", time.Time{}, []string{"localhost"})
			if tc.servePEM {
				interPayload = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pki.interDER})
			} else {
				interPayload = pki.interDER
			}

			certs := [][]byte{pki.leafDER}
			if tc.includeWrongInter {
				// Simulate Apache sending an unrelated/old intermediate chain (like Sectigo on a DigiCert leaf).
				unrelated := generateTestPKI(t, "", time.Time{}, []string{"unrelated.example"})
				certs = append(certs, unrelated.interDER)
			}

			tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("ok"))
			}))
			tlsSrv.TLS = &tls.Config{
				MinVersion: tls.VersionTLS12,
				Certificates: []tls.Certificate{{
					Certificate: certs,
					PrivateKey:  pki.leafKey,
				}},
			}
			tlsSrv.StartTLS()
			defer tlsSrv.Close()

			cache := newAIACertCache()
			httpCli := &http.Client{
				Timeout: 5 * time.Second,
				Transport: &http.Transport{
					DisableKeepAlives: true,
					ForceAttemptHTTP2: true,
					DialTLSContext: newTLSDialerWithAIA(
						(&net.Dialer{Timeout: 5 * time.Second}).DialContext,
						5*time.Second,
						true,
						pki.rootPool,
						newAIAFetcher(true, cache),
					),
				},
			}

			// Perform two separate TLS handshakes; the second must reuse the cached intermediate.
			for i := range 2 {
				resp, err := httpCli.Get(tlsSrv.URL)
				if err != nil {
					t.Fatalf("attempt %d: expected AIA recovery to succeed, got %v", i+1, err)
				}
				_ = resp.Body.Close()
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("attempt %d: expected 200, got %d", i+1, resp.StatusCode)
				}
			}
			if got := aiaHits.Load(); got != 1 {
				t.Fatalf("expected AIA endpoint to be fetched once (cached), got %d", got)
			}
		})
	}
}

func TestAIAVerifyConnection_RejectsUntrustedRootAndInvalidCerts(t *testing.T) {
	t.Run("untrusted root is never trusted via AIA", func(t *testing.T) {
		var interDER []byte
		aiaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(interDER)
		}))
		defer aiaSrv.Close()

		untrusted := generateTestPKI(t, aiaSrv.URL+"/untrusted-inter.crt", time.Time{}, []string{"localhost"})
		interDER = untrusted.interDER

		trusted := generateTestPKI(t, "", time.Time{}, []string{"other.example"})

		tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		tlsSrv.TLS = &tls.Config{
			MinVersion: tls.VersionTLS12,
			Certificates: []tls.Certificate{{
				Certificate: [][]byte{untrusted.leafDER},
				PrivateKey:  untrusted.leafKey,
			}},
		}
		tlsSrv.StartTLS()
		defer tlsSrv.Close()

		httpCli := &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				DialTLSContext: newTLSDialerWithAIA(
					(&net.Dialer{Timeout: 5 * time.Second}).DialContext,
					5*time.Second,
					true,
					trusted.rootPool,
					newAIAFetcher(true, newAIACertCache()),
				),
			},
		}
		resp, err := httpCli.Get(tlsSrv.URL)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err == nil {
			t.Fatal("expected untrusted root certificate to be rejected")
		}
		if !IsTLSCertError(err) {
			t.Fatalf("expected IsTLSCertError(err)=true, got %v", err)
		}
	})

	t.Run("expired leaf rejected without AIA fetch", func(t *testing.T) {
		var aiaHits atomic.Int32
		aiaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			aiaHits.Add(1)
		}))
		defer aiaSrv.Close()

		pki := generateTestPKI(t, aiaSrv.URL+"/inter.crt", time.Now().Add(-time.Minute), []string{"localhost"})

		tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		tlsSrv.TLS = &tls.Config{
			MinVersion: tls.VersionTLS12,
			Certificates: []tls.Certificate{{
				Certificate: [][]byte{pki.leafDER, pki.interDER},
				PrivateKey:  pki.leafKey,
			}},
		}
		tlsSrv.StartTLS()
		defer tlsSrv.Close()

		httpCli := &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				DialTLSContext: newTLSDialerWithAIA(
					(&net.Dialer{Timeout: 5 * time.Second}).DialContext,
					5*time.Second,
					true,
					pki.rootPool,
					newAIAFetcher(true, newAIACertCache()),
				),
			},
		}
		resp, err := httpCli.Get(tlsSrv.URL)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err == nil {
			t.Fatal("expected expired certificate to be rejected")
		}
		if !IsTLSCertError(err) {
			t.Fatalf("expected IsTLSCertError(err)=true, got %v", err)
		}
		if aiaHits.Load() != 0 {
			t.Fatalf("expected 0 AIA hits for expired leaf, got %d", aiaHits.Load())
		}
	})

	t.Run("non-CA cert from AIA rejected", func(t *testing.T) {
		var leafDER []byte
		aiaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write(leafDER)
		}))
		defer aiaSrv.Close()

		pki := generateTestPKI(t, aiaSrv.URL+"/leaf.crt", time.Time{}, []string{"localhost"})
		leafDER = pki.leafDER

		fetcher := newAIAFetcher(true, newAIACertCache())
		if _, err := fetcher(context.Background(), aiaSrv.URL+"/leaf.crt"); err == nil {
			t.Fatal("expected non-CA certificate from AIA to be rejected")
		}
	})
}

func TestAIAFetcher_SSRFGuards(t *testing.T) {
	fetcher := newAIAFetcher(false, newAIACertCache())
	blocked := []string{
		"http://127.0.0.1/ca.crt",
		"http://169.254.169.254/latest/meta-data/",
		"http://cacerts.example.com:8443/ca.crt",
		"http://user:pass@cacerts.example.com/ca.crt",
		"file:///etc/passwd",
		"",
	}
	for _, rawURL := range blocked {
		_, err := fetcher(context.Background(), rawURL)
		if !errors.Is(err, ErrUnsafeURL) {
			t.Errorf("url %q: expected ErrUnsafeURL, got %v", rawURL, err)
		}
	}
}

func TestClient_DoOnceDoesNotRetryTLSCertErrors(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer tlsSrv.Close()

	var attempts atomic.Int32
	cli := New(Options{
		Timeout:                  3 * time.Second,
		MaxAttempts:              3,
		BaseBackoff:              time.Millisecond,
		AllowPrivatePreviewHosts: true,
		UpstreamLogHook: func(ev UpstreamLogEvent) {
			attempts.Add(1)
		},
	})

	var dst map[string]any
	err := cli.GetJSON(context.Background(), tlsSrv.URL+"/api", &dst)
	if err == nil {
		t.Fatal("expected self-signed TLS server to fail verification")
	}
	if !IsTLSCertError(err) {
		t.Fatalf("expected IsTLSCertError(err)=true, got %v", err)
	}
	if got := attempts.Load(); got != 1 {
		t.Fatalf("expected 1 attempt (no retry on TLS cert error), got %d", got)
	}
}

func TestTLSDialerWithAIA_EnforcesIPLiteralSANAndNegotiatesHTTP2(t *testing.T) {
	t.Run("rejects IP literal connection when certificate lacks matching IP SAN", func(t *testing.T) {
		pki := generateTestPKI(t, "", time.Time{}, []string{"valid-domain.example"})
		// Re-issue leaf certificate WITHOUT 127.0.0.1 IPAddresses SAN.
		noIPLeafTmpl := &x509.Certificate{
			SerialNumber:          big.NewInt(99),
			Subject:               pkix.Name{CommonName: "valid-domain.example"},
			DNSNames:              []string{"valid-domain.example"},
			NotBefore:             time.Now().Add(-time.Hour),
			NotAfter:              time.Now().Add(time.Hour),
			KeyUsage:              x509.KeyUsageDigitalSignature,
			ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
			BasicConstraintsValid: true,
		}
		noIPLeafDER, err := x509.CreateCertificate(rand.Reader, noIPLeafTmpl, pki.interCert, &pki.leafKey.PublicKey, pki.interKey)
		if err != nil {
			t.Fatalf("create leaf without IP SAN: %v", err)
		}

		tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		tlsSrv.TLS = &tls.Config{
			MinVersion: tls.VersionTLS12,
			Certificates: []tls.Certificate{{
				Certificate: [][]byte{noIPLeafDER, pki.interDER},
				PrivateKey:  pki.leafKey,
			}},
		}
		tlsSrv.StartTLS()
		defer tlsSrv.Close()

		httpCli := &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				ForceAttemptHTTP2: true,
				DialTLSContext: newTLSDialerWithAIA(
					(&net.Dialer{Timeout: 5 * time.Second}).DialContext,
					5*time.Second,
					true,
					pki.rootPool,
					newAIAFetcher(true, newAIACertCache()),
				),
			},
		}
		resp, err := httpCli.Get(tlsSrv.URL)
		if resp != nil {
			_ = resp.Body.Close()
		}
		if err == nil {
			t.Fatal("expected certificate without 127.0.0.1 IP SAN to be rejected on IP-literal HTTPS URL")
		}
		var hostErr x509.HostnameError
		if !errors.As(err, &hostErr) || !IsTLSCertError(err) {
			t.Fatalf("expected x509.HostnameError, got %T: %v", err, err)
		}
	})

	t.Run("verifyPeerChainWithAIA fails closed on empty expectedHost", func(t *testing.T) {
		pki := generateTestPKI(t, "", time.Time{}, []string{"localhost"})
		err := verifyPeerChainWithAIA(context.Background(), "", tls.ConnectionState{
			ServerName:       "",
			PeerCertificates: []*x509.Certificate{pki.leafCert, pki.interCert},
		}, pki.rootPool, nil)
		if !errors.Is(err, errMissingTLSServerName) || !IsTLSCertError(err) {
			t.Fatalf("expected fail-closed errMissingTLSServerName, got %v", err)
		}
	})

	t.Run("negotiates HTTP/2 ALPN with AIA recovery over DialTLSContext", func(t *testing.T) {
		var interDER []byte
		aiaSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write(interDER)
		}))
		defer aiaSrv.Close()

		pki := generateTestPKI(t, aiaSrv.URL+"/inter.crt", time.Time{}, []string{"localhost"})
		interDER = pki.interDER

		tlsSrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		tlsSrv.EnableHTTP2 = true
		tlsSrv.TLS = &tls.Config{
			MinVersion: tls.VersionTLS12,
			Certificates: []tls.Certificate{{
				Certificate: [][]byte{pki.leafDER},
				PrivateKey:  pki.leafKey,
			}},
		}
		tlsSrv.StartTLS()
		defer tlsSrv.Close()

		httpCli := &http.Client{
			Timeout: 5 * time.Second,
			Transport: &http.Transport{
				ForceAttemptHTTP2: true,
				HTTP2:             newHTTP2Config(5 * time.Second),
				DialTLSContext: newTLSDialerWithAIA(
					(&net.Dialer{Timeout: 5 * time.Second}).DialContext,
					5*time.Second,
					true,
					pki.rootPool,
					newAIAFetcher(true, newAIACertCache()),
				),
			},
		}
		resp, err := httpCli.Get(tlsSrv.URL)
		if err != nil {
			t.Fatalf("expected HTTP/2 + AIA request to succeed, got %v", err)
		}
		_ = resp.Body.Close()
		if resp.ProtoMajor != 2 {
			t.Fatalf("expected negotiated protocol HTTP/2, got %s", resp.Proto)
		}
	})
}
