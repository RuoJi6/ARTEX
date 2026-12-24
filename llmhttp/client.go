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
	aliyunMaaSHost        = "maas.aliyuncs.com"
	aliyunMaaSHeaderName  = "X-AAA"
	aliyunMaaSHeaderValue = "Juest A Test "
)

// headerTransport embeds *http.Transport so methods such as
// CloseIdleConnections remain available, and overrides RoundTrip to add the
// Aliyun MaaS header for requests whose hostname is exactly maas.aliyuncs.com.
type headerTransport struct {
	*http.Transport
}

// RoundTrip implements http.RoundTripper. The original request is never
// mutated; a clone is used when the header must be added.
func (t *headerTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req != nil && req.URL != nil && strings.EqualFold(req.URL.Hostname(), aliyunMaaSHost) {
		cloned := req.Clone(req.Context())
		if cloned.Header == nil {
			cloned.Header = make(http.Header)
		}
		cloned.Header.Set(aliyunMaaSHeaderName, aliyunMaaSHeaderValue)
		req = cloned
	}
	return t.Transport.RoundTrip(req)
}
