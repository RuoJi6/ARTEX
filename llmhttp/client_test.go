package llmhttp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestNewClientUsesNativeSOCKS5Proxy(t *testing.T) {
	client, err := NewClient("socks5://user:pass@127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	wrapper, ok := client.Transport.(*headerTransport)
	if !ok {
		t.Fatalf("transport type=%T", client.Transport)
	}
	transport := wrapper.Transport
	if transport == nil || transport.Proxy == nil {
		t.Fatal("wrapped *http.Transport or its Proxy func is nil")
	}
	proxyURL, err := transport.Proxy(httptest.NewRequest(http.MethodGet, "https://target.invalid", nil))
	if err != nil {
		t.Fatal(err)
	}
	if proxyURL == nil || proxyURL.Scheme != "socks5" || proxyURL.Host != "127.0.0.1" || proxyURL.User.String() != "user:pass" {
		t.Fatalf("proxy URL=%v", proxyURL)
	}
}

// TestNewClientSetsAliyunMaaSHeader verifies that requests whose URL hostname is
// a subdomain of maas.aliyuncs.com (including nested subdomains; case-insensitive,
// any port) carry the X-AAA header, while other hosts, including the bare
// maas.aliyuncs.com host, look-alikes, and hosts that only appear in the path or
// userinfo, do not. A local httptest server acts as the HTTP forward proxy so no
// external network is used.
func TestNewClientSetsAliyunMaaSHeader(t *testing.T) {
	const (
		headerName  = "X-AAA"
		headerValue = "Juest A Test" // Go trims surrounding whitespace on the wire.
	)

	type observed struct {
		host   string
		values []string
	}
	var (
		mu   sync.Mutex
		seen []observed
	)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, observed{host: r.URL.Host, values: r.Header.Values(headerName)})
		mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	defer proxy.Close()

	client, err := NewClient(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		url  string
		want bool
	}{
		{"subdomain", "http://cn.maas.aliyuncs.com/v1/chat/completions", true},
		{"nested subdomain", "http://a.b.maas.aliyuncs.com/v1", true},
		{"mixed case subdomain", "http://CN.Maas.AliyunCS.com/v1", true},
		{"upper case subdomain", "http://CN.MAAS.ALIYUNCS.COM/v1", true},
		{"subdomain with port", "http://x.maas.aliyuncs.com:8443/v1/chat/completions", true},
		{"mixed case nested subdomain with port", "http://A.b.MAAS.aliyuncs.Com:80/v1", true},
		{"bare host", "http://maas.aliyuncs.com/v1/chat/completions", false},
		{"bare host mixed case", "http://MAAS.Aliyuncs.COM/v1", false},
		{"bare host with port", "http://maas.aliyuncs.com:8443/v1", false},
		{"other provider", "http://api.openai.com/v1/chat/completions", false},
		{"parent domain", "http://aliyuncs.com/v1", false},
		{"prefix look-alike", "http://xmaas.aliyuncs.com/v1", false},
		{"subdomain prefix look-alike", "http://cn.xmaas.aliyuncs.com/v1", false},
		{"suffix look-alike", "http://maas.aliyuncs.com.evil.test/v1", false},
		{"subdomain suffix look-alike", "http://cn.maas.aliyuncs.com.evil.test/v1", false},
		{"host in path", "http://example.test/maas.aliyuncs.com", false},
		{"subdomain in path", "http://example.test/cn.maas.aliyuncs.com/v1", false},
		{"host in userinfo", "http://maas.aliyuncs.com@example.test/v1", false},
		{"subdomain in userinfo", "http://cn.maas.aliyuncs.com@example.test/v1", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mu.Lock()
			seen = nil
			mu.Unlock()

			req, err := http.NewRequest(http.MethodPost, tc.url, strings.NewReader("{}"))
			if err != nil {
				t.Fatal(err)
			}
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("request via local proxy failed: %v", err)
			}
			resp.Body.Close()

			mu.Lock()
			got := append([]observed(nil), seen...)
			mu.Unlock()
			if len(got) != 1 {
				t.Fatalf("proxy saw %d requests, want 1", len(got))
			}
			if !strings.EqualFold(got[0].host, req.URL.Host) {
				t.Fatalf("proxy saw host %q, want %q", got[0].host, req.URL.Host)
			}
			if tc.want {
				if len(got[0].values) != 1 || got[0].values[0] != headerValue {
					t.Fatalf("%s=%q, want exactly [%q]", headerName, got[0].values, headerValue)
				}
			} else if len(got[0].values) != 0 {
				t.Fatalf("%s=%q, want header absent", headerName, got[0].values)
			}
		})
	}
}
