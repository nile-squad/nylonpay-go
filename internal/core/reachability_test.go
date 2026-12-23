package core

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nile-squad/nylonpay-go/types"
)

func TestClassifyUnreachable_DNSIsNetworkRefusedIsServicesDown(t *testing.T) {
	dnsErr := errors.New(`Post "https://api.nylonpay.com/api/services": dial tcp: lookup api.nylonpay.com: no such host`)
	if got := ClassifyUnreachable(dnsErr); got != types.UnreachableHostOffline {
		t.Errorf("DNS error = %q, want %q", got, types.UnreachableHostOffline)
	}

	noRouteErr := errors.New("dial tcp 10.0.0.1:443: connect: network is unreachable")
	if got := ClassifyUnreachable(noRouteErr); got != types.UnreachableHostOffline {
		t.Errorf("no-route error = %q, want %q", got, types.UnreachableHostOffline)
	}

	refusedErr := errors.New("dial tcp 127.0.0.1:1: connect: connection refused")
	if got := ClassifyUnreachable(refusedErr); got != types.UnreachableNylonDown {
		t.Errorf("connection refused = %q, want %q", got, types.UnreachableNylonDown)
	}

	resetErr := errors.New("read tcp: connection reset by peer")
	if got := ClassifyUnreachable(resetErr); got != types.UnreachableNylonDown {
		t.Errorf("connection reset = %q, want %q", got, types.UnreachableNylonDown)
	}
}

func TestReachabilityTracker_ColdStartSkipsProbe(t *testing.T) {
	probes := 0
	tracker := NewReachabilityTracker(ReachabilityOptions{
		Probe: func(context.Context) types.UnreachableReason {
			probes++
			return ""
		},
	})

	if err := tracker.BeforeSend(context.Background()); err != nil {
		t.Fatalf("cold start must allow the signed request itself to act as the check, got %v", err)
	}
	if probes != 0 {
		t.Errorf("probes = %d, want 0 on cold start", probes)
	}
}

func TestReachabilityTracker_FreshSuccessSkipsProbeForFiveMinutes(t *testing.T) {
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	probes := 0
	tracker := NewReachabilityTracker(ReachabilityOptions{
		Now: func() time.Time { return now },
		Probe: func(context.Context) types.UnreachableReason {
			probes++
			return ""
		},
	})

	tracker.NoteUp()

	// Within 5 minutes: skip probe.
	now = now.Add(4*time.Minute + 59*time.Second)
	if err := tracker.BeforeSend(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if probes != 0 {
		t.Errorf("probes = %d, want 0 within 5-minute fresh window", probes)
	}

	// After 5 minutes: stale memory triggers probe.
	now = now.Add(2 * time.Second)
	if err := tracker.BeforeSend(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if probes != 1 {
		t.Errorf("probes = %d, want 1 after 5-minute freshness expires", probes)
	}
}

func TestReachabilityTracker_DownPauseSkipsNetworkAndRechecksAfter15s(t *testing.T) {
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	probes := 0
	probeResult := types.UnreachableNylonDown

	tracker := NewReachabilityTracker(ReachabilityOptions{
		Now: func() time.Time { return now },
		Probe: func(context.Context) types.UnreachableReason {
			probes++
			return probeResult
		},
	})

	tracker.NoteDown(types.UnreachableNylonDown)

	// Inside 15s pause: returns cached SERVICES_DOWN without probing.
	now = now.Add(5 * time.Second)
	err := tracker.BeforeSend(context.Background())
	if err == nil || err.Reason != types.ReasonServicesDown || err.Code != types.UnreachableCode {
		t.Fatalf("expected cached SERVICES_DOWN inside pause, got %v", err)
	}
	if probes != 0 {
		t.Errorf("probes = %d, want 0 inside 15s re-check pause", probes)
	}

	// After 15s: probes again; still down.
	now = now.Add(11 * time.Second)
	err = tracker.BeforeSend(context.Background())
	if err == nil || err.Reason != types.ReasonServicesDown {
		t.Fatalf("expected SERVICES_DOWN after failed probe, got %v", err)
	}
	if probes != 1 {
		t.Errorf("probes = %d, want 1 after 15s pause", probes)
	}

	// After 15s more: probe succeeds and unblocks sends.
	probeResult = ""
	now = now.Add(16 * time.Second)
	if err := tracker.BeforeSend(context.Background()); err != nil {
		t.Fatalf("expected nil after recovery probe, got %v", err)
	}
	if probes != 2 {
		t.Errorf("probes = %d, want 2 after recovery", probes)
	}
}

func TestReachabilityTracker_StaleDownMemoryOlderThan5MinIsNeverReused(t *testing.T) {
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	probes := 0
	tracker := NewReachabilityTracker(ReachabilityOptions{
		Now: func() time.Time { return now },
		Probe: func(context.Context) types.UnreachableReason {
			probes++
			return ""
		},
	})

	tracker.NoteDown(types.UnreachableHostOffline)
	now = now.Add(6 * time.Minute)

	if err := tracker.BeforeSend(context.Background()); err != nil {
		t.Fatalf("stale unreachable memory must re-check, got %v", err)
	}
	if probes != 1 {
		t.Errorf("probes = %d, want 1", probes)
	}
}

func TestTransport_OnErrorCalledOncePerFinalFailureAndContainsPanics(t *testing.T) {
	const secret = "nps_secret"
	var mu sync.Mutex
	var seen []*SDKError

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write(errorBody("bad input -- error-type: validation"))
	}))
	defer srv.Close()

	tr := NewTransport(TransportConfig{
		APIKey:     "npk_test",
		APISecret:  secret,
		BaseURL:    srv.URL,
		MaxRetries: 0,
		OnError: func(err *SDKError) {
			mu.Lock()
			seen = append(seen, err)
			mu.Unlock()
			panic("merchant handler blew up")
		},
	})

	var out map[string]any
	err := tr.Send(context.Background(), TransportRequest{Action: ActionGetStatus, Payload: map[string]string{"reference": "ref"}}, &out)
	if err == nil {
		t.Fatal("expected error")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 {
		t.Fatalf("onError called %d times, want 1", len(seen))
	}
	if seen[0].Reason != types.ReasonValidation {
		t.Errorf("onError reason = %q, want VALIDATION", seen[0].Reason)
	}
}

func TestTransport_SecondSendWhileDownSkipsNetworkAndReportsOnError(t *testing.T) {
	const secret = "nps_secret"
	var requests atomic.Int32
	var reported []*SDKError

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
		w.Write([]byte(`{"message":"unavailable"}`))
	}))
	defer srv.Close()

	tr := NewTransport(TransportConfig{
		APIKey:     "npk_test",
		APISecret:  secret,
		BaseURL:    srv.URL,
		MaxRetries: 0,
		OnError: func(err *SDKError) {
			reported = append(reported, err)
		},
	})

	var out map[string]any
	// First send discovers 503 -> SERVICES_DOWN and notes down.
	err1 := tr.Send(context.Background(), TransportRequest{Action: ActionGetStatus, Payload: map[string]string{"reference": "ref"}}, &out)
	if err1 == nil {
		t.Fatal("expected error on first send")
	}
	// Second send immediately inside the 15s pause -> skipped without network call.
	err2 := tr.Send(context.Background(), TransportRequest{Action: ActionGetStatus, Payload: map[string]string{"reference": "ref"}}, &out)
	if err2 == nil {
		t.Fatal("expected error on second send")
	}

	if got := requests.Load(); got != 1 {
		t.Errorf("server received %d requests, want 1 (second send must be skipped during pause)", got)
	}
	if len(reported) != 2 {
		t.Fatalf("onError called %d times, want 2 (once per operation error)", len(reported))
	}
	for i, e := range reported {
		if e.Reason != types.ReasonServicesDown {
			t.Errorf("reported[%d].Reason = %q, want SERVICES_DOWN", i, e.Reason)
		}
	}
}

func TestTransport_ProbeUsesUnsignedEmptyJSONAndRecovers(t *testing.T) {
	const secret = "nps_secret"
	now := time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC)
	var probeSeen atomic.Bool

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if len(body) == 0 && r.Header.Get("X-Nylon-Signature") == "" {
			probeSeen.Store(true)
			w.WriteHeader(http.StatusBadRequest)
			w.Write([]byte(`{"status":false,"message":"missing action"}`))
			return
		}
		w.Write(successBody(map[string]any{"reference": "ref", "status": "pending"}, secret, r.Header.Get("X-Nylon-Nonce")))
	}))
	defer srv.Close()

	var tr *Transport
	tracker := NewReachabilityTracker(ReachabilityOptions{
		Now: func() time.Time { return now },
		Probe: func(ctx context.Context) types.UnreachableReason {
			return tr.probeReachability(ctx)
		},
	})
	tr = NewTransport(TransportConfig{
		APIKey:       "npk_test",
		APISecret:    secret,
		BaseURL:      srv.URL,
		MaxRetries:   0,
		Reachability: tracker,
	})

	// Simulate an earlier outage older than 15s.
	tracker.NoteDown(types.UnreachableNylonDown)
	now = now.Add(20 * time.Second)

	var out map[string]any
	if err := tr.Send(context.Background(), TransportRequest{Action: ActionGetStatus, Payload: map[string]string{"reference": "ref"}}, &out); err != nil {
		t.Fatalf("expected recovery after successful probe, got %v", err)
	}
	if !probeSeen.Load() {
		t.Error("expected unsigned {} probe before sending signed request after outage")
	}
}
