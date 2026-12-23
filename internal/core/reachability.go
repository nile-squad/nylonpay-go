package core

import (
	"context"
	"regexp"
	"sync"
	"time"

	"github.com/nile-squad/nylonpay-go/types"
)

// hostOfflinePattern matches Go net stack errors that prove the request never
// left this machine (DNS failure or no route). Connection refused and mid-flight
// breaks are deliberately excluded: those read as SERVICES_DOWN per the spec.
var hostOfflinePattern = regexp.MustCompile(`(?i)no such host|temporary failure in name resolution|name or service not known|nodename nor servname|network is unreachable|network is down|host is unreachable|no route to host|getaddrinfo|lookup .+:`)

// ClassifyHTTPStatus returns UnreachableNylonDown for gateway-down HTTP status
// codes (502/503/504), and empty string for all other statuses.
func ClassifyHTTPStatus(statusCode int) types.UnreachableReason {
	if gatewayDownStatuses[statusCode] {
		return types.UnreachableNylonDown
	}
	return ""
}

// ClassifyUnreachable maps a transport error to NETWORK (host offline) or
// SERVICES_DOWN (Nylon Pay did not complete the request).
func ClassifyUnreachable(err error) types.UnreachableReason {
	if err != nil && hostOfflinePattern.MatchString(err.Error()) {
		return types.UnreachableHostOffline
	}
	return types.UnreachableNylonDown
}

// UnreachableSDKError builds a retryable NETWORK or SERVICES_DOWN SDKError.
func UnreachableSDKError(reason types.UnreachableReason) *SDKError {
	if reason == types.UnreachableHostOffline {
		return types.NewSDKError(types.ReasonNetwork, string(reason), true)
	}
	return types.NewSDKError(types.ReasonServicesDown, string(reason), true)
}

// ReachabilityProbe performs a dedicated unsigned reachability check.
// Returning "" means Nylon answered; returning a non-empty reason means down.
type ReachabilityProbe func(ctx context.Context) types.UnreachableReason

// ReachabilityTracker remembers the last successful round-trip and last check
// time so the transport does not probe on every call (Spec 2.4.0, Invariant 35).
type ReachabilityTracker struct {
	mu sync.Mutex

	probe        ReachabilityProbe
	now          func() time.Time
	successFresh time.Duration
	downRecheck  time.Duration

	hasSuccess  bool
	lastSuccess time.Time
	hasCheck    bool
	lastCheck   time.Time
	lastFailed  bool
	lastReason  types.UnreachableReason
}

// ReachabilityOptions configures a ReachabilityTracker.
type ReachabilityOptions struct {
	Probe        ReachabilityProbe
	Now          func() time.Time
	SuccessFresh time.Duration
	DownRecheck  time.Duration
}

// NewReachabilityTracker creates a thread-safe per-transport reachability tracker.
func NewReachabilityTracker(opts ReachabilityOptions) *ReachabilityTracker {
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	successFresh := opts.SuccessFresh
	if successFresh <= 0 {
		successFresh = ReachabilitySuccessFresh
	}
	downRecheck := opts.DownRecheck
	if downRecheck <= 0 {
		downRecheck = ReachabilityDownRecheck
	}
	return &ReachabilityTracker{
		probe:        opts.Probe,
		now:          nowFn,
		successFresh: successFresh,
		downRecheck:  downRecheck,
	}
}

// BeforeSend decides whether to allow a signed request, return a cached
// unreachable error inside the 15s pause, or run a reachability probe first.
func (r *ReachabilityTracker) BeforeSend(ctx context.Context) *SDKError {
	r.mu.Lock()
	t := r.now()

	// Memory older than 5 minutes is stale: check again, never return
	// unreachable from hours-old memory.
	if r.hasCheck && t.Sub(r.lastCheck) >= r.successFresh {
		r.mu.Unlock()
		return r.runCheck(ctx)
	}

	// Recent success within 5 minutes: skip check and send immediately.
	if !r.lastFailed && r.hasSuccess && t.Sub(r.lastSuccess) < r.successFresh {
		r.mu.Unlock()
		return nil
	}

	// Previous operation failed as unreachable: respect 15s re-check pause so
	// poll loops do not hammer the server; otherwise probe before sending.
	if r.lastFailed {
		if r.hasCheck && t.Sub(r.lastCheck) < r.downRecheck {
			reason := r.lastReason
			if reason == "" {
				reason = types.UnreachableNylonDown
			}
			r.mu.Unlock()
			return UnreachableSDKError(reason)
		}
		r.mu.Unlock()
		return r.runCheck(ctx)
	}

	// Cold start (no recent success): the signed request itself is the check.
	if !r.hasSuccess {
		r.mu.Unlock()
		return nil
	}

	r.mu.Unlock()
	return r.runCheck(ctx)
}

func (r *ReachabilityTracker) runCheck(ctx context.Context) *SDKError {
	r.mu.Lock()
	r.lastCheck = r.now()
	r.hasCheck = true
	probe := r.probe
	r.mu.Unlock()

	if probe == nil {
		return nil
	}

	reason := probe(ctx)
	if reason == "" {
		r.NoteUp()
		return nil
	}

	r.mu.Lock()
	r.lastFailed = true
	r.lastReason = reason
	r.lastCheck = r.now()
	r.hasCheck = true
	r.mu.Unlock()

	return UnreachableSDKError(reason)
}

// NoteUp records a successful HTTP answer from Nylon Pay.
func (r *ReachabilityTracker) NoteUp() {
	r.mu.Lock()
	defer r.mu.Unlock()
	t := r.now()
	r.lastSuccess = t
	r.hasSuccess = true
	r.lastCheck = t
	r.hasCheck = true
	r.lastFailed = false
	r.lastReason = ""
}

// NoteDown records an unreachable failure after retries are exhausted.
func (r *ReachabilityTracker) NoteDown(reason types.UnreachableReason) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lastFailed = true
	r.lastReason = reason
	r.lastCheck = r.now()
	r.hasCheck = true
}
