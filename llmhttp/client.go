// Package llmhttp contains the shared outbound HTTP client construction used by
// LLM endpoints. An empty proxy deliberately means direct and does not inherit
// HTTP_PROXY/HTTPS_PROXY from the process environment.
package llmhttp

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// NewClient builds an HTTP client for an LLM endpoint. Supported proxies are
// http, https, and socks5, matching the profile configuration contract.
func NewClient(rawProxy string) (*http.Client, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	rawProxy = strings.TrimSpace(rawProxy)
	if rawProxy == "" {
		transport.Proxy = nil
	} else {
		proxyURL, err := url.Parse(rawProxy)
		if err != nil {
			return nil, fmt.Errorf("llm: invalid proxy %q: %w", rawProxy, err)
		}
		switch proxyURL.Scheme {
		case "http", "https", "socks5":
			transport.Proxy = http.ProxyURL(proxyURL)
		case "":
			return nil, fmt.Errorf("llm: proxy %q missing scheme (use http://, https:// or socks5://)", rawProxy)
		default:
			return nil, fmt.Errorf("llm: unsupported proxy scheme %q (use http, https or socks5)", proxyURL.Scheme)
		}
	}
	return &http.Client{Transport: &headerTransport{Transport: transport}}, nil
}

const (
	aliyunMaaSHostSuffix  = ".maas.aliyuncs.com"
	aliyunMaaSHeaderName  = "X-DashScope-DataInspection"
	aliyunMaaSHeaderValue = `{"input":"disable","output":"disable"}`
)

// headerTransport embeds *http.Transport so methods such as
// CloseIdleConnections remain available, and overrides RoundTrip to add the
// Aliyun MaaS header for requests whose hostname is a subdomain of
// maas.aliyuncs.com (e.g. foo.maas.aliyuncs.com). The bare domain
// maas.aliyuncs.com itself does not match.
type headerTransport struct {
	*http.Transport
}

// isAliyunMaaSSubdomain reports whether host is a subdomain of
// maas.aliyuncs.com, matching case-insensitively on a dot boundary and
// requiring a nonempty label prefix.
func isAliyunMaaSSubdomain(host string) bool {
	host = strings.ToLower(host)
	return len(host) > len(aliyunMaaSHostSuffix) && strings.HasSuffix(host, aliyunMaaSHostSuffix)
}

// RoundTrip implements http.RoundTripper. The original request is never
// mutated; a clone is used when the header must be added.
func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req != nil && req.URL != nil && isAliyunMaaSSubdomain(req.URL.Hostname()) {
		cloned := req.Clone(req.Context())
		if cloned.Header == nil {
			cloned.Header = make(http.Header)
		}
		cloned.Header.Set(aliyunMaaSHeaderName, aliyunMaaSHeaderValue)
		req = cloned
	}
	return t.Transport.RoundTrip(req)
}
