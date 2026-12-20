package client

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Surigoma/CertPouch/internal/distribution"
)

func TestFetchTrustAnchors(t *testing.T) {
	certPEM := func(certificate *x509.Certificate) []byte {
		return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw})
	}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: "Unrelated root"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		BasicConstraintsValid: true, IsCA: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	unrelated, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}

	var served []byte
	var servedMu sync.Mutex
	setServed := func(bundle []byte) {
		servedMu.Lock()
		defer servedMu.Unlock()
		served = bundle
	}
	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-CertPouch-Client-ID") != "" {
			t.Error("bootstrap request carried credentials")
		}
		servedMu.Lock()
		bundle := served
		servedMu.Unlock()
		distribution.WithCAEndpoint(bundle, http.NotFoundHandler()).ServeHTTP(w, r)
	})
	server.StartTLS()
	defer server.Close()
	serverCA := server.Certificate()
	serverRoots := x509.NewCertPool()
	serverRoots.AddCert(serverCA)
	serverPin := fmt.Sprintf("%x", sha256.Sum256(serverCA.Raw))
	unrelatedPin := fmt.Sprintf("%x", sha256.Sum256(unrelated.Raw))
	ctx := context.Background()

	setServed(bytes.Join([][]byte{certPEM(unrelated), certPEM(serverCA)}, nil))
	got, err := FetchTrustAnchors(ctx, server.URL, []string{serverPin}, nil)
	if err != nil || string(got) != string(certPEM(serverCA)) {
		t.Fatalf("pinned bundle without server CA: %q, %v", got, err)
	}
	if got, err := FetchTrustAnchors(ctx, server.URL, []string{unrelatedPin}, serverRoots); err != nil || string(got) != string(certPEM(unrelated)) {
		t.Fatalf("pinned bundle with verified TLS: %q, %v", got, err)
	}
	setServed(bytes.Join([][]byte{certPEM(unrelated), certPEM(serverCA), certPEM(unrelated)}, nil))
	if got, err := FetchTrustAnchors(ctx, server.URL, []string{serverPin, unrelatedPin}, nil); err != nil ||
		!bytes.Equal(got, append(certPEM(unrelated), certPEM(serverCA)...)) {
		t.Fatalf("multiple pinned CAs, including a duplicate in the response: %v", err)
	}

	for _, tc := range []struct {
		name   string
		served []byte
		pins   []string
		roots  *x509.CertPool
		want   string
	}{
		{"pin not served", certPEM(serverCA), []string{unrelatedPin}, nil, "does not contain every pinned certificate"},
		{"only one of two pins served", certPEM(serverCA), []string{serverPin, unrelatedPin}, nil, "does not contain every pinned certificate"},
		{"pinned CA did not issue the server certificate", certPEM(unrelated), []string{unrelatedPin}, nil, "not trusted by the pinned CA"},
		{"malformed pin", certPEM(serverCA), []string{strings.ToUpper(serverPin)}, nil, "lowercase SHA-256"},
		{"duplicate pin", certPEM(serverCA), []string{serverPin, serverPin}, nil, "distinct lowercase SHA-256"},
		{"no pins", certPEM(serverCA), nil, nil, "at least one CA pin"},
		{"untrusted server with server CA", certPEM(serverCA), []string{serverPin}, x509.NewCertPool(), "fetch CA bundle"},
		{"endpoint disabled", nil, []string{serverPin}, nil, "HTTP 404"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setServed(tc.served)
			if got, err := FetchTrustAnchors(ctx, server.URL, tc.pins, tc.roots); len(got) != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
	if _, err := FetchTrustAnchors(ctx, "http://"+strings.TrimPrefix(server.URL, "https://"), []string{serverPin}, nil); err == nil {
		t.Fatal("plain HTTP origin accepted")
	}
}

func TestFetchTrustAnchorsVerifiesServerLeaf(t *testing.T) {
	now := time.Now().UTC()
	caPublic, caKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Bootstrap test root"},
		NotBefore: now.Add(-3 * time.Hour), NotAfter: now.Add(3 * time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, caPublic, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(caDER)
	if err != nil {
		t.Fatal(err)
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	pin := fmt.Sprintf("%x", sha256.Sum256(caDER))
	leafPublic, leafKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name      string
		ip        net.IP
		end       time.Time
		wantError bool
	}{
		{"valid server", net.ParseIP("127.0.0.1"), now.Add(time.Hour), false},
		{"wrong IP SAN", net.ParseIP("192.0.2.10"), now.Add(time.Hour), true},
		{"expired server", net.ParseIP("127.0.0.1"), now.Add(-time.Hour), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			leaf := &x509.Certificate{
				SerialNumber: big.NewInt(2), NotBefore: now.Add(-2 * time.Hour), NotAfter: tc.end,
				IPAddresses: []net.IP{tc.ip}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
				KeyUsage: x509.KeyUsageDigitalSignature,
			}
			der, err := x509.CreateCertificate(rand.Reader, leaf, ca, leafPublic, caKey)
			if err != nil {
				t.Fatal(err)
			}
			server := httptest.NewUnstartedServer(distribution.WithCAEndpoint(caPEM, http.NotFoundHandler()))
			server.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: leafKey}}}
			server.StartTLS()
			defer server.Close()
			got, err := FetchTrustAnchors(t.Context(), server.URL, []string{pin}, nil)
			if tc.wantError {
				if len(got) != 0 || err == nil || !strings.Contains(err.Error(), "server TLS certificate is not trusted by the pinned CA") {
					t.Fatalf("expected invalid server certificate to be rejected: %v", err)
				}
			} else if err != nil || !bytes.Equal(got, caPEM) {
				t.Fatalf("valid CA-signed server certificate rejected: %v", err)
			}
		})
	}
}

func TestFetchTrustAnchorsRejectsInvalidResponses(t *testing.T) {
	redirectTarget := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("bootstrap followed a redirect")
	}))
	defer redirectTarget.Close()
	for _, tc := range []struct {
		name, body, want string
		redirect         bool
	}{
		{name: "malformed JSON", body: `{`, want: "invalid CA bundle response"},
		{name: "unknown response field", body: `{"artifacts":{},"extra":true}`, want: "invalid CA bundle response"},
		{name: "missing artifact", body: `{"artifacts":{}}`, want: "invalid CA bundle response"},
		{name: "wrong artifact", body: `{"artifacts":{"private-key.pem":"secret"}}`, want: "invalid CA bundle response"},
		{name: "extra artifact", body: `{"artifacts":{"trust-ca.pem":"CA","private-key.pem":"secret"}}`, want: "invalid CA bundle response"},
		{name: "invalid PEM", body: `{"artifacts":{"trust-ca.pem":"invalid"}}`, want: "only PEM certificates"},
		{name: "oversized response", body: strings.Repeat(" ", distribution.MaxDownloadBytes+1), want: "response too large"},
		{name: "redirect", redirect: true, want: "HTTP 307"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.redirect {
					http.Redirect(w, r, redirectTarget.URL, http.StatusTemporaryRedirect)
					return
				}
				w.Write([]byte(tc.body))
			}))
			defer server.Close()
			pin := fmt.Sprintf("%x", sha256.Sum256(server.Certificate().Raw))
			got, err := FetchTrustAnchors(t.Context(), server.URL, []string{pin}, nil)
			if len(got) != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("bundle length = %d, error = %v, want %q", len(got), err, tc.want)
			}
		})
	}
}
