package dockerproxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeDockerDaemon struct {
	mu          sync.Mutex
	socketPath  string
	srv         *http.Server
	ln          net.Listener
	containers  map[string]map[string]any
	execs       map[string]map[string]any
	networks    map[string]map[string]any
	lastCreate  map[string]any
	execEchoIn  bool
}

func startFakeDockerDaemon(t *testing.T) *fakeDockerDaemon {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "artex-dp-*")
	if err != nil {
		t.Fatalf("mkdirtemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "d.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	d := &fakeDockerDaemon{
		socketPath: sock,
		ln:         ln,
		containers: map[string]map[string]any{
			"other-host-ct": {
				"Id":   "other-host-ct",
				"Name": "/artex-deploy-artex-1",
				"Config": map[string]any{
					"Image":  "ruoji6/artex:latest",
					"Labels": map[string]string{},
				},
			},
		},
		execs: map[string]map[string]any{
			"exec-foreign": {
				"ID":          "exec-foreign",
				"ContainerID": "other-host-ct",
				"Running":     false,
				"ExitCode":    0,
				"ProcessConfig": map[string]any{
					"privileged": false,
				},
			},
			"exec-priv": {
				"ID":          "exec-priv",
				"ContainerID": "cid-sbx-1",
				"Running":     false,
				"ExitCode":    0,
				"ProcessConfig": map[string]any{
					"privileged": true,
				},
			},
		},
		networks: map[string]map[string]any{
			"artex-sandbox": {
				"Id":   "net-sbx-1",
				"Name": "artex-sandbox",
				"IPAM": map[string]any{
					"Config": []map[string]string{{"Subnet": "172.30.0.0/16", "Gateway": "172.30.0.1"}},
				},
			},
			"artex-internal": {
				"Id":   "net-int-1",
				"Name": "artex-internal",
			},
		},
	}
	d.srv = &http.Server{Handler: http.HandlerFunc(d.handle)}
	go func() { _ = d.srv.Serve(ln) }()
	t.Cleanup(func() {
		_ = d.srv.Close()
		_ = ln.Close()
	})
	return d
}

func (d *fakeDockerDaemon) handle(w http.ResponseWriter, r *http.Request) {
	_, path := splitAPIVersion(r.URL.Path)
	switch {
	case r.Method == http.MethodGet && path == "/_ping":
		_, _ = w.Write([]byte("OK"))
		return
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/networks/"):
		name := strings.TrimPrefix(path, "/networks/")
		d.mu.Lock()
		n, ok := d.networks[name]
		d.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"network not found"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(n)
		return
	case r.Method == http.MethodPost && path == "/networks/create":
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		name, _ := body["Name"].(string)
		d.mu.Lock()
		d.networks[name] = map[string]any{
			"Id":   "net-created",
			"Name": name,
			"IPAM": map[string]any{
				"Config": []map[string]string{{"Subnet": "172.30.0.0/16", "Gateway": "172.30.0.1"}},
			},
		}
		d.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"net-created"}`))
		return
	case r.Method == http.MethodGet && path == "/containers/json":
		d.mu.Lock()
		var list []map[string]any
		for _, c := range d.containers {
			list = append(list, c)
		}
		d.mu.Unlock()
		_ = json.NewEncoder(w).Encode(list)
		return
	case r.Method == http.MethodPost && path == "/containers/create":
		name := r.URL.Query().Get("name")
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		id := "cid-sbx-1"
		d.mu.Lock()
		d.lastCreate = body
		ct := map[string]any{
			"Id":   id,
			"Name": "/" + name,
			"State": map[string]any{
				"Status":  "created",
				"Running": false,
			},
			"Config": map[string]any{
				"Image":  body["Image"],
				"Labels": body["Labels"],
			},
		}
		d.containers[id] = ct
		d.containers[name] = ct
		d.mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"Id":"` + id + `"}`))
		return
	case strings.HasPrefix(path, "/containers/"):
		tail := strings.TrimPrefix(path, "/containers/")
		parts := strings.Split(tail, "/")
		id := parts[0]
		if len(parts) == 1 && r.Method == http.MethodDelete {
			d.mu.Lock()
			if ct, ok := d.containers[id]; ok {
				if cid, _ := ct["Id"].(string); cid != "" {
					delete(d.containers, cid)
				}
				if cname, _ := ct["Name"].(string); cname != "" {
					delete(d.containers, strings.TrimPrefix(cname, "/"))
				}
			}
			d.mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if len(parts) == 2 {
			switch parts[1] {
			case "json":
				d.mu.Lock()
				ct, ok := d.containers[id]
				d.mu.Unlock()
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					_, _ = w.Write([]byte(`{"message":"no such container"}`))
					return
				}
				_ = json.NewEncoder(w).Encode(ct)
				return
			case "start":
				d.mu.Lock()
				if ct, ok := d.containers[id]; ok {
					ct["State"] = map[string]any{"Status": "running", "Running": true}
				}
				d.mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
				return
			case "stop":
				d.mu.Lock()
				if ct, ok := d.containers[id]; ok {
					ct["State"] = map[string]any{"Status": "exited", "Running": false}
				}
				d.mu.Unlock()
				w.WriteHeader(http.StatusNoContent)
				return
			case "stats":
				_, _ = w.Write([]byte(`{"memory_stats":{"usage":1024,"limit":2048},"pids_stats":{"current":3}}`))
				return
			case "exec":
				var body map[string]any
				_ = json.NewDecoder(r.Body).Decode(&body)
				execID := "exec-sbx-1"
				if attachIn, _ := body["AttachStdin"].(bool); attachIn {
					execID = "exec-sbx-stdin"
				}
				d.mu.Lock()
				d.execs[execID] = map[string]any{
					"ID":          execID,
					"ContainerID": id,
					"Running":     false,
					"ExitCode":    0,
					"ProcessConfig": map[string]any{
						"privileged": false,
					},
				}
				d.mu.Unlock()
				w.WriteHeader(http.StatusCreated)
				_, _ = w.Write([]byte(`{"Id":"` + execID + `"}`))
				return
			}
		}
	case strings.HasPrefix(path, "/exec/"):
		parts := strings.Split(strings.TrimPrefix(path, "/exec/"), "/")
		if len(parts) == 2 && parts[1] == "json" {
			d.mu.Lock()
			ex, ok := d.execs[parts[0]]
			d.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(ex)
			return
		}
		if len(parts) == 2 && parts[1] == "start" && r.Method == http.MethodPost {
			_, _ = io.ReadAll(r.Body)
			rc := http.NewResponseController(w)
			conn, rw, err := rc.Hijack()
			if err != nil {
				return
			}
			defer conn.Close()
			_, _ = io.WriteString(conn, "HTTP/1.1 101 UPGRADED\r\nContent-Type: application/vnd.docker.raw-stream\r\nConnection: Upgrade\r\nUpgrade: tcp\r\n\r\n")
			msg := "ok-no-stdin"
			if parts[0] == "exec-sbx-stdin" {
				inData, _ := io.ReadAll(rw.Reader)
				msg = "echo:" + string(inData)
			}
			var hdr [8]byte
			hdr[0] = 1
			binary.BigEndian.PutUint32(hdr[4:8], uint32(len(msg)))
			_, _ = conn.Write(hdr[:])
			_, _ = io.WriteString(conn, msg)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"unexpected_pass_through":true}`))
}

func validCreateSpec(hostDataDir string, allowNetRaw bool) map[string]any {
	hc := map[string]any{
		"Binds": []string{
			hostDataDir + "/tasks/42:/workspace:rw",
			hostDataDir + "/traffic/_ca/mitmproxy-ca-cert.pem:/etc/artex/ca.crt:ro",
			hostDataDir + "/traffic/_ca/ca-certificates.crt:/etc/ssl/certs/ca-certificates.crt:ro",
		},
		"NetworkMode":   "artex-sandbox",
		"Memory":        int64(2048 << 20),
		"MemorySwap":    int64(2048 << 20),
		"NanoCpus":      int64(2_000_000_000),
		"PidsLimit":     int64(256),
		"ShmSize":       int64(512 << 20),
		"CapDrop":       []string{"ALL"},
		"Init":          true,
		"Tmpfs":         map[string]string{"/tmp": "rw,nosuid,nodev,size=512m"},
		"Sysctls":       map[string]string{"net.ipv4.ping_group_range": "0 2147483647"},
		"RestartPolicy": map[string]any{"Name": "no"},
		"Dns":           []string{"172.30.0.1"},
	}
	if allowNetRaw {
		hc["CapAdd"] = []string{"NET_RAW"}
	} else {
		hc["SecurityOpt"] = []string{"no-new-privileges:true"}
	}
	return map[string]any{
		"Image":        "ruoji6/artex-sandbox:latest",
		"Hostname":     "task-42",
		"User":         "1000:1000",
		"WorkingDir":   "/workspace",
		"Cmd":          []string{"sleep", "infinity"},
		"AttachStdin":  false,
		"AttachStdout": false,
		"AttachStderr": false,
		"Tty":          false,
		"Env":          []string{"ARTEX_SANDBOX=1"},
		"Labels": map[string]string{
			"artex.managed":  "true",
			"artex.instance": "abcd1234",
			"artex.scope":    "task",
			"artex.owner_id": "42",
		},
		"HostConfig": hc,
	}
}

func doProxyReq(t *testing.T, srvURL, token, method, path string, body any) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		switch v := body.(type) {
		case string:
			r = strings.NewReader(v)
		default:
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			r = bytes.NewReader(b)
		}
	}
	req, err := http.NewRequest(method, srvURL+path, r)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set(TokenHeader, token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

// newHostDataDir builds a real ARTEX_HOST_DATA_DIR layout so bind validation
// (which Lstat-walks every component) sees legitimate paths plus the symlink
// traps used in the task #13 escape.
func newHostDataDir(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range []string{"tasks/42", "tasks/1", "traffic/_ca"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{"traffic/_ca/mitmproxy-ca-cert.pem", "traffic/_ca/ca-certificates.crt"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("/", filepath.Join(root, "tasks/pwnroot")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "tasks"), filepath.Join(root, "ephemeral")); err != nil {
		t.Fatal(err)
	}
	return root
}

func TestProxyFailsClosedOnBadConfig(t *testing.T) {
	if _, err := New(Config{Token: "tok", HostDataDir: "/srv/artex/data", SandboxUser: "0:0"}); err == nil {
		t.Fatal("expected error when SandboxUser is root")
	}
	if _, err := New(Config{Token: "tok", HostDataDir: "/srv/artex/data", SandboxUser: "1000"}); err == nil {
		t.Fatal("expected error when SandboxUser has no gid")
	}
	if _, err := New(Config{HostDataDir: "/srv/artex/data"}); err == nil {
		t.Fatal("expected error when Token is empty")
	}
	if _, err := New(Config{Token: "tok", HostDataDir: ""}); err == nil {
		t.Fatal("expected error when HostDataDir is empty")
	}
	if _, err := New(Config{Token: "tok", HostDataDir: "/"}); err == nil {
		t.Fatal("expected error when HostDataDir is /")
	}
	if _, err := New(Config{Token: "tok", HostDataDir: "relative/data"}); err == nil {
		t.Fatal("expected error when HostDataDir is relative")
	}
}

func TestProxyAuthAndEndpointAllowlist(t *testing.T) {
	daemon := startFakeDockerDaemon(t)
	hostData := newHostDataDir(t)
	const tok = "secret-proxy-token-32bytes"
	p, err := New(Config{
		SocketPath:     daemon.socketPath,
		Token:          tok,
		HostDataDir:    hostData,
		SandboxNetwork: "artex-sandbox",
		AllowNetRaw:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(p)
	defer ts.Close()

	// 1. Missing or wrong token -> 401 on EVERY endpoint
	for _, tc := range []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/v1.43/_ping"},
		{http.MethodGet, "/v1.43/networks/artex-sandbox"},
		{http.MethodPost, "/v1.43/containers/create?name=artex-sbx-1"},
		{http.MethodPost, "/v1.43/exec/exec-sbx-1/start"},
	} {
		resp := doProxyReq(t, ts.URL, "", tc.method, tc.path, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("no token %s %s: got %d, want 401", tc.method, tc.path, resp.StatusCode)
		}
		resp2 := doProxyReq(t, ts.URL, "wrong-token", tc.method, tc.path, nil)
		resp2.Body.Close()
		if resp2.StatusCode != http.StatusUnauthorized {
			t.Fatalf("wrong token %s %s: got %d, want 401", tc.method, tc.path, resp2.StatusCode)
		}
	}

	// 2. Disallowed endpoints even WITH valid token -> 403
	disallowed := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/v1.43/images/json"},
		{http.MethodPost, "/v1.43/images/create?fromImage=alpine"},
		{http.MethodGet, "/v1.43/info"},
		{http.MethodGet, "/v1.43/version"},
		{http.MethodGet, "/v1.43/volumes"},
		{http.MethodGet, "/v1.43/events"},
		{http.MethodGet, "/v1.43/networks"},
		{http.MethodGet, "/v1.43/networks/artex-internal"},
		{http.MethodDelete, "/v1.43/networks/artex-sandbox"},
		{http.MethodPost, "/v1.43/networks/artex-internal/connect"},
		{http.MethodGet, "/v1.43/containers/json?all=true"}, // missing artex.managed=true filter
		{http.MethodGet, "/v1.43/containers/other-host-ct/json"},
		{http.MethodPost, "/v1.43/containers/other-host-ct/start"},
		{http.MethodPost, "/v1.43/containers/other-host-ct/stop"},
		{http.MethodDelete, "/v1.43/containers/other-host-ct?force=true"},
		{http.MethodPost, "/v1.43/containers/other-host-ct/exec"},
		{http.MethodPost, "/v1.43/containers/cid-sbx-1/restart"},
		{http.MethodPost, "/v1.43/containers/cid-sbx-1/kill"},
		{http.MethodGet, "/v1.43/containers/cid-sbx-1/archive?path=/etc"},
		{http.MethodGet, "/v1.43/exec/exec-foreign/json"},
		{http.MethodPost, "/v1.43/exec/exec-foreign/start"},
		{http.MethodGet, "/v1.43/exec/exec-priv/json"},
		{http.MethodPost, "/v1.43/exec/exec-priv/start"},
	}
	for _, tc := range disallowed {
		resp := doProxyReq(t, ts.URL, tok, tc.method, tc.path, nil)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("disallowed %s %s: got %d, want 403", tc.method, tc.path, resp.StatusCode)
		}
	}
}

func TestProxyBlocksDangerousContainerCreatePayloads(t *testing.T) {
	daemon := startFakeDockerDaemon(t)
	hostData := newHostDataDir(t)
	const tok = "secret-proxy-token-32bytes"

	p, err := New(Config{
		SocketPath:     daemon.socketPath,
		Token:          tok,
		HostDataDir:    hostData,
		SandboxNetwork: "artex-sandbox",
		AllowNetRaw:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(p)
	defer ts.Close()

	mutate := func(fn func(spec map[string]any, hc map[string]any)) map[string]any {
		s := validCreateSpec(hostData, true)
		fn(s, s["HostConfig"].(map[string]any))
		return s
	}

	badCases := []struct {
		desc string
		name string
		body any
	}{
		{"bad name prefix", "evil-ct", validCreateSpec(hostData, true)},
		{"Privileged true", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Privileged"] = true })},
		{"lowercase privileged", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["privileged"] = true })},
		{"PidMode host", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["PidMode"] = "host" })},
		{"IpcMode host", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["IpcMode"] = "host" })},
		{"NetworkMode host", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["NetworkMode"] = "host" })},
		{"NetworkMode internal", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["NetworkMode"] = "artex-internal" })},
		{"bind host root", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Binds"] = []string{"/:/host:rw"} })},
		{"bind docker sock", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Binds"] = []string{"/var/run/docker.sock:/workspace:rw"} })},
		{"bind data dir root", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Binds"] = []string{hostData + ":/workspace:rw"} })},
		{"bind jwt.key via traversal", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Binds"] = []string{hostData + "/tasks/../jwt.key:/workspace:rw"} })},
		{"bind propagation rshared", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Binds"] = []string{hostData + "/tasks/1:/workspace:rw,rshared"} })},
		{"Mounts array smuggling", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Mounts"] = []map[string]any{{"Type": "bind", "Source": "/", "Target": "/host"}} })},
		{"Devices", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Devices"] = []map[string]any{{"PathOnHost": "/dev/sda"}} })},
		{"PortBindings", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["PortBindings"] = map[string]any{} })},
		{"User root string", "artex-sbx-1", mutate(func(s map[string]any, _ map[string]any) { s["User"] = "root" })},
		{"User 0:0", "artex-sbx-1", mutate(func(s map[string]any, _ map[string]any) { s["User"] = "0:0" })},
		{"User 1000:0", "artex-sbx-1", mutate(func(s map[string]any, _ map[string]any) { s["User"] = "1000:0" })},
		{"User empty", "artex-sbx-1", mutate(func(s map[string]any, _ map[string]any) { s["User"] = "" })},
		{"CapAdd SYS_ADMIN", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["CapAdd"] = []string{"SYS_ADMIN"} })},
		{"CapDrop missing ALL", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["CapDrop"] = []string{"NET_ADMIN"} })},
		{"SecurityOpt unconfined", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["SecurityOpt"] = []string{"seccomp=unconfined"} })},
		{"Sysctls arbitrary", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Sysctls"] = map[string]string{"kernel.shmmax": "1"} })},
		{"Tmpfs suid", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Tmpfs"] = map[string]string{"/tmp": "rw,suid,nodev"} })},
		{"missing managed label", "artex-sbx-1", mutate(func(s map[string]any, _ map[string]any) { delete(s["Labels"].(map[string]string), "artex.managed") })},
		{"bad runtime", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) { hc["Runtime"] = "evil-runtime" })},
		// Regression (task #13 escape): lexically-valid binds that resolve outside the data dir.
		{"bind symlinked workspace to host root", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) {
			hc["Binds"] = []string{hostData + "/tasks/pwnroot:/workspace:rw"}
		})},
		{"bind workspace under symlinked scope dir", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) {
			hc["Binds"] = []string{hostData + "/ephemeral/42:/workspace:rw"}
		})},
		{"bind missing workspace", "artex-sbx-1", mutate(func(_ map[string]any, hc map[string]any) {
			hc["Binds"] = []string{hostData + "/tasks/does-not-exist:/workspace:rw"}
		})},
		{"User docker group gid", "artex-sbx-1", mutate(func(s map[string]any, _ map[string]any) { s["User"] = "1000:988" })},
		{"User other uid", "artex-sbx-1", mutate(func(s map[string]any, _ map[string]any) { s["User"] = "1001:1000" })},
	}

	for _, tc := range badCases {
		resp := doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/containers/create?name="+tc.name, tc.body)
		data, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("case %q: got %d (%s), want 403", tc.desc, resp.StatusCode, string(data))
		}
	}

	// Verify AllowNetRaw=false forbids CapAdd: NET_RAW and requires no-new-privileges:true
	pStrict, err := New(Config{
		SocketPath:     daemon.socketPath,
		Token:          tok,
		HostDataDir:    hostData,
		SandboxNetwork: "artex-sandbox",
		AllowNetRaw:    false,
	})
	if err != nil {
		t.Fatal(err)
	}
	tsStrict := httptest.NewServer(pStrict)
	defer tsStrict.Close()

	resp := doProxyReq(t, tsStrict.URL, tok, http.MethodPost, "/v1.43/containers/create?name=artex-sbx-1", validCreateSpec(hostData, true))
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("AllowNetRaw=false should reject CapAdd NET_RAW: got %d", resp.StatusCode)
	}
	resp2 := doProxyReq(t, tsStrict.URL, tok, http.MethodPost, "/v1.43/containers/create?name=artex-sbx-1", validCreateSpec(hostData, false))
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("AllowNetRaw=false valid spec should succeed: got %d", resp2.StatusCode)
	}
}

func TestProxyLegitimateLifecycleAndHijackedExec(t *testing.T) {
	daemon := startFakeDockerDaemon(t)
	hostData := newHostDataDir(t)
	const tok = "secret-proxy-token-32bytes"

	p, err := New(Config{
		SocketPath:     daemon.socketPath,
		Token:          tok,
		HostDataDir:    hostData,
		SandboxNetwork: "artex-sandbox",
		AllowNetRaw:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(p)
	defer ts.Close()

	// Ping
	resp := doProxyReq(t, ts.URL, tok, http.MethodGet, "/v1.43/_ping", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("ping got %d", resp.StatusCode)
	}

	// Inspect sandbox network
	resp = doProxyReq(t, ts.URL, tok, http.MethodGet, "/v1.43/networks/artex-sandbox", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("inspect sandbox network got %d", resp.StatusCode)
	}

	// Inspect missing sandbox container returns 404 (so Ensure knows to create)
	resp = doProxyReq(t, ts.URL, tok, http.MethodGet, "/v1.43/containers/artex-sbx-inst-task-42/json", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("missing sandbox inspect got %d, want 404", resp.StatusCode)
	}

	// Create sandbox container
	resp = doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/containers/create?name=artex-sbx-inst-task-42", validCreateSpec(hostData, true))
	var created struct{ ID string `json:"Id"` }
	_ = json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated || created.ID == "" {
		t.Fatalf("create got %d id=%q", resp.StatusCode, created.ID)
	}

	// Start, Inspect, Stats, List
	resp = doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/containers/"+created.ID+"/start", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("start got %d", resp.StatusCode)
	}
	resp = doProxyReq(t, ts.URL, tok, http.MethodGet, "/v1.43/containers/"+created.ID+"/stats?stream=false", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stats got %d", resp.StatusCode)
	}
	resp = doProxyReq(t, ts.URL, tok, http.MethodGet, `/v1.43/containers/json?all=true&filters=%7B%22label%22%3A%5B%22artex.managed%3Dtrue%22%5D%7D`, nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list got %d", resp.StatusCode)
	}

	// ExecCreate: reject root / privileged
	resp = doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/containers/"+created.ID+"/exec", map[string]any{
		"AttachStdout": true, "Cmd": []string{"id"}, "User": "0:0",
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("root exec create got %d, want 403", resp.StatusCode)
	}
	resp = doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/containers/"+created.ID+"/exec", map[string]any{
		"AttachStdout": true, "Cmd": []string{"id"}, "User": "1000:1000", "Privileged": true,
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("privileged exec create got %d, want 403", resp.StatusCode)
	}

	// ExecCreate: reject any uid:gid other than the configured sandbox user
	// (regression: exec as 1000:<docker gid> reached a bind-mounted docker.sock).
	for _, u := range []string{"1000:988", "1000", "1001:1001"} {
		resp = doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/containers/"+created.ID+"/exec", map[string]any{
			"AttachStdout": true, "Cmd": []string{"id"}, "User": u,
		})
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Fatalf("exec create as %q got %d, want 403", u, resp.StatusCode)
		}
	}

	// ExecCreate + hijacked ExecStart (no stdin)
	runExec := func(attachStdin bool, stdinPayload string) string {
		resp := doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/containers/"+created.ID+"/exec", map[string]any{
			"AttachStdin":  attachStdin,
			"AttachStdout": true,
			"AttachStderr": true,
			"Tty":          false,
			"Cmd":          []string{"sh", "-c", "cat"},
			"WorkingDir":   "/workspace",
			"User":         "1000:1000",
		})
		var ex struct{ ID string `json:"Id"` }
		_ = json.NewDecoder(resp.Body).Decode(&ex)
		resp.Body.Close()
		if resp.StatusCode != http.StatusCreated || ex.ID == "" {
			t.Fatalf("exec create got %d id=%q", resp.StatusCode, ex.ID)
		}

		// Raw TCP upgrade request (mirrors internal/sandbox/docker_client.go)
		addr := strings.TrimPrefix(ts.URL, "http://")
		conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
		body := `{"Detach":false,"Tty":false}`
		reqStr := fmt.Sprintf(
			"POST /v1.43/exec/%s/start HTTP/1.1\r\nHost: docker\r\n%s: %s\r\nConnection: Upgrade\r\nUpgrade: tcp\r\nContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s",
			ex.ID, TokenHeader, tok, len(body), body,
		)
		if _, err := io.WriteString(conn, reqStr); err != nil {
			t.Fatal(err)
		}
		br := bufio.NewReader(conn)
		upResp, err := http.ReadResponse(br, &http.Request{Method: http.MethodPost})
		if err != nil {
			t.Fatal(err)
		}
		if upResp.StatusCode != http.StatusSwitchingProtocols {
			t.Fatalf("exec start status = %d, want 101", upResp.StatusCode)
		}
		if attachStdin {
			_, _ = io.WriteString(conn, stdinPayload)
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.CloseWrite()
			}
		}
		rawOut, err := io.ReadAll(br)
		if err != nil {
			t.Fatal(err)
		}
		if len(rawOut) < 8 {
			t.Fatalf("short frame: %q", string(rawOut))
		}
		n := binary.BigEndian.Uint32(rawOut[4:8])
		// ExecInspect after completion
		iresp := doProxyReq(t, ts.URL, tok, http.MethodGet, "/v1.43/exec/"+ex.ID+"/json", nil)
		iresp.Body.Close()
		if iresp.StatusCode != http.StatusOK {
			t.Fatalf("exec inspect got %d", iresp.StatusCode)
		}
		return string(rawOut[8 : 8+n])
	}

	if got := runExec(false, ""); got != "ok-no-stdin" {
		t.Fatalf("exec without stdin got %q, want ok-no-stdin", got)
	}
	if got := runExec(true, "hello-sandbox"); got != "echo:hello-sandbox" {
		t.Fatalf("exec with stdin got %q, want echo:hello-sandbox", got)
	}

	// Stop & Remove
	resp = doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/containers/"+created.ID+"/stop?t=5", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("stop got %d", resp.StatusCode)
	}
	resp = doProxyReq(t, ts.URL, tok, http.MethodDelete, "/v1.43/containers/"+created.ID+"?force=true&v=true", nil)
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("remove got %d", resp.StatusCode)
	}

	// Network create policy
	resp = doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/networks/create", map[string]any{
		"Name":           "artex-sandbox",
		"CheckDuplicate": true,
		"Driver":         "bridge",
		"Options":        map[string]string{"com.docker.network.bridge.enable_icc": "false"},
		"Labels":         map[string]string{"artex.managed": "true"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("valid network create got %d", resp.StatusCode)
	}
	resp = doProxyReq(t, ts.URL, tok, http.MethodPost, "/v1.43/networks/create", map[string]any{
		"Name":    "evil-net",
		"Driver":  "bridge",
		"Options": map[string]string{"com.docker.network.bridge.enable_icc": "false"},
		"Labels":  map[string]string{"artex.managed": "true"},
	})
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("evil network create got %d, want 403", resp.StatusCode)
	}
	_ = context.Background()
}

func TestCheckNoSymlinkPath(t *testing.T) {
	root := newHostDataDir(t)
	if err := os.Symlink("/etc/shadow", filepath.Join(root, "traffic/_ca/evil.pem")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		rel     string
		wantDir bool
		ok      bool
	}{
		{"tasks/42", true, true},
		{"traffic/_ca/ca-certificates.crt", false, true},
		{"traffic/_ca/evil.pem", false, false}, // symlinked file
		{"tasks/pwnroot", true, false},         // symlink to /
		{"ephemeral/42", true, false},          // symlinked parent
		{"tasks/missing", true, false},         // docker would create it
		{"traffic/_ca", false, false},          // dir where file expected
		{"traffic/_ca/ca-certificates.crt", true, false},
	} {
		err := checkNoSymlinkPath(root, tc.rel, tc.wantDir)
		if (err == nil) != tc.ok {
			t.Errorf("checkNoSymlinkPath(%q, dir=%v) err=%v, want ok=%v", tc.rel, tc.wantDir, err, tc.ok)
		}
	}
	if err := checkNoSymlinkPath(filepath.Join(root, "not-mounted"), "tasks/42", true); err == nil {
		t.Error("expected failure when the data dir is not visible to the proxy")
	}
}
