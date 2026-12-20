package server

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Autumn-27/artex/agent"
)

func proxyTestManager(t *testing.T) *Manager {
	t.Helper()
	m, err := NewManager(t.TempDir(), "")
	if err != nil {
		t.Skipf("postgres unavailable (%v) - skipping", err)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func TestProxyFailureClassification(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"proxy connect", errors.New("proxyconnect tcp: connection refused"), true},
		{"reset", errors.New("dial tcp: connection reset by peer"), false},
		{"eof", errors.New("unexpected EOF"), false},
		{"quota", errors.New("status 429: insufficient_quota"), false},
		{"auth", errors.New("status 401: invalid api key"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isProxyFailure(tc.err); got != tc.want {
				t.Fatalf("isProxyFailure(%v)=%v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

func TestIsGlobalProxyDialFailureClassification(t *testing.T) {
	const proxy = "socks5://user:pass@38.11.173.12:1080"
	proxyAddr := &net.TCPAddr{IP: net.ParseIP("38.11.173.12"), Port: 1080}
	targetAddr := &net.TCPAddr{IP: net.ParseIP("203.0.113.9"), Port: 443}

	socksProxyDialDown := &net.OpError{
		Op:  "socks connect",
		Net: "tcp",
		Err: &net.OpError{Op: "dial", Net: "tcp", Addr: proxyAddr, Err: errors.New("connection refused")},
	}
	socksProxyAuthErr := &net.OpError{
		Op:     "socks connect",
		Net:    "tcp",
		Source: proxyAddr,
		Addr:   targetAddr,
		Err:    errors.New("username/password authentication failed"),
	}
	socksTargetRefused := &net.OpError{
		Op:     "socks connect",
		Net:    "tcp",
		Source: proxyAddr,
		Addr:   targetAddr,
		Err:    errors.New("unknown error connection refused"),
	}
	socksTargetUnreachable := &net.OpError{
		Op:     "socks connect",
		Net:    "tcp",
		Source: proxyAddr,
		Addr:   targetAddr,
		Err:    errors.New("unknown error host unreachable"),
	}
	httpProxyDialDown := &net.OpError{Op: "dial", Net: "tcp", Addr: proxyAddr, Err: errors.New("i/o timeout")}
	targetDialDown := &net.OpError{Op: "dial", Net: "tcp", Addr: targetAddr, Err: errors.New("connection refused")}
	recordingProxyDown := &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8788}, Err: errors.New("connection refused")}
	proxyDNSErr := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "proxy.corp.internal", Err: "no such host"}}
	targetDNSErr := &net.OpError{Op: "dial", Net: "tcp", Err: &net.DNSError{Name: "target.example", Err: "no such host"}}

	for _, tc := range []struct {
		name  string
		proxy string
		err   error
		want  bool
	}{
		{"socks proxy dial failed", proxy, socksProxyDialDown, true},
		{"url.Error wrapping socks proxy dial", proxy, &url.Error{Op: "Get", URL: "https://target.example", Err: socksProxyDialDown}, true},
		{"socks proxy auth rejected", proxy, socksProxyAuthErr, true},
		{"socks target refused (proxy alive)", proxy, socksTargetRefused, false},
		{"socks target host unreachable (proxy alive)", proxy, socksTargetUnreachable, false},
		{"direct tcp dial to proxy failed", proxy, httpProxyDialDown, true},
		{"target dial refused is not proxy", proxy, targetDialDown, false},
		{"recording proxy dial refused is not egress proxy", proxy, recordingProxyDown, false},
		{"proxy hostname DNS failure", "socks5://proxy.corp.internal:1080", proxyDNSErr, true},
		{"target hostname DNS failure", "socks5://proxy.corp.internal:1080", targetDNSErr, false},
		{"http proxyconnect failure", "http://38.11.173.12:8080", errors.New("proxyconnect tcp: dial tcp 38.11.173.12:8080: i/o timeout"), true},
		{"http 407 proxy auth required", "http://38.11.173.12:8080", errors.New("Proxy Authentication Required"), true},
		{"plain target 404", proxy, errors.New("status 404: target not found"), false},
		{"target unexpected EOF", proxy, errors.New(`Get "https://target.example/x": unexpected EOF`), false},
		{"bash syntax unexpected EOF text", proxy, errors.New("bash: -c: line 1: unexpected EOF while looking for matching `''"), false},
		{"scanner socks text", proxy, errors.New("found socks4://10.0.0.1:1080 connection refused"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := isGlobalProxyDialFailure(tc.err, tc.proxy); got != tc.want {
				t.Fatalf("isGlobalProxyDialFailure(%v, %q) = %v, want %v", tc.err, tc.proxy, got, tc.want)
			}
		})
	}
	if !isSocksTargetReply(socksTargetUnreachable, proxy) {
		t.Fatal("expected SOCKS5 host unreachable reply to be recognized as target-side reply")
	}
	if isSocksTargetReply(socksProxyDialDown, proxy) {
		t.Fatal("proxy dial failure must not be treated as SOCKS5 target reply")
	}
}

func TestConfirmProxyUnavailableSingleflightAndTTL(t *testing.T) {
	m := &Manager{globalProxy: "socks5://38.11.173.12:1080"}
	s := &Server{m: m, ctx: context.Background()}

	var probes atomic.Int64
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	s.proxyProbe = func(context.Context, string, string, []string, time.Duration) egressProbeResult {
		probes.Add(1)
		once.Do(func() { close(started) })
		<-release
		return egressProbeResult{OK: true, ExitIP: "203.0.113.7"}
	}

	const workers = 16
	var wg sync.WaitGroup
	results := make([]bool, workers)
	for i := range workers {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx] = s.confirmProxyUnavailable(m.globalProxy).OK
		}(i)
	}
	<-started
	time.Sleep(15 * time.Millisecond)
	close(release)
	wg.Wait()

	if got := probes.Load(); got != 1 {
		t.Fatalf("singleflight probe calls = %d, want 1", got)
	}
	for i, ok := range results {
		if !ok {
			t.Fatalf("worker %d saw OK=false, want true", i)
		}
	}
	// Immediate follow-up within TTL must reuse the cached result.
	if res := s.confirmProxyUnavailable(m.globalProxy); !res.OK {
		t.Fatalf("cached probe result = %+v, want OK=true", res)
	}
	if got := probes.Load(); got != 1 {
		t.Fatalf("TTL cache missed: probe calls = %d, want 1", got)
	}
}

func TestHandleProxyFailureNoDuplicateProbeWithPool(t *testing.T) {
	m := &Manager{
		globalProxy: "http://38.11.173.12:8080",
		proxyPool: &proxyPoolState{
			active: "a",
			entries: []proxyPoolEntry{{
				ProxyPoolEntry: ProxyPoolEntry{ID: "a", Enabled: true, Health: "healthy"},
				RawURL:         "http://38.11.173.12:8080",
			}},
		},
	}
	s := &Server{m: m, ctx: context.Background(), proxyPoolWake: make(chan struct{}, 1)}
	var probes atomic.Int64
	s.proxyProbe = func(context.Context, string, string, []string, time.Duration) egressProbeResult {
		probes.Add(1)
		return egressProbeResult{Error: "proxy down"}
	}
	// Pre-populate cooldown so pauseProxyTask (which needs pg) is not invoked;
	// we specifically verify that handleProxyFailure + pool failure only probes once.
	s.proxyPauseLastAt = time.Now()
	s.handleProxyFailure("42", errors.New("proxyconnect tcp: connection refused"))
	if got := probes.Load(); got != 1 {
		t.Fatalf("handleProxyFailure with pool probed %d times, want 1", got)
	}
}

func TestAllowProxyPauseCooldown(t *testing.T) {
	s := &Server{}
	if !s.allowProxyPause() {
		t.Fatal("first proxy pause must be allowed")
	}
	if s.allowProxyPause() {
		t.Fatal("second proxy pause inside cooldown must be suppressed")
	}
	s.proxyPauseMu.Lock()
	s.proxyPauseLastAt = time.Now().Add(-proxyPauseCooldown - time.Second)
	s.proxyPauseMu.Unlock()
	if !s.allowProxyPause() {
		t.Fatal("proxy pause after cooldown elapsed must be allowed")
	}
}

func TestTaskUsesGlobalProxyAndSkipsProbeForOverriddenRoutes(t *testing.T) {
	m := &Manager{globalProxy: "http://38.11.173.12:8080"}
	s := &Server{
		m:   m,
		ctx: context.Background(),
		proxyRoutes: &proxyRouteRuntime{
			routes: map[string]ContainerProxyRoute{
				"task:1": {Scope: "task", OwnerID: "1", Mode: "direct"},
				"task:2": {Scope: "task", OwnerID: "2", Mode: "proxy", ProxyURL: "http://10.0.0.2:8080"},
				"task:3": {Scope: "task", OwnerID: "3", Mode: "inherit"},
				"task:4": {Scope: "task", OwnerID: "4", Mode: "pool"},
			},
		},
	}
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"1", false}, // direct
		{"2", false}, // dedicated custom proxy
		{"3", true},  // explicit inherit
		{"4", true},  // pool
		{"5", true},  // default (no override)
	} {
		if got := s.taskUsesGlobalProxy(tc.id); got != tc.want {
			t.Errorf("taskUsesGlobalProxy(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}

	var probes atomic.Int64
	s.proxyProbe = func(context.Context, string, string, []string, time.Duration) egressProbeResult {
		probes.Add(1)
		return egressProbeResult{Error: "down"}
	}
	downErr := errors.New("proxyconnect tcp: connection refused")
	s.handleProxyFailure("1", downErr)
	s.handleProxyFailure("2", downErr)
	s.handleProxyToolFailure(agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 1}), downErr)
	s.handleProxyToolFailure(agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 2}), downErr)
	if got := probes.Load(); got != 0 {
		t.Fatalf("direct/custom-proxy tasks triggered %d global probe(s), want 0", got)
	}

	// Verify eligibleGlobalProxyTasks filters out direct, custom proxy, paused,
	// and terminal tasks, keeping only running inherit/pool tasks.
	makeTask := func(id, status string, paused bool) *Task {
		tk := &Task{ID: id}
		tk.updateLifecycle(func(st *taskLifecycleState) {
			st.Status = status
			st.Paused = paused
		})
		return tk
	}
	m.tasks = map[string]*Task{
		"1": makeTask("1", "running", false),
		"2": makeTask("2", "running", false),
		"3": makeTask("3", "running", false),
		"4": makeTask("4", "running", false),
		"5": makeTask("5", "running", false),
		"6": makeTask("6", "running", true),
		"7": makeTask("7", "done", false),
	}
	eligible := s.eligibleGlobalProxyTasks()
	gotIDs := map[string]bool{}
	for _, tk := range eligible {
		gotIDs[tk.ID] = true
	}
	for _, wantID := range []string{"3", "4", "5"} {
		if !gotIDs[wantID] {
			t.Fatalf("eligibleGlobalProxyTasks missing global-proxy task %s: %v", wantID, gotIDs)
		}
	}
	for _, excludedID := range []string{"1", "2", "6", "7"} {
		if gotIDs[excludedID] {
			t.Fatalf("eligibleGlobalProxyTasks included non-eligible task %s: %v", excludedID, gotIDs)
		}
	}

	// When only direct/custom-proxy tasks exist, a traffic failure must not
	// pause anything or consume the pause cooldown.
	m.tasks = map[string]*Task{
		"1": makeTask("1", "running", false),
		"2": makeTask("2", "running", false),
	}
	s.handleProxyTrafficFailure(downErr)
	if !s.proxyPauseLastAt.IsZero() {
		t.Fatal("handleProxyTrafficFailure consumed pause cooldown when no global-proxy task was eligible")
	}
}

func TestUnifiedRunProxyProbeReceivesServerContextAndCancels(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{globalProxy: "http://38.11.173.12:8080"}
	s := &Server{m: m, ctx: ctx}

	var gotCtxs []context.Context
	var mu sync.Mutex
	s.proxyProbe = func(pctx context.Context, _ string, _ string, _ []string, _ time.Duration) egressProbeResult {
		mu.Lock()
		gotCtxs = append(gotCtxs, pctx)
		mu.Unlock()
		return egressProbeResult{OK: true}
	}

	downErr := errors.New("proxyconnect tcp: connection refused")
	s.handleProxyTrafficFailure(downErr)
	// Clear TTL cache so handleProxyToolFailure runs a second probe through runProxyProbe.
	s.proxyGateMu.Lock()
	s.proxyGateAt = time.Time{}
	s.proxyGateMu.Unlock()
	s.handleProxyToolFailure(agent.WithRunInfo(context.Background(), agent.RunInfo{TaskID: 9}), downErr)

	if len(gotCtxs) != 2 {
		t.Fatalf("got %d probe ctxs, want 2", len(gotCtxs))
	}
	for i, c := range gotCtxs {
		if c != ctx {
			t.Fatalf("probe %d received ctx=%v, want server ctx", i, c)
		}
	}

	// Verify real probeEgress honors server shutdown cancellation and never
	// returns OK=false to pause tasks while shutting down.
	s.proxyProbe = nil
	s.proxyGateMu.Lock()
	s.proxyGateAt = time.Time{}
	s.proxyGateMu.Unlock()
	cancel()
	start := time.Now()
	res := s.confirmProxyUnavailable(m.globalProxy)
	if !res.OK {
		t.Fatalf("canceled server shutdown probe returned OK=false: %+v", res)
	}
	if time.Since(start) > time.Second {
		t.Fatalf("canceled server shutdown probe took %v, expected immediate return", time.Since(start))
	}
}

func TestProbeEgressEchoHiccupVsDeadProxy(t *testing.T) {
	// Echo endpoint returning HTTP 429 through an otherwise healthy proxy:
	// probeEgress still reports OK=false (no IP for manual UI test) while
	// marking proxyAlive=true so automatic confirmation on default probes does
	// not falsely pause tasks.
	echo429 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusTooManyRequests)
	}))
	defer echo429.Close()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp, err := http.Get(r.URL.String())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer proxy.Close()

	res := probeEgress(context.Background(), proxy.URL, "", []string{echo429.URL}, 3*time.Second)
	if res.OK {
		t.Fatalf("probeEgress on HTTP 429 must report OK=false for UI, got %+v", res)
	}
	if !res.proxyAlive {
		t.Fatalf("probeEgress on HTTP 429 via healthy proxy should mark proxyAlive=true: %+v", res)
	}

	// Automatic confirmation without a custom egress_probe_url treats proxyAlive
	// as healthy (no false pause).
	s := &Server{
		m:   &Manager{globalProxy: proxy.URL},
		ctx: context.Background(),
		proxyProbe: func(ctx context.Context, proxyRaw, ca string, _ []string, timeout time.Duration) egressProbeResult {
			return probeEgress(ctx, proxyRaw, ca, []string{echo429.URL}, timeout)
		},
	}
	if conf := s.confirmProxyUnavailable(proxy.URL); !conf.OK {
		t.Fatalf("confirmProxyUnavailable treated echo-site 429 as dead proxy: %+v", conf)
	}

	// Genuinely dead proxy must still report OK=false and proxyAlive=false.
	deadRes := probeEgress(context.Background(), "socks5://127.0.0.1:1", "", []string{"http://example.invalid/ip"}, 2*time.Second)
	if deadRes.OK || deadRes.proxyAlive {
		t.Fatalf("dead proxy must report OK=false and proxyAlive=false: %+v", deadRes)
	}
}

func TestProxyTrafficFailureRespectsPerTaskRoutesCooldownAndChat(t *testing.T) {
	m := proxyTestManager(t)
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "socks5://38.11.173.12:1080"

	inheritTask, err := m.CreateTask("inherit global proxy", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	directTask, err := m.CreateTask("direct task", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	customTask, err := m.CreateTask("custom proxy task", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = m.DeleteTask(inheritTask.ID, DeleteTaskOptions{})
		_, _ = m.DeleteTask(directTask.ID, DeleteTaskOptions{})
		_, _ = m.DeleteTask(customTask.ID, DeleteTaskOptions{})
	}()

	s.proxyRoutes = &proxyRouteRuntime{
		routes: map[string]ContainerProxyRoute{
			"task:" + directTask.ID: {Scope: "task", OwnerID: directTask.ID, Mode: "direct"},
			"task:" + customTask.ID: {Scope: "task", OwnerID: customTask.ID, Mode: "proxy", ProxyURL: "http://10.0.0.9:8080"},
		},
	}

	var chatCanceled atomic.Bool
	s.chatCancel[inheritTask.ID] = func(error) { chatCanceled.Store(true) }

	var probes atomic.Int64
	s.proxyProbe = func(context.Context, string, string, []string, time.Duration) egressProbeResult {
		probes.Add(1)
		return egressProbeResult{Error: "全部探测地址均失败"}
	}

	// 1. Target-side EOF error must not probe or pause any task.
	s.handleProxyTrafficFailure(errors.New(`Get "https://target.example/x": unexpected EOF`))
	if got := probes.Load(); got != 0 {
		t.Fatalf("target-side error probed %d time(s), want 0", got)
	}
	if st := inheritTask.lifecycleSnapshot(); st.Paused {
		t.Fatalf("target-side error paused inherit task: %+v", st)
	}

	// 2. Real global proxy dial outage pauses ONLY inheritTask, keeps direct/custom
	// running, and keeps Main Agent chat alive.
	down := &net.OpError{
		Op:  "socks connect",
		Net: "tcp",
		Err: &net.OpError{Op: "dial", Net: "tcp", Addr: &net.TCPAddr{IP: net.ParseIP("38.11.173.12"), Port: 1080}, Err: errors.New("connection refused")},
	}
	s.handleProxyTrafficFailure(down)
	if got := probes.Load(); got != 1 {
		t.Fatalf("real outage probed %d time(s), want 1", got)
	}
	if st := inheritTask.lifecycleSnapshot(); !st.Paused || st.PauseReason != "paused_by_proxy" {
		t.Fatalf("inherit task was not paused by proxy: %+v", st)
	}
	if st := directTask.lifecycleSnapshot(); st.Paused {
		t.Fatalf("direct task was falsely paused by global proxy outage: %+v", st)
	}
	if st := customTask.lifecycleSnapshot(); st.Paused {
		t.Fatalf("custom-proxy task was falsely paused by global proxy outage: %+v", st)
	}
	if chatCanceled.Load() {
		t.Fatal("global proxy pause must not cancel Main Agent chat")
	}

	// 3. Explicit user pause on an already proxy-paused task cancels Main Agent chat.
	if _, err := s.applyTaskControl(inheritTask, "pause"); err != nil {
		t.Fatalf("explicit user pause failed: %v", err)
	}
	if !chatCanceled.Load() {
		t.Fatal("explicit user pause on proxy-paused task must cancel Main Agent chat")
	}

	// 4. Cooldown suppresses repeated pauses on another eligible task.
	extraTask, err := m.CreateTask("cooldown check", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(extraTask.ID, DeleteTaskOptions{}) }()
	s.handleProxyTrafficFailure(down)
	if st := extraTask.lifecycleSnapshot(); st.Paused {
		t.Fatalf("cooldown failed to suppress repeated pause: %+v", st)
	}
}

func TestPauseAllProxyTasksSkipsDirectAndCustomProxyTasks(t *testing.T) {
	m := proxyTestManager(t)
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "http://38.11.173.12:8080"

	inheritTask, err := m.CreateTask("pool inherit", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	poolTask, err := m.CreateTask("pool explicit", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	directTask, err := m.CreateTask("pool direct", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	customTask, err := m.CreateTask("pool custom", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = m.DeleteTask(inheritTask.ID, DeleteTaskOptions{})
		_, _ = m.DeleteTask(poolTask.ID, DeleteTaskOptions{})
		_, _ = m.DeleteTask(directTask.ID, DeleteTaskOptions{})
		_, _ = m.DeleteTask(customTask.ID, DeleteTaskOptions{})
	}()

	s.proxyRoutes = &proxyRouteRuntime{
		routes: map[string]ContainerProxyRoute{
			"task:" + poolTask.ID:   {Scope: "task", OwnerID: poolTask.ID, Mode: "pool"},
			"task:" + directTask.ID: {Scope: "task", OwnerID: directTask.ID, Mode: "direct"},
			"task:" + customTask.ID: {Scope: "task", OwnerID: customTask.ID, Mode: "proxy", ProxyURL: "http://10.0.0.8:8080"},
		},
	}

	s.pauseAllProxyTasks(errors.New("代理池暂无健康成员"))

	if st := inheritTask.lifecycleSnapshot(); !st.Paused || st.PauseReason != "paused_by_proxy" {
		t.Fatalf("inherit task not paused: %+v", st)
	}
	if st := poolTask.lifecycleSnapshot(); !st.Paused || st.PauseReason != "paused_by_proxy" {
		t.Fatalf("pool task not paused: %+v", st)
	}
	if st := directTask.lifecycleSnapshot(); st.Paused {
		t.Fatalf("direct task was falsely paused: %+v", st)
	}
	if st := customTask.lifecycleSnapshot(); st.Paused {
		t.Fatalf("custom-proxy task was falsely paused: %+v", st)
	}
}

func TestProxyPauseCauseIsDistinct(t *testing.T) {
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(agent.AbortPausedByProxy)
	code, short, _, ok := agent.AbortReason(ctx)
	if !ok || code != "paused_by_proxy" || short == "" {
		t.Fatalf("proxy cause = %q/%q/%v", code, short, ok)
	}
}

func TestProxyReconnectReasonGate(t *testing.T) {
	for _, tc := range []struct {
		reason string
		want   bool
	}{
		{"paused_by_proxy", true},
		{"paused_by_user", false},
		{"paused_by_schedule", false},
		{"paused_by_orchestrator", false},
	} {
		got := tc.reason == "paused_by_proxy"
		if got != tc.want {
			t.Errorf("reason %q gate=%v, want %v", tc.reason, got, tc.want)
		}
	}
}

func TestProxyAdmissionRechecksReasonAfterSnapshot(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("proxy gate", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	if err := m.ApplyProxyPause(task.ID); err != nil {
		t.Fatal(err)
	}
	s := newAdmissionTestServer(m, nil)
	s.engine.Pause(task.ID, agent.AbortPausedByProxy)
	// Simulate a user re-pause winning after proxyReconnectSuccess took its
	// snapshot but before the admission lock was acquired.
	if _, err := m.pg.Exec(`UPDATE tasks SET pause_reason='paused_by_user' WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	task.updateLifecycle(func(v *taskLifecycleState) { v.PauseReason = "paused_by_user" })
	if _, err := s.admitTaskWhenScheduledWithReason(task, "resume", true, false, "paused_by_proxy", true); err == nil {
		t.Fatal("proxy admission passed after user changed pause reason")
	}
	if !s.engine.IsPaused(task.ID) {
		t.Fatal("user re-pause barrier was cleared")
	}
}

func TestProxyQueuedAdmissionDoesNotResumeEngine(t *testing.T) {
	m := proxyTestManager(t)
	if err := m.SetConcurrency(true, 1); err != nil {
		t.Fatal(err)
	}
	holder, err := m.CreateTask("holder", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	proxyTask, err := m.CreateTask("queued proxy", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = m.DeleteTask(holder.ID, DeleteTaskOptions{})
		_, _ = m.DeleteTask(proxyTask.ID, DeleteTaskOptions{})
	}()
	if err := m.ApplyProxyPause(proxyTask.ID); err != nil {
		t.Fatal(err)
	}
	s := newAdmissionTestServer(m, nil)
	s.engine.started.Store(holder.ID, true)
	s.engine.Pause(proxyTask.ID, agent.AbortPausedByProxy)
	queued, err := s.admitTaskWhenScheduledWithReason(proxyTask, "resume", true, false, "paused_by_proxy", true)
	if err != nil {
		t.Fatal(err)
	}
	if !queued {
		t.Fatal("proxy task was expected to queue behind the running holder")
	}
	if !s.engine.IsPaused(proxyTask.ID) {
		t.Fatal("queued proxy task was resumed")
	}
}

func TestTerminalStatusClearsProxyReconnectState(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("terminal proxy", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	if err := m.ApplyProxyPause(task.ID); err != nil {
		t.Fatal(err)
	}
	task.updateLifecycle(func(v *taskLifecycleState) {
		v.ReconnectAttempt, v.ReconnectMax, v.ReconnectNextAt = 2, 5, 123
		v.ReconnectExhausted, v.ReconnectLastError = true, "proxy down"
	})
	if err := m.SetTaskStatus(task.ID, "timeout"); err != nil {
		t.Fatal(err)
	}
	stored, err := m.pg.GetTask(mustTaskID(t, task.ID))
	if err != nil {
		t.Fatal(err)
	}
	if stored.PauseReason != "" {
		t.Fatalf("terminal row retained pause reason %q", stored.PauseReason)
	}
	st := task.lifecycleSnapshot()
	if st.PauseReason != "" || st.ReconnectAttempt != 0 || st.ReconnectNextAt != 0 || st.ReconnectExhausted {
		t.Fatalf("terminal lifecycle retained reconnect state: %+v", st)
	}
}

func TestProxyAdmissionPreservesCalendarOverride(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("calendar proxy", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	if _, err := m.pg.Exec(`UPDATE tasks SET schedule_paused=true, schedule_manual_until='2099-01-01 00:00:00+00' WHERE id=$1`, task.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyProxyPause(task.ID); err != nil {
		t.Fatal(err)
	}
	s := newAdmissionTestServer(m, nil)
	s.engine.Pause(task.ID, agent.AbortPausedByProxy)
	if queued, err := s.admitTaskWhenScheduledWithReason(task, "resume", true, false, "paused_by_proxy", true); err != nil || queued {
		t.Fatalf("proxy admission queued=%v err=%v", queued, err)
	}
	var schedulePaused bool
	var manualUntil time.Time
	if err := m.pg.QueryRow(`SELECT schedule_paused, schedule_manual_until FROM tasks WHERE id=$1`, task.ID).Scan(&schedulePaused, &manualUntil); err != nil {
		t.Fatal(err)
	}
	if !schedulePaused || !manualUntil.Equal(time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("proxy admission changed calendar state: paused=%v until=%v", schedulePaused, manualUntil)
	}
}

func TestProxyReconnectSuccessKeepsCompetingUserPauseBarrier(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("proxy success race", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "http://proxy.invalid"
	if _, err := m.ApplyProxyPauseWithCallback(task.ID, func() { s.engine.Pause(task.ID, agent.AbortPausedByProxy) }); err != nil {
		t.Fatal(err)
	}

	var pauseErr error
	s.proxyReconnectSuccessWithHook(func() {
		_, pauseErr = s.applyTaskControl(task, "pause")
	})
	if pauseErr != nil {
		t.Fatalf("competing user pause failed: %v", pauseErr)
	}
	state := task.lifecycleSnapshot()
	if state.PauseReason != "paused_by_user" || !state.Paused {
		t.Fatalf("user pause was overwritten: %+v", state)
	}
	if !s.engine.IsPaused(task.ID) {
		t.Fatal("user pause barrier was cleared by a post-admission Resume")
	}
}

func TestProxyPauseBarrierInstalledBeforeControlUnlock(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("proxy barrier", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "http://proxy.invalid"

	userDone := make(chan error, 1)
	transitioned, err := m.ApplyProxyPauseWithCallback(task.ID, func() {
		s.engine.Pause(task.ID, agent.AbortPausedByProxy)
		if !s.engine.IsPaused(task.ID) {
			t.Fatal("proxy barrier was not installed in the locked callback")
		}
		go func() {
			_, pauseErr := s.applyTaskControl(task, "pause")
			userDone <- pauseErr
		}()
		select {
		case <-userDone:
			t.Fatal("user pause acquired concMu before proxy callback returned")
		case <-time.After(20 * time.Millisecond):
		}
	})
	if err != nil || !transitioned {
		t.Fatalf("proxy transition=%v err=%v", transitioned, err)
	}
	if err := <-userDone; err != nil {
		t.Fatalf("concurrent user pause failed: %v", err)
	}
	if !s.engine.IsPaused(task.ID) {
		t.Fatal("concurrent user pause left the engine running")
	}
	if got := task.lifecycleSnapshot().PauseReason; got != "paused_by_user" {
		t.Fatalf("concurrent user pause reason=%q", got)
	}
}

func TestProxyPauseDoesNotReviveExhaustedOrNonProxyTasks(t *testing.T) {
	m := proxyTestManager(t)
	exhausted, err := m.CreateTask("exhausted proxy", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	userPaused, err := m.CreateTask("user paused", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	other, err := m.CreateTask("new proxy failure", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = m.DeleteTask(exhausted.ID, DeleteTaskOptions{})
		_, _ = m.DeleteTask(userPaused.ID, DeleteTaskOptions{})
		_, _ = m.DeleteTask(other.ID, DeleteTaskOptions{})
	}()
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "http://proxy.invalid"
	if err := m.ApplyProxyPause(exhausted.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplyTaskPauseOriginReason(userPaused.ID, "paused_by_user", false); err != nil {
		t.Fatal(err)
	}
	exhausted.updateLifecycle(func(v *taskLifecycleState) {
		v.ReconnectAttempt, v.ReconnectMax, v.ReconnectNextAt = 5, 5, 12345
		v.ReconnectExhausted, v.ReconnectLastError = true, "proxy down"
	})
	userPaused.updateLifecycle(func(v *taskLifecycleState) {
		v.ReconnectAttempt, v.ReconnectMax, v.ReconnectNextAt = 3, 7, 23456
		v.ReconnectExhausted, v.ReconnectLastError = true, "manual pause state"
	})
	exhaustedBefore := exhausted.lifecycleSnapshot()
	userBefore := userPaused.lifecycleSnapshot()

	// A no-op proxy pause on an already paused task must not reset either state.
	s.pauseProxyTask(exhausted.ID, errors.New("another proxy failure"))
	s.pauseProxyTask(userPaused.ID, errors.New("proxy failure while user paused"))
	if got := exhausted.lifecycleSnapshot(); got.ReconnectNextAt != exhaustedBefore.ReconnectNextAt || !got.ReconnectExhausted || got.ReconnectLastError != exhaustedBefore.ReconnectLastError {
		t.Fatalf("exhausted task was revived: before=%+v after=%+v", exhaustedBefore, got)
	}
	if got := userPaused.lifecycleSnapshot(); got.PauseReason != "paused_by_user" || got.ReconnectNextAt != userBefore.ReconnectNextAt || !got.ReconnectExhausted {
		t.Fatalf("user-paused task was mutated: before=%+v after=%+v", userBefore, got)
	}

	// A genuinely new proxy pause of another running task initializes only that
	// task's reconnect round.
	s.pauseProxyTask(other.ID, errors.New("new proxy failure"))
	if got := exhausted.lifecycleSnapshot(); got.ReconnectNextAt != exhaustedBefore.ReconnectNextAt || !got.ReconnectExhausted {
		t.Fatalf("subsequent proxy pause revived exhausted task: %+v", got)
	}
	if got := other.lifecycleSnapshot(); got.PauseReason != "paused_by_proxy" || got.ReconnectMax == 0 || got.ReconnectExhausted {
		t.Fatalf("new proxy task did not initialize reconnect state: %+v", got)
	}
}

func TestProxyReconnectRoundResetsAfterManualResume(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("proxy retry round", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "http://proxy.invalid"
	if err := m.ApplyProxyPause(task.ID); err != nil {
		t.Fatal(err)
	}
	s.engine.Pause(task.ID, agent.AbortPausedByProxy)
	task.updateLifecycle(func(v *taskLifecycleState) {
		v.ReconnectAttempt, v.ReconnectMax, v.ReconnectNextAt = 5, 5, 12345
		v.ReconnectExhausted, v.ReconnectLastError = true, "proxy exhausted"
	})
	if _, err := s.applyTaskControl(task, "resume"); err != nil {
		t.Fatal(err)
	}
	resumed := task.lifecycleSnapshot()
	if resumed.PauseReason != "" || resumed.ReconnectAttempt != 0 || resumed.ReconnectMax != 0 || resumed.ReconnectNextAt != 0 || resumed.ReconnectExhausted || resumed.ReconnectLastError != "" {
		t.Fatalf("manual resume retained reconnect state: %+v", resumed)
	}
	s.pauseProxyTask(task.ID, errors.New("proxy failed again"))
	paused := task.lifecycleSnapshot()
	if paused.PauseReason != "paused_by_proxy" || paused.ReconnectAttempt != 0 || paused.ReconnectExhausted {
		t.Fatalf("new proxy round was not reset: %+v", paused)
	}
	if paused.ReconnectMax == 0 || paused.ReconnectNextAt == 0 || paused.ReconnectLastError == "" {
		t.Fatalf("new proxy round did not initialize reconnect state: %+v", paused)
	}
}

func TestProxyReconnectDropsStaleProbeFailureAfterNewRound(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("proxy stale probe", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "http://proxy.invalid"
	// Keep the canceled test server from starting its supervisor. The test owns
	// the reconnect tick and injects a blocking probe below.
	s.proxyReconnect.mu.Lock()
	s.proxyReconnect.wake = make(chan struct{}, 1)
	s.proxyReconnect.mu.Unlock()
	oldMax, hadMax, err := m.pg.GetSetting(settingProxyReconnectMax)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if hadMax {
			_ = m.pg.SetSetting(settingProxyReconnectMax, oldMax)
		} else {
			_, _ = m.pg.Exec(`DELETE FROM settings WHERE key=$1`, settingProxyReconnectMax)
		}
	}()
	if err := m.pg.SetSetting(settingProxyReconnectMax, "1"); err != nil {
		t.Fatal(err)
	}
	s.proxyProbe = func(context.Context, string, string, []string, time.Duration) egressProbeResult {
		return egressProbeResult{Error: "initial probe failure"}
	}
	s.pauseProxyTask(task.ID, errors.New("initial proxy failure"))
	task.updateLifecycle(func(v *taskLifecycleState) { v.ReconnectNextAt = 0 })
	oldRound := task.lifecycleSnapshot().ReconnectGeneration
	probeStarted := make(chan struct{})
	releaseProbe := make(chan struct{})
	var probeStartedOnce sync.Once
	s.proxyProbe = func(context.Context, string, string, []string, time.Duration) egressProbeResult {
		probeStartedOnce.Do(func() { close(probeStarted) })
		<-releaseProbe
		return egressProbeResult{Error: "stale probe failure"}
	}
	tickDone := make(chan struct{})
	go func() {
		s.proxyReconnectTick()
		close(tickDone)
	}()
	select {
	case <-probeStarted:
	case <-time.After(time.Second):
		t.Fatal("reconnect tick did not start its probe")
	}
	if _, err := s.applyTaskControl(task, "resume"); err != nil {
		t.Fatal(err)
	}
	s.pauseProxyTask(task.ID, errors.New("new proxy failure"))
	newRound := task.lifecycleSnapshot()
	if newRound.ReconnectGeneration == oldRound || newRound.ReconnectAttempt != 0 || newRound.ReconnectExhausted {
		t.Fatalf("new proxy round was not established: old=%d new=%+v", oldRound, newRound)
	}
	close(releaseProbe)
	select {
	case <-tickDone:
	case <-time.After(time.Second):
		t.Fatal("reconnect tick did not finish")
	}
	after := task.lifecycleSnapshot()
	if after.PauseReason != "paused_by_proxy" || after.ReconnectGeneration != newRound.ReconnectGeneration || after.ReconnectAttempt != 0 || after.ReconnectExhausted || after.ReconnectNextAt != newRound.ReconnectNextAt || after.ReconnectLastError != newRound.ReconnectLastError {
		t.Fatalf("stale probe mutated the new round: before=%+v after=%+v", newRound, after)
	}
}

func TestProxyReconnectManualSuccessDoesNotAdmitNewRound(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("proxy stale manual success", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "http://proxy.invalid"
	if err := m.ApplyProxyPause(task.ID); err != nil {
		t.Fatal(err)
	}
	s.engine.Pause(task.ID, agent.AbortPausedByProxy)
	guards := s.snapshotProxyReconnectGuards(false)
	task.updateLifecycle(func(v *taskLifecycleState) {
		v.ReconnectGeneration++
		v.ReconnectNextAt = 987654
		v.ReconnectLastError = "new round still failing"
	})
	before := task.lifecycleSnapshot()
	s.proxyReconnectSuccessWithGuards(guards, nil)
	after := task.lifecycleSnapshot()
	if after.PauseReason != "paused_by_proxy" || !s.engine.IsPaused(task.ID) {
		t.Fatalf("stale manual success admitted new round: %+v", after)
	}
	if after.ReconnectGeneration != before.ReconnectGeneration || after.ReconnectNextAt != before.ReconnectNextAt || after.ReconnectLastError != before.ReconnectLastError {
		t.Fatalf("stale manual success wiped new round state: before=%+v after=%+v", before, after)
	}
}

func TestProxyReconnectSettingsSuccessGuardsGenerationZero(t *testing.T) {
	m := proxyTestManager(t)
	task, err := m.CreateTask("proxy generation zero", "goal", nil, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _, _ = m.DeleteTask(task.ID, DeleteTaskOptions{}) }()
	s := newAdmissionTestServer(m, nil)
	m.SetTaskControlMutex(&s.concMu)
	m.globalProxy = "http://proxy.invalid"
	if err := m.ApplyProxyPause(task.ID); err != nil {
		t.Fatal(err)
	}
	s.engine.Pause(task.ID, agent.AbortPausedByProxy)
	initial := task.lifecycleSnapshot()
	if initial.ReconnectGeneration != 0 {
		t.Fatalf("fresh persisted proxy pause generation=%d, want zero", initial.ReconnectGeneration)
	}
	guards := s.snapshotProxyReconnectGuards(false)
	task.updateLifecycle(func(v *taskLifecycleState) {
		v.ReconnectGeneration = 1
		v.ReconnectNextAt = 13579
		v.ReconnectLastError = "generation one failure"
	})
	before := task.lifecycleSnapshot()
	s.proxyReconnectSuccessWithGuards(guards, nil)
	after := task.lifecycleSnapshot()
	if after.PauseReason != "paused_by_proxy" || !s.engine.IsPaused(task.ID) {
		t.Fatalf("generation-zero stale settings success admitted new round: %+v", after)
	}
	if after.ReconnectGeneration != before.ReconnectGeneration || after.ReconnectNextAt != before.ReconnectNextAt || after.ReconnectLastError != before.ReconnectLastError {
		t.Fatalf("generation-zero stale settings success wiped state: before=%+v after=%+v", before, after)
	}
}
