package distribution

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/http"
)

// CAPath serves the public trust anchors that clients pin during setup.
const CAPath = "/api/v1/ca"

// CAArtifact is the only key in a CA response.
const CAArtifact = "trust-ca.pem"

// CAResponse carries public CA certificates only, never private keys.
type CAResponse struct {
	Artifacts map[string]string `json:"artifacts"`
}

// CABundle normalizes PEM input to CERTIFICATE blocks of CA certificates.
// Unrelated blocks, such as keys accidentally kept in the same file, are
// rejected rather than silently dropped, so they are never served.
func CABundle(data []byte) ([]byte, []*x509.Certificate, error) {
	var out bytes.Buffer
	var certificates []*x509.Certificate
	for rest := bytes.TrimSpace(data); len(rest) != 0; rest = bytes.TrimSpace(rest) {
		var block *pem.Block
		block, rest = pem.Decode(rest)
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return nil, nil, fmt.Errorf("CA bundle must contain only PEM certificates")
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !certificate.IsCA {
			return nil, nil, fmt.Errorf("CA bundle contains an invalid or non-CA certificate")
		}
		certificates = append(certificates, certificate)
		if err := pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw}); err != nil {
			return nil, nil, err
		}
	}
	if len(certificates) == 0 {
		return nil, nil, fmt.Errorf("CA bundle contains no certificates")
	}
	return out.Bytes(), certificates, nil
}

// CertificateSHA256 is the pin format: lowercase hex SHA-256 of the DER.
func CertificateSHA256(certificate *x509.Certificate) string {
	sum := sha256.Sum256(certificate.Raw)
	return hex.EncodeToString(sum[:])
}

// WithCAEndpoint answers CAPath without authentication and passes every
// other request to next. A nil bundle leaves next unchanged.
func WithCAEndpoint(bundle []byte, next http.Handler) http.Handler {
	if bundle == nil {
		return next
	}
	body := CAResponse{Artifacts: map[string]string{CAArtifact: string(bundle)}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != CAPath {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch {
		case r.TLS == nil:
			writeError(w, http.StatusBadRequest, "https_required")
		case r.Method != http.MethodGet:
			w.Header().Set("Allow", http.MethodGet)
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed")
		case r.URL.RawQuery != "":
			writeError(w, http.StatusBadRequest, "invalid_request")
		default:
			writeJSON(w, http.StatusOK, body)
		}
	})
}
