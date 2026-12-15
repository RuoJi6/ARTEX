package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func envValue(env []string, key string) string {
	for _, kv := range env {
		if strings.HasPrefix(kv, key+"=") {
			return strings.TrimPrefix(kv, key+"=")
		}
	}
	return ""
}

// Everything else in the shell honours the CA env vars proxyEnv exports. wget
// does not read any of them, so a plain `wget https://…` through the recording
// proxy failed certificate verification while curl and python worked.
func TestProxyEnvMakesWgetTrustTheMITMCA(t *testing.T) {
	dir := t.TempDir()
	ca := filepath.Join(dir, "mitmproxy-ca-cert.pem")
	if err := os.WriteFile(ca, []byte("-----BEGIN CERTIFICATE-----\nxx\n-----END CERTIFICATE-----\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := proxyEnv("http://127.0.0.1:8080", ca)
	if got := envValue(env, "SSL_CERT_FILE"); got != ca {
		t.Fatalf("SSL_CERT_FILE = %q, want %q", got, ca)
	}
	rc := envValue(env, "WGETRC")
	if rc == "" {
		t.Fatal("wget gets no WGETRC: it will fail TLS through the proxy")
	}
	body, err := os.ReadFile(rc)
	if err != nil {
		t.Fatalf("read wgetrc: %v", err)
	}
	if !strings.Contains(string(body), "ca_certificate = "+ca) {
		t.Fatalf("wgetrc does not name the CA: %q", string(body))
	}
}

// Without a CA (capture off) the environment must stay as it was.
func TestProxyEnvWithoutCANamesNoWgetRC(t *testing.T) {
	env := proxyEnv("http://127.0.0.1:8080", "")
	if got := envValue(env, "WGETRC"); got != "" {
		t.Fatalf("WGETRC = %q, want empty", got)
	}
	if got := envValue(env, "HTTPS_PROXY"); got != "http://127.0.0.1:8080" {
		t.Fatalf("HTTPS_PROXY = %q", got)
	}
}