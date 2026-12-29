package service

import (
	"context"
	"errors"
	"fmt"
	"github.com/a2a-think-tank/backend/internal/domain"
	"github.com/a2a-think-tank/backend/internal/harness"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// RecordRunHTTPStatus feeds live HTTP telemetry (e.g., from specialist shell/tool output) into an active run's 5xx circuit breaker.
func (g *QAGovernanceService) RecordRunHTTPStatus(runID string, statusCode int, source string) {
	if g == nil || strings.TrimSpace(runID) == "" {
		return
	}
	g.mu.Lock()
	active := g.activeRuns[runID]
	g.mu.Unlock()
	if active != nil {
		active.RecordHTTPStatus(statusCode, source)
	}
}

// AbortRun manually trips the circuit breaker for an active QA run, broadcasting A2A Task Cancel to all running specialists.
func (g *QAGovernanceService) AbortRun(ctx context.Context, runID string, reason string) (*domain.CircuitBreakerState, error) {
	if g == nil {
		return nil, domain.NewInternalError(errors.New("QA governance service not initialized"))
	}
	g.mu.Lock()
	active := g.activeRuns[runID]
	g.mu.Unlock()
	if active == nil {
		return nil, domain.NewNotFoundError("未找到运行中的 QA 任务 %s（可能已完成或已中止）", runID)
	}
	if strings.TrimSpace(reason) == "" {
		reason = "用户手动触发紧急熔断（A2A Task Cancel）"
	}
	st := active.Trip(reason)
	return &st, nil
}

type activeSubTask struct {
	agent      *domain.Agent
	authHeader string
	a2aTaskID  string
	cancel     context.CancelFunc
}

type activeQARun struct {
	runID          string
	conversationID string
	messageID      string
	callerAgentID  string
	taskRunID      string
	cfg            domain.CircuitBreakerConfig
	scope          domain.ScopePolicy
	client         domain.A2AClient
	runCtx         context.Context
	runCancel      context.CancelFunc
	onTrip         func(state domain.CircuitBreakerState)

	mu         sync.Mutex
	state      domain.CircuitBreakerState
	activeSubs map[string]*activeSubTask
}

func newActiveQARun(
	parentCtx context.Context,
	req harness.StagedQAPlanRequest,
	runID string,
	cfg domain.CircuitBreakerConfig,
	scope domain.ScopePolicy,
	client domain.A2AClient,
	onTrip func(state domain.CircuitBreakerState),
) *activeQARun {
	runCtx, runCancel := context.WithCancel(parentCtx)
	return &activeQARun{
		runID:          runID,
		conversationID: req.ConversationID,
		messageID:      req.MessageID,
		callerAgentID:  req.CallerAgentID,
		taskRunID:      req.TaskRunID,
		cfg:            cfg,
		scope:          scope,
		client:         client,
		runCtx:         runCtx,
		runCancel:      runCancel,
		onTrip:         onTrip,
		state: domain.CircuitBreakerState{
			Enabled:     cfg.Enabled,
			Max5xxRate:  cfg.Max5xxRate,
			Max5xxCount: cfg.Max5xxCount,
		},
		activeSubs: make(map[string]*activeSubTask),
	}
}

func (a *activeQARun) RegisterSubTask(key string, agent *domain.Agent, authHeader string, cancel context.CancelFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.activeSubs[key] = &activeSubTask{
		agent:      agent,
		authHeader: authHeader,
		cancel:     cancel,
	}
	if a.state.Tripped && cancel != nil {
		cancel()
	}
}

func (a *activeQARun) SetSubTaskID(key, taskID string) {
	if taskID == "" {
		return
	}
	a.mu.Lock()
	sub := a.activeSubs[key]
	tripped := a.state.Tripped
	var agent *domain.Agent
	var authHeader string
	if sub != nil {
		sub.a2aTaskID = taskID
		agent = sub.agent
		authHeader = sub.authHeader
	}
	a.mu.Unlock()

	if tripped && agent != nil && a.client != nil {
		go func() {
			bgCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_ = a.client.CancelTask(bgCtx, agent, authHeader, taskID)
		}()
	}
}

func (a *activeQARun) UnregisterSubTask(key string) {
	a.mu.Lock()
	delete(a.activeSubs, key)
	a.mu.Unlock()
}

func (a *activeQARun) IsTripped() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state.Tripped
}

func (a *activeQARun) Snapshot() domain.CircuitBreakerState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.state
}

func (a *activeQARun) RecordHTTPStatus(statusCode int, source string) bool {
	a.mu.Lock()
	a.state.ObservedTotal++
	if statusCode >= 500 || statusCode == 0 {
		a.state.Observed5xx++
	}
	if a.state.ObservedTotal > 0 {
		a.state.Observed5xxRate = float64(a.state.Observed5xx) / float64(a.state.ObservedTotal)
	}
	if !a.cfg.Enabled || a.state.Tripped {
		tripped := a.state.Tripped
		a.mu.Unlock()
		return tripped
	}

	var tripReason string
	if a.state.Observed5xx >= a.cfg.Max5xxCount {
		tripReason = fmt.Sprintf(
			"被测目标 5xx 异常次数达到熔断硬上限 (%d/%d，错误率 %.1f%%，触发源: %s)，已触发全局紧急熔断并向所有专家发送 A2A Task Cancel",
			a.state.Observed5xx, a.cfg.Max5xxCount, a.state.Observed5xxRate*100, source,
		)
	} else if a.state.ObservedTotal >= a.cfg.MinSamples && a.state.Observed5xxRate > a.cfg.Max5xxRate {
		tripReason = fmt.Sprintf(
			"被测目标 5xx 错误率 %.1f%% 超过熔断阈值 %.1f%%（样本 %d/%d，触发源: %s），已触发全局紧急熔断并向所有专家发送 A2A Task Cancel",
			a.state.Observed5xxRate*100, a.cfg.Max5xxRate*100, a.state.Observed5xx, a.state.ObservedTotal, source,
		)
	}
	a.mu.Unlock()

	if tripReason != "" {
		a.Trip(tripReason)
		return true
	}
	return false
}

func (a *activeQARun) Trip(reason string) domain.CircuitBreakerState {
	a.mu.Lock()
	if a.state.Tripped {
		snap := a.state
		a.mu.Unlock()
		return snap
	}
	now := time.Now()
	a.state.Tripped = true
	a.state.TrippedAt = &now
	a.state.Reason = reason

	subs := make([]*activeSubTask, 0, len(a.activeSubs))
	for _, s := range a.activeSubs {
		cp := *s
		subs = append(subs, &cp)
	}
	a.mu.Unlock()

	// Immediately broadcast A2A tasks/cancel to every running specialist task AND cancel their contexts.
	var canceledCount int32
	var wg sync.WaitGroup
	for _, sub := range subs {
		wg.Add(1)
		go func(s *activeSubTask) {
			defer wg.Done()
			if s.a2aTaskID != "" && s.agent != nil && a.client != nil {
				cancelCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
				_ = a.client.CancelTask(cancelCtx, s.agent, s.authHeader, s.a2aTaskID)
				cancel()
			}
			if s.cancel != nil {
				s.cancel()
			}
			atomic.AddInt32(&canceledCount, 1)
		}(sub)
	}
	wg.Wait()

	// Cancel overall run context so no subsequent stages or health probes proceed.
	a.runCancel()

	a.mu.Lock()
	a.state.CanceledTasksCount = int(canceledCount)
	snap := a.state
	a.mu.Unlock()

	if a.onTrip != nil {
		a.onTrip(snap)
	}
	return snap
}

func (a *activeQARun) StartHealthProbe(probeURL string) {
	if !a.cfg.Enabled || strings.TrimSpace(probeURL) == "" {
		return
	}
	u, err := url.Parse(strings.TrimSpace(probeURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return
	}
	// Every probe connection and redirect hop is checked against the run's Scope policy:
	// string-level URL validation first, then the actually resolved IP via CheckResolvedIP.
	scope := a.scope
	transport := http.DefaultTransport.(*http.Transport).Clone()
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, port, splitErr := net.SplitHostPort(addr)
		if splitErr != nil {
			return nil, splitErr
		}
		ips, lookupErr := net.DefaultResolver.LookupIPAddr(ctx, host)
		if lookupErr != nil {
			return nil, lookupErr
		}
		var lastErr error
		for _, ip := range ips {
			if scope.EnforceScope {
				if ipErr := scope.CheckResolvedIP(ip.IP); ipErr != nil {
					lastErr = ipErr
					continue
				}
			}
			conn, dialErr := dialer.DialContext(ctx, network, net.JoinHostPort(ip.IP.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			lastErr = dialErr
		}
		if lastErr != nil {
			return nil, lastErr
		}
		return nil, fmt.Errorf("健康探测无法解析目标主机 %q", host)
	}
	probeClient := &http.Client{
		Timeout:   time.Duration(a.cfg.ProbeTimeoutSec) * time.Second,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects during health probe")
			}
			if scope.EnforceScope {
				if err := scope.ValidateURLWithDNS(req.Context(), req.URL.String()); err != nil {
					return err
				}
			}
			return nil
		},
	}

	probeOnce := func() {
		if a.runCtx.Err() != nil || a.IsTripped() {
			return
		}
		req, reqErr := http.NewRequestWithContext(a.runCtx, http.MethodGet, probeURL, nil)
		if reqErr != nil {
			return
		}
		resp, doErr := probeClient.Do(req)
		if doErr != nil {
			if a.runCtx.Err() != nil {
				return
			}
			a.RecordHTTPStatus(http.StatusServiceUnavailable, "health_probe_unreachable")
			return
		}
		_ = resp.Body.Close()
		a.RecordHTTPStatus(resp.StatusCode, "health_probe")
	}

	go func() {
		interval := time.Duration(a.cfg.ProbeIntervalSec) * time.Second
		if interval < time.Second {
			interval = time.Second
		}
		// Run a quick early check after 200ms so already-failing targets are detected promptly.
		initTimer := time.NewTimer(200 * time.Millisecond)
		defer initTimer.Stop()
		select {
		case <-a.runCtx.Done():
			return
		case <-initTimer.C:
			probeOnce()
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-a.runCtx.Done():
				return
			case <-ticker.C:
				probeOnce()
			}
		}
	}()
}
