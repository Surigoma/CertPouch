package client

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Surigoma/CertPouch/internal/distribution"
)

// FetchTrustAnchors retrieves the server's public CA bundle and keeps only the
// certificates whose SHA-256 the operator supplied out of band.
//
// With serverRoots, the TLS connection is verified normally. Without it, the
// handshake cannot be verified until the bundle is known, so the request
// carries no credentials, and nothing is returned unless the pinned bundle
// then verifies the server certificate for the origin's host name. Either way
// the result is trusted only through the pins, never through the connection.
func FetchTrustAnchors(ctx context.Context, origin string, pins []string, serverRoots *x509.CertPool) ([]byte, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.EscapedPath() != "" && u.EscapedPath() != "/") || u.RawQuery != "" ||
		u.ForceQuery || strings.Contains(origin, "#") {
		return nil, fmt.Errorf("expected an HTTPS server origin")
	}
	wanted := make(map[string]bool, len(pins))
	for _, pin := range pins {
		if !digestPattern.MatchString(pin) || wanted[pin] {
			return nil, fmt.Errorf("CA pins must be distinct lowercase SHA-256 hex values")
		}
		wanted[pin] = true
	}
	if len(wanted) == 0 {
		return nil, fmt.Errorf("at least one CA pin is required")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if serverRoots != nil {
		tlsConfig.RootCAs = serverRoots.Clone()
	} else {
		// Verified after the response against the pinned bundle; see above.
		tlsConfig.InsecureSkipVerify = true
	}
	httpClient := &http.Client{
		Transport: &http.Transport{TLSClientConfig: tlsConfig, Proxy: nil},
		Timeout:   60 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	defer httpClient.CloseIdleConnections()
	endpoint := *u
	endpoint.Path = distribution.CAPath
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return nil, err
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("fetch CA bundle: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch CA bundle: HTTP %d (is distribution.ca_endpoint enabled?)", response.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, distribution.MaxDownloadBytes+1))
	if err != nil || len(body) > distribution.MaxDownloadBytes {
		return nil, fmt.Errorf("read CA bundle: response too large or unreadable")
	}
	var decoded distribution.CAResponse
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil || decoder.More() || len(decoded.Artifacts) != 1 {
		return nil, fmt.Errorf("invalid CA bundle response")
	}
	bundle, ok := decoded.Artifacts[distribution.CAArtifact]
	if !ok {
		return nil, fmt.Errorf("invalid CA bundle response")
	}
	_, certificates, err := distribution.CABundle([]byte(bundle))
	if err != nil {
		return nil, err
	}
	var pinned bytes.Buffer
	pool := x509.NewCertPool()
	matched := make(map[string]bool, len(wanted))
	for _, certificate := range certificates {
		pin := distribution.CertificateSHA256(certificate)
		if !wanted[pin] || matched[pin] {
			continue
		}
		matched[pin] = true
		pool.AddCert(certificate)
		if err := pem.Encode(&pinned, &pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw}); err != nil {
			return nil, err
		}
	}
	if len(matched) != len(wanted) {
		return nil, fmt.Errorf("the server CA bundle does not contain every pinned certificate")
	}
	if serverRoots == nil {
		state := response.TLS
		if state == nil || len(state.PeerCertificates) == 0 {
			return nil, fmt.Errorf("missing server TLS certificate")
		}
		intermediates := x509.NewCertPool()
		for _, certificate := range state.PeerCertificates[1:] {
			intermediates.AddCert(certificate)
		}
		if _, err := state.PeerCertificates[0].Verify(x509.VerifyOptions{
			DNSName: u.Hostname(), Roots: pool, Intermediates: intermediates,
			KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}); err != nil {
			return nil, fmt.Errorf("server TLS certificate is not trusted by the pinned CA (use --server-ca if it uses another CA): %w", err)
		}
	}
	return pinned.Bytes(), nil
}
