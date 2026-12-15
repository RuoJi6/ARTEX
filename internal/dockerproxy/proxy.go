package dockerproxy

import (
	"bufio"
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

const (
	// TokenHeader is the shared-secret header required on every proxy request.
	TokenHeader = "X-Artex-Docker-Token"

	defaultListenAddr     = ":2375"
	defaultSocketPath     = "/var/run/docker.sock"
	defaultSandboxNetwork = "artex-sandbox"
	defaultSandboxUser    = "1000:1000"
	maxJSONBodyBytes      = 256 << 10 // 256 KiB
	maxUpstreamRespBytes  = 8 << 20   // 8 MiB
	managedLabelKey       = "artex.managed"
	managedLabelVal       = "true"
	containerNamePrefix   = "artex-sbx-"
)

var (
	reAPIVersionPrefix = regexp.MustCompile(`^/v[0-9]+\.[0-9]+(/.*)$`)
	reTmpfsSize        = regexp.MustCompile(`^size=[0-9]+[kmgKMG]?$`)
	reSandboxName      = regexp.MustCompile(`^artex-sbx-[a-zA-Z0-9_.-]+$`)
	reDockerIDOrName   = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
	reSafeSegment      = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)
	reSafeRuntime      = regexp.MustCompile(`^[a-zA-Z0-9_.-]+$`)

	allowedStandardRuntimes = map[string]struct{}{
		"runc":         {},
		"runsc":        {},
		"crun":         {},
		"kata":         {},
		"kata-runtime": {},
	}
	allowedScopes = map[string]struct{}{
		"task":      {},
		"session":   {},
		"ephemeral": {},
	}
	allowedWorkspaceRoots = map[string]struct{}{
		"tasks":     {},
		"sessions":  {},
		"ephemeral": {},
	}
)

// Config configures the least-privilege Docker socket proxy.
type Config struct {
	ListenAddr     string
	SocketPath     string
	Token          string
	HostDataDir    string
	SandboxNetwork string
	AllowNetRaw    bool
	AllowedRuntime string
	// SandboxUser is the ONLY uid:gid allowed for container create and exec
	// (default "1000:1000", must match ARTEX_SANDBOX_USER on the artex side).
	// Accepting any non-root uid/gid let a caller pick the host docker group
	// GID and talk to a bind-mounted docker.sock.
	SandboxUser string
}

// Proxy is an authenticating, policy-enforcing Docker Engine HTTP proxy that
// exposes ONLY the minimal operations ARTEX needs to manage isolated sandbox
// containers and blocks all host-escape primitives.
type Proxy struct {
	cfg        Config
	hostData   string
	upstream   *http.Client
	socketPath string
}

// New constructs a validated Proxy instance. Fails closed if Token or
// HostDataDir is missing.
func New(cfg Config) (*Proxy, error) {
	cfg.Token = strings.TrimSpace(cfg.Token)
	if cfg.Token == "" {
		return nil, errors.New("dockerproxy: ARTEX_DOCKER_PROXY_TOKEN is required")
	}
	cfg.HostDataDir = strings.TrimSpace(cfg.HostDataDir)
	if cfg.HostDataDir == "" || !filepath.IsAbs(cfg.HostDataDir) {
		return nil, fmt.Errorf("dockerproxy: ARTEX_HOST_DATA_DIR must be an absolute path (got %q)", cfg.HostDataDir)
	}
	hostData := filepath.Clean(cfg.HostDataDir)
	if hostData == "/" {
		return nil, errors.New("dockerproxy: ARTEX_HOST_DATA_DIR cannot be /")
	}
	cfg.ListenAddr = strings.TrimSpace(cfg.ListenAddr)
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = defaultListenAddr
	}
	cfg.SocketPath = strings.TrimSpace(cfg.SocketPath)
	if cfg.SocketPath == "" {
		cfg.SocketPath = defaultSocketPath
	}
	cfg.SandboxNetwork = strings.TrimSpace(cfg.SandboxNetwork)
	if cfg.SandboxNetwork == "" {
		cfg.SandboxNetwork = defaultSandboxNetwork
	}
	cfg.AllowedRuntime = strings.TrimSpace(cfg.AllowedRuntime)
	cfg.SandboxUser = strings.TrimSpace(cfg.SandboxUser)
	if cfg.SandboxUser == "" {
		cfg.SandboxUser = defaultSandboxUser
	}
	if !isNonRootNumericUser(cfg.SandboxUser) || !strings.Contains(cfg.SandboxUser, ":") {
		return nil, fmt.Errorf("dockerproxy: ARTEX_SANDBOX_USER must be a non-root numeric uid:gid (got %q)", cfg.SandboxUser)
	}

	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", cfg.SocketPath)
		},
		MaxIdleConns:          16,
		IdleConnTimeout:       60 * time.Second,
		DisableCompression:    true,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &Proxy{
		cfg:        cfg,
		hostData:   hostData,
		socketPath: cfg.SocketPath,
		upstream:   &http.Client{Transport: tr},
	}, nil
}

// HandleCLI intercepts `artex docker-proxy` before normal server startup.
func HandleCLI(args []string) (int, bool) {
	if len(args) == 0 || args[0] != "docker-proxy" {
		return 0, false
	}
	return Run(args[1:]), true
}

// Run starts the docker-proxy server from environment variables and blocks
// until SIGINT/SIGTERM.
func Run(_ []string) int {
	allowNetRaw := true
	if raw := strings.ToLower(strings.TrimSpace(os.Getenv("ARTEX_SANDBOX_ALLOW_NET_RAW"))); raw != "" {
		switch raw {
		case "0", "false", "no", "off":
			allowNetRaw = false
		case "1", "true", "yes", "on":
			allowNetRaw = true
		}
	}
	p, err := New(Config{
		ListenAddr:     os.Getenv("ARTEX_DOCKER_PROXY_LISTEN"),
		SocketPath:     os.Getenv("ARTEX_DOCKER_PROXY_SOCKET"),
		Token:          os.Getenv("ARTEX_DOCKER_PROXY_TOKEN"),
		HostDataDir:    os.Getenv("ARTEX_HOST_DATA_DIR"),
		SandboxNetwork: os.Getenv("ARTEX_SANDBOX_NETWORK"),
		AllowNetRaw:    allowNetRaw,
		AllowedRuntime: os.Getenv("ARTEX_SANDBOX_RUNTIME"),
		SandboxUser:    os.Getenv("ARTEX_SANDBOX_USER"),
	})
	if err != nil {
		log.Printf("[docker-proxy] startup error: %v", err)
		return 1
	}

	srv := &http.Server{
		Addr:              p.cfg.ListenAddr,
		Handler:           p,
		ReadHeaderTimeout: 10 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Printf("[docker-proxy] listening on %s (socket=%s, network=%s, allow_net_raw=%v)",
			p.cfg.ListenAddr, p.socketPath, p.cfg.SandboxNetwork, p.cfg.AllowNetRaw)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		log.Printf("[docker-proxy] serve error: %v", err)
		return 1
	case <-ctx.Done():
		log.Printf("[docker-proxy] shutting down...")
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
		return 0
	}
}

// ServeHTTP enforces token auth, strict route allowlist, and sandbox policy.
func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !p.authorize(r) {
		writeDockerErr(w, http.StatusUnauthorized, "unauthorized: missing or invalid docker proxy token")
		return
	}

	rawPath := r.URL.EscapedPath()
	lowerRaw := strings.ToLower(rawPath)
	if strings.Contains(lowerRaw, "%2f") || strings.Contains(lowerRaw, "%5c") || strings.Contains(rawPath, "..") {
		writeDockerErr(w, http.StatusForbidden, "forbidden path")
		return
	}

	verPrefix, apiPath := splitAPIVersion(r.URL.Path)
	switch {
	// 1. GET /_ping
	case r.Method == http.MethodGet && apiPath == "/_ping":
		p.forwardSimple(w, r, verPrefix+"/_ping", "")
		return

	// 2. GET /networks/{name} (sandbox network only)
	case r.Method == http.MethodGet && strings.HasPrefix(apiPath, "/networks/"):
		name := strings.TrimPrefix(apiPath, "/networks/")
		if strings.Contains(name, "/") || name != p.cfg.SandboxNetwork {
			writeDockerErr(w, http.StatusForbidden, "forbidden: only sandbox network inspect is allowed")
			return
		}
		p.forwardSimple(w, r, verPrefix+"/networks/"+url.PathEscape(name), "")
		return

	// 3. POST /networks/create (strict sandbox bridge with enable_icc=false only)
	case r.Method == http.MethodPost && apiPath == "/networks/create":
		p.handleNetworkCreate(w, r, verPrefix)
		return

	// 4. GET /containers/json (must filter by label artex.managed=true)
	case r.Method == http.MethodGet && apiPath == "/containers/json":
		p.handleContainerList(w, r, verPrefix)
		return

	// 5. POST /containers/create (strict sandbox policy validation + re-marshal)
	case r.Method == http.MethodPost && apiPath == "/containers/create":
		p.handleContainerCreate(w, r, verPrefix)
		return

	// 6-11. /containers/{id}...
	case strings.HasPrefix(apiPath, "/containers/"):
		p.handleContainerScoped(w, r, verPrefix, strings.TrimPrefix(apiPath, "/containers/"))
		return

	// 12-13. /exec/{id}/json and /exec/{id}/start
	case strings.HasPrefix(apiPath, "/exec/"):
		p.handleExecScoped(w, r, verPrefix, strings.TrimPrefix(apiPath, "/exec/"))
		return
	}

	writeDockerErr(w, http.StatusForbidden, fmt.Sprintf("forbidden docker endpoint: %s %s", r.Method, apiPath))
}

func (p *Proxy) authorize(r *http.Request) bool {
	got := strings.TrimSpace(r.Header.Get(TokenHeader))
	if got == "" || len(got) != len(p.cfg.Token) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(got), []byte(p.cfg.Token)) == 1
}

func splitAPIVersion(path string) (prefix, rest string) {
	if m := reAPIVersionPrefix.FindStringSubmatch(path); len(m) == 2 {
		return path[:len(path)-len(m[1])], m[1]
	}
	return "", path
}

func writeDockerErr(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": msg})
}

func (p *Proxy) doUpstream(ctx context.Context, method, pathWithQuery string, body []byte, contentType string) (int, http.Header, []byte, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+pathWithQuery, bodyReader)
	if err != nil {
		return 0, nil, nil, err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := p.upstream.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxUpstreamRespBytes))
	if err != nil {
		return resp.StatusCode, resp.Header, nil, err
	}
	return resp.StatusCode, resp.Header, data, nil
}

func copyUpstreamResponse(w http.ResponseWriter, status int, hdr http.Header, body []byte) {
	if ct := hdr.Get("Content-Type"); ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

func (p *Proxy) forwardSimple(w http.ResponseWriter, r *http.Request, targetPath, rawQuery string) {
	full := targetPath
	if rawQuery != "" {
		full += "?" + rawQuery
	}
	status, hdr, data, err := p.doUpstream(r.Context(), r.Method, full, nil, "")
	if err != nil {
		writeDockerErr(w, http.StatusBadGateway, "upstream docker error: "+err.Error())
		return
	}
	copyUpstreamResponse(w, status, hdr, data)
}

// ── Network Create Policy ──────────────────────────────────────────────────

type networkCreateSpec struct {
	Name           string            `json:"Name"`
	CheckDuplicate bool              `json:"CheckDuplicate,omitempty"`
	Driver         string            `json:"Driver"`
	Options        map[string]string `json:"Options,omitempty"`
	Labels         map[string]string `json:"Labels,omitempty"`
}

func (p *Proxy) handleNetworkCreate(w http.ResponseWriter, r *http.Request, verPrefix string) {
	var spec networkCreateSpec
	if err := decodeStrictJSON(r.Body, &spec); err != nil {
		writeDockerErr(w, http.StatusForbidden, "invalid network create payload: "+err.Error())
		return
	}
	if spec.Name != p.cfg.SandboxNetwork {
		writeDockerErr(w, http.StatusForbidden, "forbidden: can only create configured sandbox network")
		return
	}
	if spec.Driver != "bridge" {
		writeDockerErr(w, http.StatusForbidden, "forbidden: sandbox network driver must be bridge")
		return
	}
	if len(spec.Options) != 1 || spec.Options["com.docker.network.bridge.enable_icc"] != "false" {
		writeDockerErr(w, http.StatusForbidden, "forbidden: sandbox network must disable ICC only")
		return
	}
	if len(spec.Labels) != 1 || spec.Labels[managedLabelKey] != managedLabelVal {
		writeDockerErr(w, http.StatusForbidden, "forbidden: sandbox network must carry artex.managed=true label")
		return
	}
	cleanBody, err := json.Marshal(spec)
	if err != nil {
		writeDockerErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	status, hdr, data, err := p.doUpstream(r.Context(), http.MethodPost, verPrefix+"/networks/create", cleanBody, "application/json")
	if err != nil {
		writeDockerErr(w, http.StatusBadGateway, "upstream docker error: "+err.Error())
		return
	}
	copyUpstreamResponse(w, status, hdr, data)
}

// ── Container List Policy ──────────────────────────────────────────────────

func (p *Proxy) handleContainerList(w http.ResponseWriter, r *http.Request, verPrefix string) {
	q := r.URL.Query()
	rawFilters := strings.TrimSpace(q.Get("filters"))
	if rawFilters == "" || !filtersRequireManagedLabel(rawFilters) {
		writeDockerErr(w, http.StatusForbidden, "forbidden: container listing requires artex.managed=true label filter")
		return
	}
	outQ := url.Values{}
	if all := strings.TrimSpace(q.Get("all")); all != "" {
		switch strings.ToLower(all) {
		case "1", "true", "0", "false":
			outQ.Set("all", all)
		default:
			writeDockerErr(w, http.StatusForbidden, "invalid all query parameter")
			return
		}
	}
	outQ.Set("filters", rawFilters)
	p.forwardSimple(w, r, verPrefix+"/containers/json", outQ.Encode())
}

func filtersRequireManagedLabel(raw string) bool {
	// Docker accepts both {"label":["artex.managed=true"]} and {"label":{"artex.managed=true":true}}.
	var mapList map[string][]string
	if err := json.Unmarshal([]byte(raw), &mapList); err == nil {
		for _, v := range mapList["label"] {
			if v == managedLabelKey+"="+managedLabelVal {
				return true
			}
		}
	}
	var mapObj map[string]map[string]bool
	if err := json.Unmarshal([]byte(raw), &mapObj); err == nil {
		if mapObj["label"][managedLabelKey+"="+managedLabelVal] {
			return true
		}
	}
	return false
}

// ── Container Create Policy ────────────────────────────────────────────────

type restartPolicySpec struct {
	Name string `json:"Name"`
}

type createHostConfigSpec struct {
	Binds         []string          `json:"Binds"`
	NetworkMode   string            `json:"NetworkMode"`
	Memory        int64             `json:"Memory,omitempty"`
	MemorySwap    int64             `json:"MemorySwap,omitempty"`
	NanoCpus      int64             `json:"NanoCpus,omitempty"`
	PidsLimit     int64             `json:"PidsLimit,omitempty"`
	ShmSize       int64             `json:"ShmSize,omitempty"`
	CapDrop       []string          `json:"CapDrop"`
	CapAdd        []string          `json:"CapAdd,omitempty"`
	SecurityOpt   []string          `json:"SecurityOpt,omitempty"`
	Init          bool              `json:"Init,omitempty"`
	Tmpfs         map[string]string `json:"Tmpfs,omitempty"`
	Sysctls       map[string]string `json:"Sysctls,omitempty"`
	RestartPolicy restartPolicySpec `json:"RestartPolicy,omitempty"`
	Dns           []string          `json:"Dns,omitempty"`
	Runtime       string            `json:"Runtime,omitempty"`
}

type containerCreateSpec struct {
	Image        string               `json:"Image"`
	Hostname     string               `json:"Hostname,omitempty"`
	User         string               `json:"User"`
	WorkingDir   string               `json:"WorkingDir,omitempty"`
	Cmd          []string             `json:"Cmd,omitempty"`
	AttachStdin  bool                 `json:"AttachStdin"`
	AttachStdout bool                 `json:"AttachStdout"`
	AttachStderr bool                 `json:"AttachStderr"`
	Tty          bool                 `json:"Tty"`
	Env          []string             `json:"Env,omitempty"`
	Labels       map[string]string    `json:"Labels"`
	HostConfig   createHostConfigSpec `json:"HostConfig"`
}

func (p *Proxy) handleContainerCreate(w http.ResponseWriter, r *http.Request, verPrefix string) {
	name := strings.TrimSpace(r.URL.Query().Get("name"))
	if !reSandboxName.MatchString(name) {
		writeDockerErr(w, http.StatusForbidden, "forbidden: container name must start with artex-sbx-")
		return
	}
	var spec containerCreateSpec
	if err := decodeStrictJSON(r.Body, &spec); err != nil {
		writeDockerErr(w, http.StatusForbidden, "forbidden container create payload: "+err.Error())
		return
	}
	if err := p.validateContainerCreate(&spec); err != nil {
		writeDockerErr(w, http.StatusForbidden, "forbidden container spec: "+err.Error())
		return
	}
	cleanBody, err := json.Marshal(&spec)
	if err != nil {
		writeDockerErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	target := verPrefix + "/containers/create?name=" + url.QueryEscape(name)
	status, hdr, data, err := p.doUpstream(r.Context(), http.MethodPost, target, cleanBody, "application/json")
	if err != nil {
		writeDockerErr(w, http.StatusBadGateway, "upstream docker error: "+err.Error())
		return
	}
	copyUpstreamResponse(w, status, hdr, data)
}

func (p *Proxy) validateContainerCreate(spec *containerCreateSpec) error {
	if strings.TrimSpace(spec.Image) == "" {
		return errors.New("image is required")
	}
	if !p.isSandboxUser(spec.User) {
		return fmt.Errorf("user %q must be the configured sandbox user %q", spec.User, p.cfg.SandboxUser)
	}
	if spec.Tty {
		return errors.New("tty must be false")
	}
	if spec.Labels[managedLabelKey] != managedLabelVal {
		return errors.New("missing artex.managed=true label")
	}
	if _, ok := allowedScopes[spec.Labels["artex.scope"]]; !ok {
		return fmt.Errorf("invalid artex.scope label %q", spec.Labels["artex.scope"])
	}
	if strings.TrimSpace(spec.Labels["artex.owner_id"]) == "" || strings.TrimSpace(spec.Labels["artex.instance"]) == "" {
		return errors.New("missing artex.owner_id or artex.instance label")
	}

	hc := &spec.HostConfig
	if hc.NetworkMode != p.cfg.SandboxNetwork {
		return fmt.Errorf("network mode %q must equal %q", hc.NetworkMode, p.cfg.SandboxNetwork)
	}
	if !containsString(hc.CapDrop, "ALL") {
		return errors.New("CapDrop must include ALL")
	}
	if len(hc.CapAdd) > 0 {
		if !p.cfg.AllowNetRaw {
			return errors.New("CapAdd is forbidden when ARTEX_SANDBOX_ALLOW_NET_RAW is false")
		}
		for _, capName := range hc.CapAdd {
			if capName != "NET_RAW" {
				return fmt.Errorf("capability %q is forbidden", capName)
			}
		}
	}
	if err := p.validateSecurityOpt(hc.SecurityOpt); err != nil {
		return err
	}
	if err := p.validateBinds(hc.Binds); err != nil {
		return err
	}
	if err := validateTmpfs(hc.Tmpfs); err != nil {
		return err
	}
	if err := validateSysctls(hc.Sysctls); err != nil {
		return err
	}
	if hc.RestartPolicy.Name != "" && hc.RestartPolicy.Name != "no" {
		return fmt.Errorf("restart policy %q is forbidden", hc.RestartPolicy.Name)
	}
	if hc.Runtime != "" {
		if !reSafeRuntime.MatchString(hc.Runtime) {
			return fmt.Errorf("invalid runtime %q", hc.Runtime)
		}
		_, standard := allowedStandardRuntimes[hc.Runtime]
		if !standard && (p.cfg.AllowedRuntime == "" || hc.Runtime != p.cfg.AllowedRuntime) {
			return fmt.Errorf("runtime %q is not allowed", hc.Runtime)
		}
	}
	for _, dns := range hc.Dns {
		if net.ParseIP(strings.TrimSpace(dns)) == nil {
			return fmt.Errorf("invalid DNS IP %q", dns)
		}
	}
	if hc.Memory < 0 || hc.MemorySwap < 0 || hc.NanoCpus < 0 || hc.PidsLimit < 0 || hc.ShmSize < 0 {
		return errors.New("negative resource limits are forbidden")
	}
	return nil
}

func (p *Proxy) validateSecurityOpt(opts []string) error {
	hasNoNewPriv := false
	for _, opt := range opts {
		switch opt {
		case "no-new-privileges:true", "no-new-privileges":
			hasNoNewPriv = true
		default:
			return fmt.Errorf("security_opt %q is forbidden", opt)
		}
	}
	if !p.cfg.AllowNetRaw && !hasNoNewPriv {
		return errors.New("no-new-privileges:true is required when AllowNetRaw is false")
	}
	return nil
}

func (p *Proxy) validateBinds(binds []string) error {
	if len(binds) == 0 {
		return errors.New("at least one confined workspace bind is required")
	}
	for _, b := range binds {
		parts := strings.Split(b, ":")
		if len(parts) != 3 {
			return fmt.Errorf("bind %q must have format host:container:mode", b)
		}
		hostPath, containerPath, mode := parts[0], parts[1], parts[2]
		if hostPath == "" || !filepath.IsAbs(hostPath) || hasDotDotSegment(hostPath) {
			return fmt.Errorf("invalid host bind path %q", hostPath)
		}
		cleanHost := filepath.Clean(hostPath)
		rel, err := filepath.Rel(p.hostData, cleanHost)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("host bind path %q escapes ARTEX_HOST_DATA_DIR", hostPath)
		}
		relSlash := filepath.ToSlash(rel)
		// The Docker daemon resolves the bind source on the HOST and follows
		// symlinks, so a lexical prefix check alone lets `tasks/x -> /` mount
		// the host root. Walk every component under ARTEX_HOST_DATA_DIR with
		// Lstat (this requires the data dir mounted read-only into the proxy at
		// the same path) and refuse missing paths, symlinks, and wrong types.
		wantDir := containerPath == "/workspace"
		if err := checkNoSymlinkPath(p.hostData, rel, wantDir); err != nil {
			return fmt.Errorf("host bind path %q rejected: %w", hostPath, err)
		}

		switch containerPath {
		case "/workspace":
			if mode != "rw" {
				return fmt.Errorf("workspace bind mode %q must be rw", mode)
			}
			segs := strings.Split(relSlash, "/")
			if len(segs) != 2 {
				return fmt.Errorf("workspace bind %q must target <scope>/<id>", relSlash)
			}
			if _, ok := allowedWorkspaceRoots[segs[0]]; !ok || !reSafeSegment.MatchString(segs[1]) || segs[1] == "." || segs[1] == ".." {
				return fmt.Errorf("workspace bind %q is not an allowed sandbox workspace", relSlash)
			}
		case "/etc/artex/ca.crt":
			if mode != "ro" || relSlash != "traffic/_ca/mitmproxy-ca-cert.pem" {
				return fmt.Errorf("invalid CA cert bind %q", b)
			}
		case "/etc/ssl/certs/ca-certificates.crt":
			if mode != "ro" || relSlash != "traffic/_ca/ca-certificates.crt" {
				return fmt.Errorf("invalid CA bundle bind %q", b)
			}
		default:
			return fmt.Errorf("container bind target %q is forbidden", containerPath)
		}
	}
	return nil
}

func validateTmpfs(tmpfs map[string]string) error {
	for target, opts := range tmpfs {
		if target != "/tmp" {
			return fmt.Errorf("tmpfs target %q is forbidden", target)
		}
		var hasNoSuid, hasNoDev bool
		for _, tok := range strings.Split(opts, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			switch {
			case tok == "nosuid":
				hasNoSuid = true
			case tok == "nodev":
				hasNoDev = true
			case tok == "rw" || tok == "ro" || tok == "noexec":
			case reTmpfsSize.MatchString(tok):
			default:
				return fmt.Errorf("tmpfs option %q is forbidden", tok)
			}
		}
		if !hasNoSuid || !hasNoDev {
			return errors.New("tmpfs /tmp must set nosuid,nodev")
		}
	}
	return nil
}

func validateSysctls(sysctls map[string]string) error {
	for k := range sysctls {
		if k != "net.ipv4.ping_group_range" {
			return fmt.Errorf("sysctl %q is forbidden", k)
		}
	}
	return nil
}

// ── Container-Scoped Operations ────────────────────────────────────────────

func (p *Proxy) handleContainerScoped(w http.ResponseWriter, r *http.Request, verPrefix, tail string) {
	parts := strings.Split(tail, "/")
	id := parts[0]
	if !reDockerIDOrName.MatchString(id) {
		writeDockerErr(w, http.StatusForbidden, "invalid container identifier")
		return
	}

	// DELETE /containers/{id}
	if len(parts) == 1 && r.Method == http.MethodDelete {
		if ok, status, msg := p.verifyManagedContainer(r.Context(), verPrefix, id, true); !ok {
			writeDockerErr(w, status, msg)
			return
		}
		outQ := url.Values{}
		for _, key := range []string{"force", "v"} {
			if val := strings.TrimSpace(r.URL.Query().Get(key)); val != "" {
				switch strings.ToLower(val) {
				case "1", "true", "0", "false":
					outQ.Set(key, val)
				default:
					writeDockerErr(w, http.StatusForbidden, "invalid query parameter "+key)
					return
				}
			}
		}
		p.forwardSimple(w, r, verPrefix+"/containers/"+url.PathEscape(id), outQ.Encode())
		return
	}

	if len(parts) != 2 {
		writeDockerErr(w, http.StatusForbidden, fmt.Sprintf("forbidden container endpoint: %s /containers/%s", r.Method, tail))
		return
	}
	action := parts[1]

	switch {
	// GET /containers/{id}/json
	case r.Method == http.MethodGet && action == "json":
		status, hdr, data, err := p.doUpstream(r.Context(), http.MethodGet, verPrefix+"/containers/"+url.PathEscape(id)+"/json", nil, "")
		if err != nil {
			writeDockerErr(w, http.StatusBadGateway, "upstream docker error: "+err.Error())
			return
		}
		if status == http.StatusNotFound {
			if strings.HasPrefix(id, containerNamePrefix) {
				copyUpstreamResponse(w, status, hdr, data)
				return
			}
			writeDockerErr(w, http.StatusForbidden, "forbidden: container is not an ARTEX sandbox")
			return
		}
		if status == http.StatusOK && !isManagedContainerJSON(data) {
			writeDockerErr(w, http.StatusForbidden, "forbidden: container is not an ARTEX sandbox")
			return
		}
		copyUpstreamResponse(w, status, hdr, data)
		return

	// GET /containers/{id}/stats (stream=false only)
	case r.Method == http.MethodGet && action == "stats":
		if ok, status, msg := p.verifyManagedContainer(r.Context(), verPrefix, id, false); !ok {
			writeDockerErr(w, status, msg)
			return
		}
		if stream := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("stream"))); stream != "false" && stream != "0" {
			writeDockerErr(w, http.StatusForbidden, "forbidden: container stats requires stream=false")
			return
		}
		p.forwardSimple(w, r, verPrefix+"/containers/"+url.PathEscape(id)+"/stats", "stream=false")
		return

	// POST /containers/{id}/start
	case r.Method == http.MethodPost && action == "start":
		if ok, status, msg := p.verifyManagedContainer(r.Context(), verPrefix, id, false); !ok {
			writeDockerErr(w, status, msg)
			return
		}
		p.forwardSimple(w, r, verPrefix+"/containers/"+url.PathEscape(id)+"/start", "")
		return

	// POST /containers/{id}/stop
	case r.Method == http.MethodPost && action == "stop":
		if ok, status, msg := p.verifyManagedContainer(r.Context(), verPrefix, id, true); !ok {
			writeDockerErr(w, status, msg)
			return
		}
		outQ := url.Values{}
		if tStr := strings.TrimSpace(r.URL.Query().Get("t")); tStr != "" {
			tVal, err := strconv.Atoi(tStr)
			if err != nil || tVal < 0 || tVal > 300 {
				writeDockerErr(w, http.StatusForbidden, "invalid stop timeout")
				return
			}
			outQ.Set("t", strconv.Itoa(tVal))
		}
		p.forwardSimple(w, r, verPrefix+"/containers/"+url.PathEscape(id)+"/stop", outQ.Encode())
		return

	// POST /containers/{id}/exec
	case r.Method == http.MethodPost && action == "exec":
		p.handleExecCreate(w, r, verPrefix, id)
		return
	}
	writeDockerErr(w, http.StatusForbidden, fmt.Sprintf("forbidden container endpoint: %s /containers/%s", r.Method, tail))
}

func (p *Proxy) verifyManagedContainer(ctx context.Context, verPrefix, id string, passNotFound bool) (bool, int, string) {
	status, _, data, err := p.doUpstream(ctx, http.MethodGet, verPrefix+"/containers/"+url.PathEscape(id)+"/json", nil, "")
	if err != nil {
		return false, http.StatusBadGateway, "upstream docker error: " + err.Error()
	}
	if status == http.StatusNotFound {
		if passNotFound && strings.HasPrefix(id, containerNamePrefix) {
			return false, http.StatusNotFound, "no such container"
		}
		return false, http.StatusForbidden, "forbidden: container is not an ARTEX sandbox"
	}
	if status != http.StatusOK || !isManagedContainerJSON(data) {
		return false, http.StatusForbidden, "forbidden: container is not an ARTEX sandbox"
	}
	return true, http.StatusOK, ""
}

func isManagedContainerJSON(data []byte) bool {
	var info struct {
		Name   string `json:"Name"`
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
	}
	if err := json.Unmarshal(data, &info); err != nil {
		return false
	}
	name := strings.TrimPrefix(info.Name, "/")
	return strings.HasPrefix(name, containerNamePrefix) && info.Config.Labels[managedLabelKey] == managedLabelVal
}

// ── Exec Create / Inspect / Hijacked Start ─────────────────────────────────

type execCreateSpec struct {
	AttachStdin  bool     `json:"AttachStdin"`
	AttachStdout bool     `json:"AttachStdout"`
	AttachStderr bool     `json:"AttachStderr"`
	Tty          bool     `json:"Tty"`
	Env          []string `json:"Env,omitempty"`
	Cmd          []string `json:"Cmd"`
	WorkingDir   string   `json:"WorkingDir,omitempty"`
	User         string   `json:"User"`
}

type execStartSpec struct {
	Detach bool `json:"Detach"`
	Tty    bool `json:"Tty"`
}

func (p *Proxy) handleExecCreate(w http.ResponseWriter, r *http.Request, verPrefix, containerID string) {
	if ok, status, msg := p.verifyManagedContainer(r.Context(), verPrefix, containerID, false); !ok {
		writeDockerErr(w, status, msg)
		return
	}
	var spec execCreateSpec
	if err := decodeStrictJSON(r.Body, &spec); err != nil {
		writeDockerErr(w, http.StatusForbidden, "forbidden exec payload: "+err.Error())
		return
	}
	if len(spec.Cmd) == 0 {
		writeDockerErr(w, http.StatusForbidden, "exec Cmd is required")
		return
	}
	if spec.Tty {
		writeDockerErr(w, http.StatusForbidden, "exec Tty must be false")
		return
	}
	if !p.isSandboxUser(spec.User) {
		writeDockerErr(w, http.StatusForbidden, fmt.Sprintf("exec user %q must be the configured sandbox user %q", spec.User, p.cfg.SandboxUser))
		return
	}
	cleanBody, err := json.Marshal(&spec)
	if err != nil {
		writeDockerErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	status, hdr, data, err := p.doUpstream(r.Context(), http.MethodPost, verPrefix+"/containers/"+url.PathEscape(containerID)+"/exec", cleanBody, "application/json")
	if err != nil {
		writeDockerErr(w, http.StatusBadGateway, "upstream docker error: "+err.Error())
		return
	}
	copyUpstreamResponse(w, status, hdr, data)
}

func (p *Proxy) handleExecScoped(w http.ResponseWriter, r *http.Request, verPrefix, tail string) {
	parts := strings.Split(tail, "/")
	if len(parts) != 2 || !reDockerIDOrName.MatchString(parts[0]) {
		writeDockerErr(w, http.StatusForbidden, "forbidden exec endpoint")
		return
	}
	execID, action := parts[0], parts[1]

	switch {
	// GET /exec/{id}/json
	case r.Method == http.MethodGet && action == "json":
		status, hdr, data, ok, errStatus, errMsg := p.verifyManagedExec(r.Context(), verPrefix, execID)
		if !ok {
			writeDockerErr(w, errStatus, errMsg)
			return
		}
		copyUpstreamResponse(w, status, hdr, data)
		return

	// POST /exec/{id}/start (HTTP/1.1 Upgrade: tcp hijack)
	case r.Method == http.MethodPost && action == "start":
		_, _, _, ok, errStatus, errMsg := p.verifyManagedExec(r.Context(), verPrefix, execID)
		if !ok {
			writeDockerErr(w, errStatus, errMsg)
			return
		}
		p.handleExecStartHijack(w, r, verPrefix, execID)
		return
	}

	writeDockerErr(w, http.StatusForbidden, "forbidden exec endpoint")
}

func (p *Proxy) verifyManagedExec(ctx context.Context, verPrefix, execID string) (int, http.Header, []byte, bool, int, string) {
	status, hdr, data, err := p.doUpstream(ctx, http.MethodGet, verPrefix+"/exec/"+url.PathEscape(execID)+"/json", nil, "")
	if err != nil {
		return 0, nil, nil, false, http.StatusBadGateway, "upstream docker error: " + err.Error()
	}
	if status != http.StatusOK {
		return status, hdr, data, false, http.StatusForbidden, "forbidden: exec instance not found or not managed"
	}
	var info struct {
		ContainerID   string `json:"ContainerID"`
		ProcessConfig struct {
			Privileged bool `json:"privileged"`
		} `json:"ProcessConfig"`
	}
	if err := json.Unmarshal(data, &info); err != nil || info.ContainerID == "" {
		return status, hdr, data, false, http.StatusForbidden, "forbidden: invalid exec metadata"
	}
	if info.ProcessConfig.Privileged {
		return status, hdr, data, false, http.StatusForbidden, "forbidden: privileged exec is not allowed"
	}
	if ok, cStatus, cMsg := p.verifyManagedContainer(ctx, verPrefix, info.ContainerID, false); !ok {
		return status, hdr, data, false, cStatus, cMsg
	}
	return status, hdr, data, true, http.StatusOK, ""
}

func (p *Proxy) handleExecStartHijack(w http.ResponseWriter, r *http.Request, verPrefix, execID string) {
	var spec execStartSpec
	if err := decodeStrictJSON(r.Body, &spec); err != nil {
		writeDockerErr(w, http.StatusForbidden, "forbidden exec start payload: "+err.Error())
		return
	}
	if spec.Detach || spec.Tty {
		writeDockerErr(w, http.StatusForbidden, "exec start requires Detach=false and Tty=false")
		return
	}
	cleanBody, err := json.Marshal(&spec)
	if err != nil {
		writeDockerErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	var d net.Dialer
	upConn, err := d.DialContext(r.Context(), "unix", p.socketPath)
	if err != nil {
		writeDockerErr(w, http.StatusBadGateway, "upstream docker dial error: "+err.Error())
		return
	}
	defer upConn.Close()

	reqStr := fmt.Sprintf(
		"POST %s/exec/%s/start HTTP/1.1\r\nHost: docker\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s",
		verPrefix, url.PathEscape(execID), len(cleanBody), string(cleanBody),
	)
	if _, err := io.WriteString(upConn, reqStr); err != nil {
		writeDockerErr(w, http.StatusBadGateway, "upstream docker write error: "+err.Error())
		return
	}

	upBR := bufio.NewReaderSize(upConn, 64*1024)
	upResp, err := http.ReadResponse(upBR, &http.Request{Method: http.MethodPost})
	if err != nil {
		writeDockerErr(w, http.StatusBadGateway, "upstream docker response error: "+err.Error())
		return
	}
	if upResp.StatusCode != http.StatusSwitchingProtocols && upResp.StatusCode != http.StatusOK {
		errBody, _ := io.ReadAll(io.LimitReader(upResp.Body, 4096))
		_ = upResp.Body.Close()
		copyUpstreamResponse(w, upResp.StatusCode, upResp.Header, errBody)
		return
	}

	rc := http.NewResponseController(w)
	clientConn, clientRW, err := rc.Hijack()
	if err != nil {
		writeDockerErr(w, http.StatusInternalServerError, "hijack failed: "+err.Error())
		return
	}
	defer clientConn.Close()

	// Forward status line & headers to the hijacked client.
	var hdrBuf bytes.Buffer
	fmt.Fprintf(&hdrBuf, "HTTP/1.1 %d %s\r\n", upResp.StatusCode, http.StatusText(upResp.StatusCode))
	for k, vals := range upResp.Header {
		for _, v := range vals {
			fmt.Fprintf(&hdrBuf, "%s: %s\r\n", k, v)
		}
	}
	hdrBuf.WriteString("\r\n")
	if _, err := clientConn.Write(hdrBuf.Bytes()); err != nil {
		return
	}

	// Pump stdin (client -> docker) and stdout/stderr (docker -> client).
	// When docker finishes the exec and closes stdout/stderr, closing clientConn
	// unblocks the stdin pump (which stays open if the caller sent no stdin).
	clientDone := make(chan struct{})
	go func() {
		defer close(clientDone)
		_, _ = io.Copy(upConn, clientRW.Reader)
		closeWrite(upConn)
	}()

	_, _ = io.Copy(clientConn, upBR)
	closeWrite(clientConn)
	select {
	case <-clientDone:
	case <-time.After(2 * time.Second):
	}
	_ = clientConn.Close()
	_ = upConn.Close()
	<-clientDone
}

func closeWrite(c net.Conn) {
	if cw, ok := c.(interface{ CloseWrite() error }); ok {
		_ = cw.CloseWrite()
	}
}

// ── Helpers ────────────────────────────────────────────────────────────────

func decodeStrictJSON(body io.Reader, dst any) error {
	if body == nil {
		return errors.New("empty request body")
	}
	data, err := io.ReadAll(io.LimitReader(body, maxJSONBodyBytes+1))
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("empty request body")
	}
	if len(data) > maxJSONBodyBytes {
		return errors.New("request body too large")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	// Reject trailing tokens/garbage.
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("unexpected trailing JSON data")
	}
	return nil
}

// isSandboxUser reports whether u is exactly the configured sandbox uid:gid.
func (p *Proxy) isSandboxUser(u string) bool {
	u = strings.TrimSpace(u)
	return u != "" && u == p.cfg.SandboxUser
}

// checkNoSymlinkPath verifies that root/rel exists, that no component below
// root is a symlink, and that the final component is a directory (wantDir) or
// a regular file (!wantDir). Missing paths are refused because the Docker
// daemon would create them itself, following any symlinked parent.
func checkNoSymlinkPath(root, rel string, wantDir bool) error {
	if fi, err := os.Stat(root); err != nil || !fi.IsDir() {
		return fmt.Errorf("ARTEX_HOST_DATA_DIR %q is not visible to docker-socket-proxy (mount it read-only at the same path)", root)
	}
	cur := root
	segs := strings.Split(filepath.ToSlash(rel), "/")
	for i, seg := range segs {
		cur = filepath.Join(cur, seg)
		fi, err := os.Lstat(cur)
		if err != nil {
			return fmt.Errorf("%q does not exist", cur)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%q is a symlink", cur)
		}
		last := i == len(segs)-1
		switch {
		case !last && !fi.IsDir():
			return fmt.Errorf("%q is not a directory", cur)
		case last && wantDir && !fi.IsDir():
			return fmt.Errorf("%q is not a directory", cur)
		case last && !wantDir && !fi.Mode().IsRegular():
			return fmt.Errorf("%q is not a regular file", cur)
		}
	}
	return nil
}

func isNonRootNumericUser(u string) bool {
	u = strings.TrimSpace(u)
	if u == "" {
		return false
	}
	parts := strings.Split(u, ":")
	if len(parts) > 2 {
		return false
	}
	uid, err := strconv.Atoi(parts[0])
	if err != nil || uid <= 0 {
		return false
	}
	if len(parts) == 2 {
		gid, err := strconv.Atoi(parts[1])
		if err != nil || gid <= 0 {
			return false
		}
	}
	return true
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}
