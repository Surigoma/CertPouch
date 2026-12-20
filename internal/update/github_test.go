package update

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestReleaseRedirectPolicy(t *testing.T) {
	for _, tc := range []struct {
		name, target string
		prior        int
		allowed      bool
	}{
		{"GitHub", "https://github.com/release", 0, true},
		{"API", "https://api.github.com/release", 1, true},
		{"download CDN", "https://release-assets.githubusercontent.com:443/archive", 4, true},
		{"objects CDN", "https://objects.githubusercontent.com/archive", 0, true},
		{"HTTP", "http://github.com/release", 0, false},
		{"unexpected port", "https://github.com:8443/release", 0, false},
		{"credentials", "https://user:password@github.com/release", 0, false},
		{"foreign host", "https://github.com.example.test/release", 0, false},
		{"redirect limit", "https://github.com/release", 5, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u, err := url.Parse(tc.target)
			if err != nil {
				t.Fatal(err)
			}
			err = githubClient().client.CheckRedirect(&http.Request{URL: u}, make([]*http.Request, tc.prior))
			if (err == nil) != tc.allowed {
				t.Fatalf("redirect policy error = %v", err)
			}
		})
	}
}

func TestLatestRejectsUnavailableOrInvalidResponse(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		respond    func() (*http.Response, error)
	}{
		{"transport failure", "GitHub HTTPS request failed", func() (*http.Response, error) { return nil, errors.New("signed-query-secret") }},
		{"non-success status", "status 403", func() (*http.Response, error) { return testResponse(403, "denied"), nil }},
		{"declared size above limit", "oversized response", func() (*http.Response, error) {
			resp := testResponse(200, "")
			resp.ContentLength = maxMetadataBytes + 1
			return resp, nil
		}},
		{"stream above limit", "exceeds the size limit", func() (*http.Response, error) {
			resp := testResponse(200, strings.Repeat(" ", maxMetadataBytes+1))
			resp.ContentLength = -1
			return resp, nil
		}},
		{"malformed JSON", "did not return a stable release", func() (*http.Response, error) { return testResponse(200, "{"), nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := github{client: &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method != http.MethodGet || r.Header.Get("Accept") != "application/vnd.github+json" || r.Header.Get("User-Agent") != "CertPouch" {
					t.Fatal("unexpected release metadata request")
				}
				return tc.respond()
			})}}
			tag, newer, err := g.latest(t.Context(), "v1.2.3")
			if tag != "" || newer || err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "signed-query-secret") {
				t.Fatalf("unsafe release result: tag=%q newer=%t err=%v", tag, newer, err)
			}
		})
	}
}

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func testResponse(status int, content string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(content)), ContentLength: int64(len(content))}
}

func TestLatestRequiresNewerStableRelease(t *testing.T) {
	for _, tc := range []struct {
		current, response string
		newer, rejected   bool
	}{
		{"v0.2.1", `{"tag_name":"v0.10.0"}`, true, false},
		{"v0.10.0", `{"tag_name":"v0.2.1"}`, false, false},
		{"v0.2.1", `{"tag_name":"v0.2.1"}`, false, false},
		{"v0.2.1", `{"tag_name":"v1.0.0","draft":true}`, false, true},
		{"v0.2.1", `{"tag_name":"v1.0.0","prerelease":true}`, false, true},
		{"v0.2.1", `{"tag_name":"v1.0.0-rc.1"}`, false, true},
		{"dev", "", false, true},
	} {
		calls := 0
		g := github{client: &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.String() != latestURL || r.Header.Get("Authorization") != "" {
				t.Fatalf("unexpected request to %s", r.URL)
			}
			return testResponse(http.StatusOK, tc.response), nil
		})}}
		if tag, got, err := g.latest(t.Context(), tc.current); got != tc.newer || (err != nil) != tc.rejected {
			t.Errorf("current %s, response %q: tag=%s, newer=%t, err=%v", tc.current, tc.response, tag, got, err)
		}
		if tc.current == "dev" && calls != 0 {
			t.Error("untagged executable contacted GitHub")
		}
	}
}

func TestArchiveChecksumRejectsMissingInvalidAndDuplicateEntries(t *testing.T) {
	const name = "certpouch-linux-amd64.tar.gz"
	hash := strings.Repeat("a", 64)
	valid := fmt.Sprintf("%s  %s\n", hash, name)
	if got, err := archiveChecksum(strings.NewReader(valid), name); got != hash || err != nil {
		t.Fatalf("valid checksum = %s, %v", got, err)
	}
	for _, text := range []string{"", valid + valid, fmt.Sprintf("bad  %s\n", name)} {
		if _, err := archiveChecksum(strings.NewReader(text), name); err == nil {
			t.Errorf("accepted invalid checksum file %q", text)
		}
	}
}
