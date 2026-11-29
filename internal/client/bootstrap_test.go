package client

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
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
	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("X-CertPouch-Client-ID") != "" {
			t.Error("bootstrap request carried credentials")
		}
		distribution.WithCAEndpoint(served, http.NotFoundHandler()).ServeHTTP(w, r)
	})
	server.StartTLS()
	defer server.Close()
	serverCA := server.Certificate()
	serverRoots := x509.NewCertPool()
	serverRoots.AddCert(serverCA)
	serverPin := distribution.CertificateSHA256(serverCA)
	unrelatedPin := distribution.CertificateSHA256(unrelated)
	ctx := context.Background()

	served = append(certPEM(unrelated), certPEM(serverCA)...)
	got, err := FetchTrustAnchors(ctx, server.URL, []string{serverPin}, nil)
	if err != nil || string(got) != string(certPEM(serverCA)) {
		t.Fatalf("pinned bundle without server CA: %q, %v", got, err)
	}
	if got, err := FetchTrustAnchors(ctx, server.URL, []string{unrelatedPin}, serverRoots); err != nil || string(got) != string(certPEM(unrelated)) {
		t.Fatalf("pinned bundle with verified TLS: %q, %v", got, err)
	}

	for _, tc := range []struct {
		name   string
		served []byte
		pins   []string
		roots  *x509.CertPool
		want   string
	}{
		{"pin not served", certPEM(serverCA), []string{unrelatedPin}, nil, "does not contain every pinned certificate"},
		{"pinned CA did not issue the server certificate", certPEM(unrelated), []string{unrelatedPin}, nil, "not trusted by the pinned CA"},
		{"malformed pin", certPEM(serverCA), []string{strings.ToUpper(serverPin)}, nil, "lowercase SHA-256"},
		{"no pins", certPEM(serverCA), nil, nil, "at least one CA pin"},
		{"untrusted server with server CA", certPEM(serverCA), []string{serverPin}, x509.NewCertPool(), "fetch CA bundle"},
		{"endpoint disabled", nil, []string{serverPin}, nil, "HTTP 404"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			served = tc.served
			if _, err := FetchTrustAnchors(ctx, server.URL, tc.pins, tc.roots); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want %q", err, tc.want)
			}
		})
	}
	if _, err := FetchTrustAnchors(ctx, "http://"+strings.TrimPrefix(server.URL, "https://"), []string{serverPin}, nil); err == nil {
		t.Fatal("plain HTTP origin accepted")
	}
}

func TestCABundleRejectsNonCertificates(t *testing.T) {
	if _, _, err := distribution.CABundle([]byte("-----BEGIN PRIVATE KEY-----\nAA==\n-----END PRIVATE KEY-----\n")); err == nil {
		t.Fatal("private key accepted in CA bundle")
	}
}
