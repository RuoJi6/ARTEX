package toolguard

import (
	"strings"
	"testing"
)

func TestScrubSecretsDropsInfraCredentials(t *testing.T) {
	in := []string{"PATH=/bin", "ARTEX_PG_DSN=postgres://a:b@pg/x", "ARTEX_DOCKER_PROXY_TOKEN=t", "ARTEX_GATEWAY_TOKEN=g", "POSTGRES_PASSWORD=p", "HOME=/tmp"}
	got := strings.Join(ScrubSecrets(in), " ")
	if got != "PATH=/bin HOME=/tmp" {
		t.Fatalf("ScrubSecrets = %q", got)
	}
}
