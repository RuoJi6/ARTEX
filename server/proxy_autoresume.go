package server

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/Autumn-27/artex/agent"
)

const (
	settingProxyReconnectMax      = "proxy_reconnect_max_attempts"
	settingProxyReconnectInterval = "proxy_reconnect_interval_seconds"
	defaultProxyReconnectMax      = 5
	defaultProxyReconnectInterval = 30

	// proxyConfirmProbeTimeout bounds automatic confirmation probes.
	proxyConfirmProbeTimeout = 5 * time.Second
	// proxyProbeResultTTL shares one confirmation probe result briefly so high-
	// concurrency upstream error bursts cannot trigger a probe storm.
	proxyProbeResultTTL = 3 * time.Second
	// proxyPauseCooldown enforces a minimum gap between proxy-triggered pauses
	// to prevent pause -> resume -> pause thrashing.
	proxyPauseCooldown = 60 * time.Second
)

// isProxyFailure is used for LLM/planner errors, where the error has no trusted
// indication that it came from the global target proxy. Keep this deliberately
// narrow: generic EOF/reset/refused errors belong to the model_error retry path.
func isProxyFailure(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	for _, part := range []string{"proxyconnect", "proxy connection", "proxy error", "proxy handshake", "socks handshake", "failed to connect to proxy", "connect to proxy"} {
		if strings.Contains(s, part) {
			return true
		}
	}
	return false
}

// isGlobalProxyDialFailure reports whether err provides structured transport
// evidence that the configured global upstream proxy itself could not be
// reached or rejected proxy authentication.
//
// Target-side failures are deliberately excluded: a SOCKS5 reply code such as
// "host unreachable" or "connection refused" is returned BY the proxy about the
// target and proves the proxy itself is alive. Plain strings in tool output or
// target-side EOF/reset errors never qualify.
func isGlobalProxyDialFailure(err error, proxyRaw string) bool {
	if err == nil {
		return false
	}
	proxyAddr, proxyHost := proxyEndpoint(proxyRaw)
	matched := false
	walkErrorTree(err, func(e error) bool {
		opErr, ok := e.(*net.OpError)
		if !ok {
			return false
		}
		switch {
		case opErr.Op == "dial":
			if sameHostPort(opErr.Addr, proxyAddr) || (opErr.Addr == nil && isProxyDNSError(opErr.Err, proxyHost)) {
				matched = true
				return true
			}
		case strings.HasPrefix(opErr.Op, "socks"):
			// x/net's SOCKS5 dialer wraps both proxy dial failures and target
			// reply codes in Op="socks connect". Only an inner dial failure to
			// the configured proxy endpoint or a SOCKS5 auth rejection is a
			// proxy-side fault.
			var inner *net.OpError
			if errors.As(opErr.Err, &inner) && inner.Op == "dial" &&
				(sameHostPort(inner.Addr, proxyAddr) || (inner.Addr == nil && isProxyDNSError(inner.Err, proxyHost))) {
				matched = true
				return true
			}
			if opErr.Err != nil {
				smsg := strings.ToLower(opErr.Err.Error())
				if strings.Contains(smsg, "no acceptable authentication methods") ||
					strings.Contains(smsg, "username/password authentication failed") {
					matched = true
					return true
				}
			}
		}
		return false
	})
	if matched {
		return true
	}
	msg := strings.ToLower(err.Error())
	// net/http emits "proxyconnect tcp:" exclusively when dialing/CONNECTing
	// through an HTTP proxy fails.
	if strings.Contains(msg, "proxyconnect") {
		return true
	}
	// HTTP 407 indicates the upstream proxy rejected our credentials.
	return strings.Contains(msg, "proxy authentication required")
}

// isSocksTargetReply reports whether err is a SOCKS5 reply code sent by the
// proxy about the destination target (e.g. host unreachable / connection
// refused / ruleset), which proves the SOCKS5 proxy itself completed handshake
// and answered.
func isSocksTargetReply(err error, proxyRaw string) bool {
	if err == nil || isGlobalProxyDialFailure(err, proxyRaw) {
		return false
	}
	found := false
	walkErrorTree(err, func(e error) bool {
		opErr, ok := e.(*net.OpError)
		if !ok || !strings.HasPrefix(opErr.Op, "socks") || opErr.Err == nil {
			return false
		}
		msg := strings.ToLower(opErr.Err.Error())
		for _, reply := range []string{
			"connection not allowed by ruleset",
			"network unreachable",
			"host unreachable",
			"connection refused",
			"ttl expired",
		} {
			if strings.Contains(msg, reply) {
				found = true
				return true
			}
		}
		return false
	})
	return found
}

func walkErrorTree(err error, visit func(error) bool) bool {
	if err == nil {
		return false
	}
	if visit(err) {
		return true
	}
	if u, ok := err.(interface{ Unwrap() error }); ok {
		return walkErrorTree(u.Unwrap(), visit)
	}
	if u, ok := err.(interface{ Unwrap() []error }); ok {
		for _, child := range u.Unwrap() {
			if walkErrorTree(child, visit) {
				return true
			}
		}
	}
	return false
}

func proxyEndpoint(raw string) (hostPort, host string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", ""
	}
	host = u.Hostname()
	if h, p, err := net.SplitHostPort(u.Host); err == nil && p != "" {
		return net.JoinHostPort(h, p), host
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		return net.JoinHostPort(host, "80"), host
	case "https":
		return net.JoinHostPort(host, "443"), host
	case "socks5", "socks5h":
		return net.JoinHostPort(host, "1080"), host
	default:
		return u.Host, host
	}
}

func sameHostPort(addr net.Addr, hostPort string) bool {
	if addr == nil || hostPort == "" {
		return false
	}
	return strings.EqualFold(addr.String(), hostPort)
}

func isProxyDNSError(err error, proxyHost string) bool {
	if err == nil || proxyHost == "" {
		return false
	}
	var dnsErr *net.DNSError
	return errors.As(err, &dnsErr) && strings.EqualFold(strings.TrimSuffix(dnsErr.Name, "."), strings.TrimSuffix(proxyHost, "."))
}

type proxyReconnectSupervisor struct {
	mu   sync.Mutex
	wake chan struct{}
}

type proxyReconnectGuard struct {
	generation   uint64
	attempt      int
	checkAttempt bool
}

func (s *Server) snapshotProxyReconnectGuards(checkAttempt bool) map[string]proxyReconnectGuard {
	return s.snapshotProxyReconnectGuardsWithExhausted(checkAttempt, false)
}

func (s *Server) snapshotProxyReconnectGuardsWithExhausted(checkAttempt, includeExhausted bool) map[string]proxyReconnectGuard {
	guards := make(map[string]proxyReconnectGuard)
	if s == nil || s.m == nil {
		return guards
	}
	for _, t := range s.m.List() {
		st := t.lifecycleSnapshot()
		if st.PauseReason != "paused_by_proxy" {
			continue
		}
		if st.ReconnectExhausted && !includeExhausted {
			continue
		}
		guards[t.ID] = proxyReconnectGuard{
			generation:   st.ReconnectGeneration,
			attempt:      st.ReconnectAttempt,
			checkAttempt: checkAttempt,
		}
	}
	return guards
}

func proxyReconnectGuardMatches(st taskLifecycleState, guard proxyReconnectGuard) bool {
	return st.PauseReason == "paused_by_proxy" && st.ReconnectGeneration == guard.generation &&
		(!guard.checkAttempt || st.ReconnectAttempt == guard.attempt)
}

func (s *Server) ensureProxySupervisor() {
	s.proxyReconnect.mu.Lock()
	if s.proxyReconnect.wake == nil {
		s.proxyReconnect.wake = make(chan struct{}, 1)
		go s.runProxyReconnect(s.ctx)
	}
	s.proxyReconnect.mu.Unlock()
}

func (s *Server) signalProxySupervisor() {
	s.ensureProxySupervisor()
	select {
	case s.proxyReconnect.wake <- struct{}{}:
	default:
	}
}

func (s *Server) proxyReconnectConfig() (int, time.Duration) {
	max := defaultProxyReconnectMax
	interval := defaultProxyReconnectInterval
	if s == nil || s.m == nil || s.m.pg == nil {
		return max, time.Duration(interval) * time.Second
	}
	if v, ok, _ := s.m.pg.GetSetting(settingProxyReconnectMax); ok {
		if n, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &max); err != nil || n != 1 || max <= 0 {
			max = defaultProxyReconnectMax
		}
	}
	if v, ok, _ := s.m.pg.GetSetting(settingProxyReconnectInterval); ok {
		if n, err := fmt.Sscanf(strings.TrimSpace(v), "%d", &interval); err != nil || n != 1 || interval <= 0 {
			interval = defaultProxyReconnectInterval
		}
	}
	return max, time.Duration(interval) * time.Second
}

func (s *Server) runProxyProbe(ctx context.Context, proxyRaw, caPEMPath string, probes []string, timeout time.Duration) egressProbeResult {
	if ctx == nil {
		ctx = serverContext(s)
	}
	if s != nil && s.proxyProbe != nil {
		return s.proxyProbe(ctx, proxyRaw, caPEMPath, probes, timeout)
	}
	return probeEgress(ctx, proxyRaw, caPEMPath, probes, timeout)
}

// confirmProxyUnavailable probes the configured global proxy with singleflight
// coalescing and short-TTL result sharing so concurrent upstream errors cannot
// launch a probe storm. All probes run through s.runProxyProbe(serverContext(s), ...).
func (s *Server) confirmProxyUnavailable(proxyRaw string) egressProbeResult {
	if s == nil || s.m == nil {
		return egressProbeResult{OK: true}
	}
	ctx := serverContext(s)
	for {
		s.proxyGateMu.Lock()
		if ch := s.proxyGateWait; ch != nil {
			inFlightFor := s.proxyGateFor
			s.proxyGateMu.Unlock()
			<-ch
			s.proxyGateMu.Lock()
			if inFlightFor == proxyRaw && s.proxyGateFor == proxyRaw && !s.proxyGateAt.IsZero() {
				res := s.proxyGateResult
				s.proxyGateMu.Unlock()
				return res
			}
			s.proxyGateMu.Unlock()
			if s.proxyProbe == nil && ctx.Err() != nil {
				return egressProbeResult{OK: true, Error: ctx.Err().Error()}
			}
			continue
		}
		if s.proxyGateFor == proxyRaw && !s.proxyGateAt.IsZero() && time.Since(s.proxyGateAt) < proxyProbeResultTTL {
			res := s.proxyGateResult
			s.proxyGateMu.Unlock()
			return res
		}
		ch := make(chan struct{})
		s.proxyGateWait = ch
		s.proxyGateFor = proxyRaw
		s.proxyGateMu.Unlock()

		var res egressProbeResult
		func() {
			defer func() {
				if r := recover(); r != nil {
					// A probe panic must never pause running tasks.
					res = egressProbeResult{OK: true, Error: fmt.Sprint("probe panic: ", r)}
				}
				// On real server shutdown (no test mock), never treat context
				// cancellation as a dead proxy or cache it.
				canceledShutdown := s.proxyProbe == nil && ctx.Err() != nil
				if canceledShutdown {
					res = egressProbeResult{OK: true, Error: ctx.Err().Error()}
				} else if !res.OK && strings.TrimSpace(s.m.EgressProbeURL()) == "" && res.proxyAlive {
					// When using the built-in public echo endpoints (no custom
					// egress_probe_url), a proxy that completed handshake and
					// answered (e.g. intranet SOCKS5 target-unreachable reply or
					// HTTPS echo-site 429/503/HTML) is alive and must not pause tasks.
					res.OK = true
				}
				s.proxyGateMu.Lock()
				if canceledShutdown {
					s.proxyGateAt = time.Time{}
				} else {
					s.proxyGateResult = res
					s.proxyGateFor = proxyRaw
					s.proxyGateAt = time.Now()
				}
				s.proxyGateWait = nil
				close(ch)
				s.proxyGateMu.Unlock()
			}()
			res = s.runProxyProbe(ctx, proxyRaw, "", s.m.egressProbes(), proxyConfirmProbeTimeout)
		}()
		return res
	}
}

// allowProxyPause applies a global cooldown so one outage cannot trigger
// repeated pause -> resume -> pause loops.
func (s *Server) allowProxyPause() bool {
	if s == nil {
		return false
	}
	s.proxyPauseMu.Lock()
	defer s.proxyPauseMu.Unlock()
	now := time.Now()
	if !s.proxyPauseLastAt.IsZero() && now.Sub(s.proxyPauseLastAt) < proxyPauseCooldown {
		return false
	}
	s.proxyPauseLastAt = now
	return true
}

func (s *Server) handleProxyFailure(taskID string, cause error) {
	proxyRaw := strings.TrimSpace(s.m.GlobalProxy())
	if proxyRaw == "" || !s.taskUsesGlobalProxy(taskID) {
		return
	}
	if !isProxyFailure(cause) && !isGlobalProxyDialFailure(cause, proxyRaw) {
		return
	}
	res := s.confirmProxyUnavailable(proxyRaw)
	if res.OK {
		return
	}
	if s.handleProxyPoolFailureConfirmed(proxyRaw, res) {
		return
	}
	if !s.allowProxyPause() {
		log.Printf("[proxy] pause suppressed by cooldown")
		return
	}
	s.pauseProxyTask(taskID, cause)
}

func (s *Server) pauseProxyTask(taskID string, cause error) {
	if strings.TrimSpace(s.m.GlobalProxy()) == "" || !s.taskUsesGlobalProxy(taskID) {
		return
	}
	max, interval := s.proxyReconnectConfig()
	now := time.Now().Add(interval).Unix()
	lastError := truncateProxyError(cause)
	transitioned, err := s.m.ApplyProxyPauseWithCallback(taskID, func() {
		if s.engine != nil {
			s.engine.Pause(taskID, agent.AbortPausedByProxy)
		}
		if t, ok := s.m.Task(taskID); ok {
			t.updateLifecycle(func(st *taskLifecycleState) {
				// A successful admission clears the prior round's counters. This
				// transition starts a fresh round, so make that reset atomic with
				// the persisted proxy pause and install a new generation.
				st.ReconnectGeneration++
				st.ReconnectAttempt = 0
				st.ReconnectMax = max
				st.ReconnectNextAt = now
				st.ReconnectExhausted = false
				st.ReconnectLastError = lastError
			})
		}
	})
	if err != nil {
		log.Printf("[proxy] pause task %s: %v", taskID, err)
		return
	}
	if !transitioned {
		// A no-op means the task was already paused (possibly by a user,
		// schedule, or an exhausted proxy attempt). Preserve its reason and
		// reconnect state exactly as-is.
		return
	}
	// A global proxy pause stops planner/worker execution but intentionally
	// leaves the Main Agent chat alive so the operator's conversation is not
	// abruptly killed on transient egress outages.
	s.ensureProxySupervisor()
	s.signalProxySupervisor()
}

// eligibleGlobalProxyTasks returns running, non-terminal, non-deleting tasks
// whose effective proxy route inherits the global proxy (or global proxy pool).
func (s *Server) eligibleGlobalProxyTasks() []*Task {
	if s == nil || s.m == nil {
		return nil
	}
	var eligible []*Task
	for _, t := range s.m.List() {
		st := t.lifecycleSnapshot()
		if isTerminalStatus(st.Status) || st.Paused || (s.engine != nil && s.engine.IsDeleting(t.ID)) {
			continue
		}
		if !s.taskUsesGlobalProxy(t.ID) {
			continue
		}
		eligible = append(eligible, t)
	}
	return eligible
}

func (s *Server) handleProxyTrafficFailure(cause error) {
	proxyRaw := strings.TrimSpace(s.m.GlobalProxy())
	if proxyRaw == "" || !isGlobalProxyDialFailure(cause, proxyRaw) {
		return
	}
	// Confirm the saved global proxy itself before pausing, using the unified
	// singleflight + context-aware probe entry point.
	res := s.confirmProxyUnavailable(proxyRaw)
	if res.OK {
		return
	}
	if s.handleProxyPoolFailureConfirmed(proxyRaw, res) {
		return
	}
	eligible := s.eligibleGlobalProxyTasks()
	if len(eligible) == 0 {
		return
	}
	if !s.allowProxyPause() {
		log.Printf("[proxy] pause suppressed by cooldown")
		return
	}
	for _, t := range eligible {
		s.pauseProxyTask(t.ID, cause)
	}
}

func (s *Server) handleProxyToolFailure(ctx context.Context, cause error) {
	proxyRaw := strings.TrimSpace(s.m.GlobalProxy())
	if proxyRaw == "" || !isGlobalProxyDialFailure(cause, proxyRaw) {
		return
	}
	info := agent.RunInfoFrom(ctx)
	if info.TaskID <= 0 {
		return
	}
	taskID := fmt.Sprint(info.TaskID)
	if !s.taskUsesGlobalProxy(taskID) {
		return
	}
	res := s.confirmProxyUnavailable(proxyRaw)
	if res.OK {
		return
	}
	if s.handleProxyPoolFailureConfirmed(proxyRaw, res) {
		return
	}
	if !s.allowProxyPause() {
		log.Printf("[proxy] pause suppressed by cooldown")
		return
	}
	s.pauseProxyTask(taskID, cause)
}

func truncateProxyError(err error) string {
	if err == nil {
		return ""
	}
	s := maskSecrets(err.Error())
	if len(s) > 240 {
		return s[:240] + "…"
	}
	return s
}

func (s *Server) runProxyReconnect(ctx context.Context) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.proxyReconnectTick()
		case <-s.proxyReconnect.wake:
			s.proxyReconnectTick()
		}
	}
}

func (s *Server) proxyReconnectTick() {
	if strings.TrimSpace(s.m.GlobalProxy()) == "" {
		// Clearing the runtime route is a successful direct transition. Reuse the
		// generation gate so only eligible, non-exhausted proxy pauses resume.
		s.proxyReconnectSuccess()
		return
	}
	if s.m.proxyPool != nil && len(s.m.proxyPoolEntries()) > 0 {
		// A pool tick may confirm the active route or switch to another available
		// member. If it cannot confirm either, retain the original #106 per-task
		// attempt/backoff/exhaustion loop (especially for a one-member legacy
		// pool).
		outcome := s.proxyPoolTick()
		if outcome.confirmed || outcome.switched {
			return
		}
	}
	now := time.Now().Unix()
	max, interval := s.proxyReconnectConfig()
	for _, t := range s.m.List() {
		st := t.lifecycleSnapshot()
		if isTerminalStatus(st.Status) {
			t.updateLifecycle(func(v *taskLifecycleState) {
				if v.PauseReason == "paused_by_proxy" {
					v.PauseReason = ""
				}
				v.ReconnectAttempt, v.ReconnectMax, v.ReconnectNextAt = 0, 0, 0
				v.ReconnectExhausted, v.ReconnectLastError = false, ""
			})
			continue
		}
		if st.PauseReason != "paused_by_proxy" || st.ReconnectExhausted || (st.ReconnectNextAt > 0 && st.ReconnectNextAt > now) {
			continue
		}
		attempt := st.ReconnectAttempt + 1
		round := st.ReconnectGeneration
		claimed := false
		t.updateLifecycle(func(v *taskLifecycleState) {
			if v.PauseReason != "paused_by_proxy" || v.ReconnectGeneration != round || v.ReconnectAttempt != st.ReconnectAttempt {
				return
			}
			v.ReconnectAttempt = attempt
			v.ReconnectMax = max
			v.ReconnectNextAt = 0
			claimed = true
		})
		if !claimed {
			continue
		}
		res := s.runProxyProbe(serverContext(s), s.m.GlobalProxy(), "", s.m.egressProbes(), 10*time.Second)
		if res.OK {
			s.proxyReconnectSuccessWithGuards(map[string]proxyReconnectGuard{
				t.ID: {generation: round, attempt: attempt, checkAttempt: true},
			}, nil)
			return
		}
		err := res.Error
		exhausted := attempt >= max
		next := time.Now().Add(interval).Unix()
		t.updateLifecycle(func(v *taskLifecycleState) {
			if v.PauseReason != "paused_by_proxy" || v.ReconnectGeneration != round || v.ReconnectAttempt != attempt {
				return
			}
			v.ReconnectNextAt = next
			v.ReconnectExhausted = exhausted
			v.ReconnectLastError = err
		})
		log.Printf("[proxy] reconnect attempt %d/%d failed: %s", attempt, max, err)
	}
}

func (s *Server) proxyReconnectSuccess() {
	s.proxyReconnectSuccessWithGuards(s.snapshotProxyReconnectGuards(false), nil)
}

func (s *Server) proxyReconnectSuccessFor(taskID string, generation uint64, attempt int) {
	s.proxyReconnectSuccessWithGuards(map[string]proxyReconnectGuard{
		taskID: {generation: generation, attempt: attempt, checkAttempt: true},
	}, nil)
}

// proxyReconnectSuccessWithHook is kept small and private so tests can
// deterministically place a competing pause immediately after admission has
// released concMu. Production callers use proxyReconnectSuccess without a
// hook.
func (s *Server) proxyReconnectSuccessWithHook(afterAdmission func()) {
	s.proxyReconnectSuccessWithGuards(s.snapshotProxyReconnectGuards(false), afterAdmission)
}

func (s *Server) proxyReconnectSuccessWithGuard(expectedID string, expectedGeneration uint64, expectedAttempt int, afterAdmission func()) {
	guards := s.snapshotProxyReconnectGuards(false)
	if expectedID != "" {
		guards = map[string]proxyReconnectGuard{
			expectedID: {generation: expectedGeneration, attempt: expectedAttempt, checkAttempt: true},
		}
	}
	s.proxyReconnectSuccessWithGuards(guards, afterAdmission)
}

func (s *Server) proxyReconnectSuccessWithGuards(guards map[string]proxyReconnectGuard, afterAdmission func()) {
	max, interval := s.proxyReconnectConfig()
	s.scheduleMu.Lock()
	defer s.scheduleMu.Unlock()
	for _, t := range s.m.List() {
		guard, ok := guards[t.ID]
		if !ok {
			continue
		}
		if !proxyReconnectGuardMatches(t.lifecycleSnapshot(), guard) {
			continue
		}
		if s.m.pg != nil {
			inside, scheduleErr := s.proxyResumeInsideSchedule(t.ID, time.Now())
			if scheduleErr != nil {
				log.Printf("[proxy] schedule gate for task %s: %v", t.ID, scheduleErr)
				continue
			}
			if !inside {
				if err := s.m.ConvertProxyPauseToSchedule(t.ID); err != nil {
					log.Printf("[proxy] schedule pause task %s: %v", t.ID, err)
				}
				continue
			}
		}
		var err error
		if s.engine != nil {
			_, err = s.admitTaskWhenScheduledWithGenerationChecked(t, "resume", true, false, "paused_by_proxy", true, guard.generation, true)
			if afterAdmission != nil {
				afterAdmission()
			}
		} else {
			err = s.m.ClearPauseReason(t.ID)
		}
		if err != nil {
			// Admission re-checks the persisted reason under concMu. A user pause,
			// terminal transition, delete, or archive therefore cannot be revived;
			// only keep probing if the proxy pause is still eligible.
			st := t.lifecycleSnapshot()
			if proxyReconnectGuardMatches(st, guard) && !isTerminalStatus(st.Status) {
				t.updateLifecycle(func(v *taskLifecycleState) {
					v.ReconnectMax = max
					v.ReconnectNextAt = time.Now().Add(interval).Unix()
				})
			}
			log.Printf("[proxy] resume task %s: %v", t.ID, err)
			continue
		}
		// The non-queued path's startAdmittedTask already resumes the Engine
		// while concMu is held. Do not Resume again after releasing the lock:
		// a concurrent user/orchestrator pause could have installed a newer
		// barrier in the meantime.
		t.updateLifecycle(func(v *taskLifecycleState) {
			if !proxyReconnectGuardMatches(*v, guard) {
				return
			}
			v.ReconnectAttempt = 0
			v.ReconnectMax = 0
			v.ReconnectNextAt = 0
			v.ReconnectExhausted = false
			v.ReconnectLastError = ""
		})
	}
}

func (s *Server) testTaskProxy(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	t, ok := s.m.Task(id)
	if !ok {
		writeErr(w, 404, "task not found")
		return
	}
	proxy := strings.TrimSpace(s.m.GlobalProxy())
	guards := s.snapshotProxyReconnectGuardsWithExhausted(false, true)
	if proxy == "" {
		writeJSON(w, 200, map[string]any{"ok": true, "direct": true})
		s.proxyReconnectSuccessWithGuards(guards, nil)
		return
	}
	res := s.runProxyProbe(r.Context(), proxy, "", s.m.egressProbes(), 10*time.Second)
	if res.OK {
		s.proxyReconnectSuccessWithGuards(guards, nil)
	}
	if !res.OK && res.Error == "" {
		res.Error = "代理探测失败"
	}
	writeJSON(w, 200, map[string]any{"ok": res.OK, "error": res.Error, "task_id": t.ID})
}

func (s *Server) setProxyReconnectSettings(max, interval *int) error {
	if max != nil {
		if *max < 1 || *max > 1000 {
			return errors.New("proxy reconnect max must be 1..1000")
		}
		if err := s.m.pg.SetSetting(settingProxyReconnectMax, fmt.Sprint(*max)); err != nil {
			return err
		}
	}
	if interval != nil {
		if *interval < 1 || *interval > 86400 {
			return errors.New("proxy reconnect interval must be 1..86400 seconds")
		}
		if err := s.m.pg.SetSetting(settingProxyReconnectInterval, fmt.Sprint(*interval)); err != nil {
			return err
		}
	}
	return nil
}
