package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"time"

	"github.com/nile-squad/nylonpay-go/internal/crypto"
	"github.com/nile-squad/nylonpay-go/types"
)

// errorTypeSuffixRegex matches the backend's machine-readable tail:
// ` -- error-type: <category>` optionally followed by ` -- error-code: <code>`,
// case-insensitively, anchored at the end. A code the SDK does not expect must
// still parse the category out, so the tail group is optional rather than
// absent: an anchored category-only pattern matches nothing when a code
// follows, and every error would degrade to internal.
var errorTypeSuffixRegex = regexp.MustCompile(`(?is)^(.*?)\s*--\s*error-type:\s*([a-z_]+)(?:\s*--\s*error-code:\s*([a-z0-9_]+))?\s*$`)

var cachedFingerprint = crypto.GenerateFingerprint()

// Messages surfaced to merchants. They state the outcome in plain language and
// name no internal mechanics: no nonce, no HMAC, no signature verification, no
// field names, no raw error dumps. The machine-readable signal is the category.
const (
	msgUnverifiedResponse = "Could not verify the server response"
	msgInvalidResponse    = "Received an invalid response from the server"
	msgTimedOut           = "The request timed out"
	msgCancelled          = "The request was cancelled before it completed"
	// msgHostOffline means this machine never reached the server: DNS or the
	// route failed. It maps to reason NETWORK.
	msgHostOffline = "host has no internet connection"
	// msgServicesDown means the request went out but Nylon Pay did not
	// complete it: a connection break mid-flight, or the edge reporting the
	// service down. It maps to reason SERVICES_DOWN.
	msgServicesDown       = "Nylon Pay services seem to be down"
	msgRequestNotPrepared = "Could not prepare the request"
)

var errResponseTooLarge = errors.New("response body exceeds the maximum size")

// probeReachability runs an unsigned POST of {} to BaseURL with a 3-second
// timeout. Any HTTP response except 502/503/504 means Nylon answered.
func (t *Transport) probeReachability(ctx context.Context) types.UnreachableReason {
	probeCtx, cancel := context.WithTimeout(ctx, ReachabilityProbeTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(probeCtx, http.MethodPost, t.config.BaseURL, bytes.NewReader([]byte("{}")))
	if err != nil {
		return ClassifyUnreachable(err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := t.config.HTTPClient.Do(req)
	if err != nil {
		return ClassifyUnreachable(err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))

	return ClassifyHTTPStatus(resp.StatusCode)
}

// reportError calls the configured global OnError handler inside a panic
// boundary so a faulty handler can never crash or alter an operation result.
func (t *Transport) reportError(sdkErr *SDKError) {
	if sdkErr == nil || t.config.OnError == nil {
		return
	}
	defer func() {
		_ = recover()
	}()
	t.config.OnError(sdkErr)
}

func (t *Transport) fail(sdkErr *SDKError) error {
	t.reportError(sdkErr)
	return sdkErr
}

// Send performs one SDK action, retrying transient failures.
//
// The body is built once and reused byte-for-byte across attempts, so the
// reference (which is the idempotency key) is constant and a retry replays the
// existing transaction rather than starting a second one. The auth headers,
// however, are regenerated per attempt: a fresh nonce, timestamp and signature
// every time. That is required, not cosmetic. The backend accepts a given
// (key, nonce) pair exactly once and remembers it for ten minutes, and it
// rejects any timestamp more than five minutes from its own clock, so a retry
// that reused the first attempt's identity would be refused as a replay, and
// would age out of the freshness window during backoff.
func (t *Transport) Send(ctx context.Context, req TransportRequest, out any) error {
	if blocked := t.reachability.BeforeSend(ctx); blocked != nil {
		return t.fail(blocked)
	}

	payloadMap, err := structToMap(req.Payload)
	if err != nil {
		return t.fail(types.NewSDKError(types.ReasonInternal, msgRequestNotPrepared, false))
	}
	// A nil payload (for example a before* hook that returned nothing) decodes
	// to a nil map, which cannot be written to. Treat it as empty.
	if payloadMap == nil {
		payloadMap = map[string]any{}
	}
	payloadMap["_fingerprint"] = cachedFingerprint

	bodyBytes, err := json.Marshal(Envelope{
		Intent:  "execute",
		Service: SDKService,
		Action:  req.Action,
		Payload: payloadMap,
	})
	if err != nil {
		return t.fail(types.NewSDKError(types.ReasonInternal, msgRequestNotPrepared, false))
	}

	for attempt := 0; ; attempt++ {
		if attempt > 0 {
			if waitErr := sleepWithContext(ctx, calculateBackoff(attempt-1)); waitErr != nil {
				return t.fail(waitErr)
			}
		}

		sdkErr, retryable, unreachable := t.sendOnce(ctx, bodyBytes, payloadMap, out)
		if sdkErr == nil {
			return nil
		}
		if !retryable || attempt >= t.config.MaxRetries {
			if unreachable != "" {
				t.reachability.NoteDown(unreachable)
			}
			return t.fail(sdkErr)
		}
	}
}

// sendOnce performs a single signed attempt. It reports the failure, whether
// that failure is worth retrying, and (when unreachable) the reachability
// reason so Send updates reachability memory only after retries are exhausted.
func (t *Transport) sendOnce(ctx context.Context, bodyBytes []byte, signedPayload any, out any) (*SDKError, bool, types.UnreachableReason) {
	nonce, err := crypto.GenerateNonce()
	if err != nil {
		return types.NewSDKError(types.ReasonInternal, msgRequestNotPrepared, false), false, ""
	}
	timestamp := crypto.CreateTimeStamp()

	signature, err := crypto.CreateSignature(crypto.SignatureInput{
		Fingerprint: cachedFingerprint,
		Nonce:       nonce,
		Timestamp:   timestamp,
		Payload:     signedPayload,
		Secret:      t.config.APISecret,
	})
	if err != nil {
		return types.NewSDKError(types.ReasonInternal, msgRequestNotPrepared, false), false, ""
	}

	attemptCtx, cancel := context.WithTimeout(ctx, t.config.Timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(attemptCtx, http.MethodPost, t.config.BaseURL, bytes.NewReader(bodyBytes))
	if err != nil {
		return types.NewSDKError(types.ReasonInternal, msgRequestNotPrepared, false), false, ""
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("X-Nylon-Key", t.config.APIKey)
	httpReq.Header.Set("X-Nylon-Nonce", nonce)
	httpReq.Header.Set("X-Nylon-Timestamp", timestamp)
	httpReq.Header.Set("X-Nylon-Signature", signature)
	// error-code asks the backend to append ` -- error-code: <code>` to
	// failures, and to leave it in place for this client to parse.
	httpReq.Header.Set(FeaturesHeader, ClientFeatures)

	resp, err := t.config.HTTPClient.Do(httpReq)
	if err != nil {
		sdkErr, retryable := classifyRequestError(ctx, attemptCtx, err)
		var unreachable types.UnreachableReason
		if !errors.Is(ctx.Err(), context.Canceled) {
			unreachable = ClassifyUnreachable(err)
		}
		return sdkErr, retryable, unreachable
	}
	defer resp.Body.Close()

	// Any HTTP answer except a gateway-down status (502/503/504) means Nylon is up.
	gatewayReason := ClassifyHTTPStatus(resp.StatusCode)
	if gatewayReason == "" {
		t.reachability.NoteUp()
	}

	respBody, err := readCapped(resp.Body, t.maxResponseBytes())
	if err != nil {
		// An oversized or unreadable body is rejected before any parsing or
		// verification happens, and never fully buffered.
		return types.NewSDKError(types.ReasonInternal, msgInvalidResponse, false), false, ""
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return buildHttpError(respBody, resp.StatusCode), RetryableStatusCodes[resp.StatusCode], gatewayReason
	}

	var envResp BackendResponse
	if err := json.Unmarshal(respBody, &envResp); err != nil {
		return types.NewSDKError(types.ReasonInternal, msgInvalidResponse, false), false, ""
	}

	if !envResp.Status {
		return ParseError(envResp.Message), false, ""
	}

	return t.decodeVerifiedData(envResp.Data, nonce, out), false, ""
}

// decodeVerifiedData verifies a success payload and unmarshals it into out.
//
// Two checks, both fail-closed. The signature proves the backend produced this
// response; the echoed nonce proves it answers the request just sent. Without
// the second, any response the backend ever legitimately produced stays validly
// signed forever and can be replayed onto a later call for the same reference.
// Both failures surface as the same message on purpose, telling an attacker
// which check failed buys them information and buys the merchant nothing.
func (t *Transport) decodeVerifiedData(data json.RawMessage, sentNonce string, out any) *SDKError {
	unverified := types.NewSDKError(types.ReasonInternal, msgUnverifiedResponse, false)

	stripped, signature, err := stripResponseSignature(data)
	if err != nil || signature == "" {
		return unverified
	}

	// Verified over the payload that still carries _requestNonce; only
	// _responseSignature is removed before hashing.
	valid, err := crypto.VerifyResponseSignature(stripped, signature, t.config.APISecret)
	if err != nil || !valid {
		return unverified
	}

	unbound, echoedNonce, found := stripRequestNonce(stripped)
	if !found || echoedNonce != sentNonce {
		return unverified
	}

	verifiedBytes, err := json.Marshal(unbound)
	if err != nil {
		return types.NewSDKError(types.ReasonInternal, msgInvalidResponse, false)
	}
	if err := json.Unmarshal(verifiedBytes, out); err != nil {
		return types.NewSDKError(types.ReasonInternal, msgInvalidResponse, false)
	}
	return nil
}

// classifyRequestError separates the ways a request can fail to complete.
// Caller cancellation is not a timeout and is never retried: the caller asked
// us to stop, so trying again would ignore them. A DNS or routing failure
// provably never left this machine, so it is NETWORK; any other connection
// break may be either side of the link, so it reads as the service being down.
func classifyRequestError(callerCtx, attemptCtx context.Context, doErr error) (*SDKError, bool) {
	if errors.Is(callerCtx.Err(), context.Canceled) {
		return types.NewSDKError(types.ReasonTimeout, msgCancelled, false), false
	}
	if callerCtx.Err() != nil || errors.Is(attemptCtx.Err(), context.DeadlineExceeded) {
		return types.NewSDKError(types.ReasonTimeout, msgTimedOut, true), true
	}
	return UnreachableSDKError(ClassifyUnreachable(doErr)), true
}

// readCapped reads at most limit bytes, treating anything longer as a failure.
//
// The cap is applied during the read, against a running byte count, rather than
// by inspecting Content-Length: a header check cannot bound peak memory once
// the body is already buffered, and is a no-op entirely when the server sends
// no length at all (chunked transfer). Reading one byte past the limit is what
// distinguishes "exactly at the cap" from "over it".
func readCapped(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, errResponseTooLarge
	}
	return data, nil
}

func (t *Transport) maxResponseBytes() int64 {
	if t.config.MaxResponseBytes > 0 {
		return t.config.MaxResponseBytes
	}
	return MaxResponseBytes
}

// sleepWithContext waits out a backoff delay, giving up early if the caller
// cancels. A bare time.Sleep would keep a cancelled call alive for the whole
// backoff.
func sleepWithContext(ctx context.Context, delay time.Duration) *SDKError {
	timer := time.NewTimer(delay)
	defer timer.Stop()

	select {
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.Canceled) {
			return types.NewSDKError(types.ReasonTimeout, msgCancelled, false)
		}
		return types.NewSDKError(types.ReasonTimeout, msgTimedOut, true)
	case <-timer.C:
		return nil
	}
}

// msgPollTimeout is what a merchant sees when a status wait hits their
// configured cap. It names the outcome, not the mechanism.
const msgPollTimeout = "Timed out waiting for the transaction status to update"
