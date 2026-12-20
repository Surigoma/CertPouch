package distribution

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCABundle(t *testing.T) {
	publication := testPublication(t, time.Now())
	ca := publication.Policy.Issuer
	valid := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})
	normalized, certs, err := CABundle(append([]byte("\n  "), append(valid, '\n')...))
	if err != nil || !bytes.Equal(normalized, valid) || len(certs) != 1 || !certs[0].Equal(ca) {
		t.Fatalf("normalize CA PEM: %v", err)
	}
	if got, want := CertificateSHA256(ca), fmt.Sprintf("%x", sha256.Sum256(ca.Raw)); got != want {
		t.Fatalf("CA pin = %q, want %q", got, want)
	}
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"empty", []byte(" \n")},
		{"unparseable certificate", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: []byte("invalid DER")})},
		{"non-CA leaf", publication.Bundle.CertificatePEM},
		{"private key", publication.Bundle.PrivateKeyPEM},
		{"CA followed by private key", bytes.Join([][]byte{valid, publication.Bundle.PrivateKeyPEM}, nil)},
		{"CA followed by non-CA leaf", bytes.Join([][]byte{valid, publication.Bundle.CertificatePEM}, nil)},
		{"certificate with headers", pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Headers: map[string]string{"X-Test": "value"}, Bytes: ca.Raw})},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, parsed, err := CABundle(tc.data); err == nil || len(got) != 0 || len(parsed) != 0 {
				t.Fatalf("invalid CA input returned bundle bytes=%d, certificates=%d, err=%v", len(got), len(parsed), err)
			}
		})
	}
}

func TestCAEndpointContract(t *testing.T) {
	publication := testPublication(t, time.Now())
	bundle := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: publication.Policy.Issuer.Raw})
	protected, err := NewHandler([]Publication{publication}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, url, code string
		enabled                 bool
		status                  int
	}{
		{"public CA", "GET", "https://example.test/api/v1/ca", "", true, 200},
		{"disabled", "GET", "https://example.test/api/v1/ca", "unauthorized", false, 401},
		{"plaintext", "GET", "http://example.test/api/v1/ca", "https_required", true, 400},
		{"method", "POST", "https://example.test/api/v1/ca", "method_not_allowed", true, 405},
		{"query", "GET", "https://example.test/api/v1/ca?name=web", "invalid_request", true, 400},
		{"inventory still protected", "GET", "https://example.test/api/v1/certificates", "unauthorized", true, 401},
		{"metadata still protected", "GET", "https://example.test/api/v1/certificates/" + publication.Name + "/metadata", "unauthorized", true, 401},
		{"download still protected", "GET", "https://example.test/api/v1/certificates/" + publication.Name + "/download?version=" + publication.Version, "unauthorized", true, 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var enabledBundle []byte
			if tc.enabled {
				enabledBundle = bundle
			}
			w := httptest.NewRecorder()
			WithCAEndpoint(enabledBundle, protected).ServeHTTP(w, httptest.NewRequest(tc.method, tc.url, nil))
			if w.Code != tc.status || bytes.Contains(w.Body.Bytes(), []byte("PRIVATE KEY")) {
				t.Fatalf("status = %d, want %d; private key present = %t", w.Code, tc.status, bytes.Contains(w.Body.Bytes(), []byte("PRIVATE KEY")))
			}
			if tc.status == 200 {
				var got map[string]map[string]string
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || len(got) != 1 || len(got["artifacts"]) != 1 || got["artifacts"]["trust-ca.pem"] != string(bundle) {
					t.Fatal("CA endpoint did not return exactly the public trust CA artifact")
				}
				if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Content-Type") != "application/json" {
					t.Fatalf("unexpected response headers: %v", w.Header())
				}
			}
			if tc.code != "" {
				var got map[string]map[string]string
				if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got["error"]["code"] != tc.code {
					t.Fatalf("expected error code %q, got %s", tc.code, w.Body.String())
				}
			}
			if tc.status == http.StatusMethodNotAllowed && w.Header().Get("Allow") != http.MethodGet {
				t.Fatalf("Allow = %q, want GET", w.Header().Get("Allow"))
			}
		})
	}
}
