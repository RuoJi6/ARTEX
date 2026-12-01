package traffic

import (
	"bytes"
	"os"
	"path/filepath"
)

var systemCABundleCandidates = []string{
	"/etc/ssl/certs/ca-certificates.crt",
	"/etc/pki/tls/certs/ca-bundle.crt",
	"/etc/ssl/cert.pem",
}

// SystemCABundlePath returns the path to the merged CA bundle (system roots +
// ARTEX MITM CA) maintained under <trafficDir>/_ca/ca-certificates.crt.
func (t *Traffic) SystemCABundlePath() string {
	if t == nil {
		return ""
	}
	return filepath.Join(t.dir, "_ca", "ca-certificates.crt")
}

// EnsureSystemCABundle builds a merged CA bundle combining the host/container
// system root store with ARTEX's MITM CA cert so sandbox containers can mount
// it read-only at /etc/ssl/certs/ca-certificates.crt without requiring root or
// runtime update-ca-certificates (#218 Phase 3). Returns the bundle path if
// built, or empty string if no base system bundle or MITM CA is present.
func (t *Traffic) EnsureSystemCABundle() string {
	if t == nil {
		return ""
	}
	mitmPEM, err := os.ReadFile(t.CACertPath())
	if err != nil || len(bytes.TrimSpace(mitmPEM)) == 0 {
		return ""
	}
	var sysPEM []byte
	for _, p := range systemCABundleCandidates {
		if b, err := os.ReadFile(p); err == nil && len(bytes.TrimSpace(b)) > 0 {
			sysPEM = b
			break
		}
	}
	if len(sysPEM) == 0 {
		return ""
	}
	var merged bytes.Buffer
	merged.Write(sysPEM)
	if !bytes.HasSuffix(sysPEM, []byte("\n")) {
		merged.WriteByte('\n')
	}
	merged.WriteString("# ARTEX Recording Proxy MITM CA\n")
	merged.Write(mitmPEM)
	if !bytes.HasSuffix(mitmPEM, []byte("\n")) {
		merged.WriteByte('\n')
	}

	dest := t.SystemCABundlePath()
	tmp := dest + ".tmp"
	if err := os.WriteFile(tmp, merged.Bytes(), 0o644); err != nil {
		return ""
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return ""
	}
	return dest
}
