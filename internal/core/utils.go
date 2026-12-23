package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http"
	"time"

	"github.com/nile-squad/nylonpay-go/types"
)

func structToMap(in any) (map[string]any, error) {
	b, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}

	var out map[string]any
	decoder := json.NewDecoder(bytes.NewReader(b))
	decoder.UseNumber()
	if err := decoder.Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func stripResponseSignature(raw json.RawMessage) (any, string, error) {
	if len(raw) == 0 {
		return nil, "", nil
	}

	var m map[string]any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&m); err != nil {
		return nil, "", err
	}

	sigAny, exists := m["_responseSignature"]
	if !exists || sigAny == nil {
		return m, "", nil
	}

	sig, ok := sigAny.(string)
	if !ok {
		return m, "", nil
	}

	delete(m, "_responseSignature")
	return m, sig, nil
}

func calculateBackoff(attempt int) time.Duration {
	base := (1 << attempt) * 1000
	jitter := rand.Float64() * 500
	return time.Duration(float64(base)+jitter) * time.Millisecond
}

func buildHttpError(body []byte, statusCode int) *SDKError {
	var bodyParsed struct {
		Message string `json:"message"`
	}

	msg := fmt.Sprintf("HTTP %d", statusCode)
	if err := json.Unmarshal(body, &bodyParsed); err == nil && bodyParsed.Message != "" {
		msg = bodyParsed.Message
	}

	parsedErr := ParseError(msg)
	reason := parsedErr.Reason
	if reason == types.ReasonInternal {
		// No usable tag on the message: the HTTP status is the only remaining
		// signal. 502/503/504 mean the edge answered "service down"; the rest
		// follow the status map, then a 5xx/internal vs 4xx/validation split.
		switch {
		case gatewayDownStatuses[statusCode]:
			return types.NewSDKError(types.ReasonServicesDown, msgServicesDown, RetryableStatusCodes[statusCode])
		case statusCode == http.StatusRequestTimeout:
			reason = types.ReasonTimeout
		case statusCode == http.StatusTooManyRequests:
			reason = types.ReasonRateLimit
		case statusCode >= 500:
			reason = types.ReasonInternal
		default:
			reason = types.ReasonValidation
		}
	}

	return types.NewSDKError(reason, parsedErr.Message, RetryableStatusCodes[statusCode])
}

// gatewayDownStatuses are the HTTP statuses that mean Nylon's edge answered
// "the service is down" rather than rejecting the request.
var gatewayDownStatuses = map[int]bool{
	http.StatusBadGateway:         true,
	http.StatusServiceUnavailable: true,
	http.StatusGatewayTimeout:     true,
}

func ParseError(msg string) *SDKError {
	var parsed struct {
		Reason    types.SdkErrorReason `json:"reason"`
		Category  types.ErrorCategory  `json:"category"`
		Message   string               `json:"message"`
		Code      string               `json:"code"`
		Retryable bool                 `json:"retryable"`
	}
	if err := json.Unmarshal([]byte(msg), &parsed); err == nil && parsed.Message != "" {
		if types.IsKnownReason(parsed.Reason) {
			sdkErr := types.NewSDKError(parsed.Reason, parsed.Message, parsed.Retryable)
			if parsed.Code != "" {
				sdkErr.Code = parsed.Code
			}
			return sdkErr
		}
		if parsed.Category != "" {
			sdkErr := categorizedError(parsed.Category, parsed.Message, parsed.Code)
			sdkErr.Retryable = parsed.Retryable
			return sdkErr
		}
	}

	matches := errorTypeSuffixRegex.FindStringSubmatch(msg)
	if len(matches) >= 3 {
		cat := types.ErrorCategory(matches[2])
		if KnownCategories[cat] {
			code := ""
			if len(matches) >= 4 {
				code = matches[3]
			}
			return categorizedError(cat, matches[1], code)
		}
	}

	return types.NewSDKError(types.ReasonInternal, msg, false)
}

// categorizedError builds the error for a server-tagged category, deriving the
// reason from it and carrying the optional machine code through.
func categorizedError(cat types.ErrorCategory, message string, code string) *SDKError {
	reason, ok := types.CategoryToReason[cat]
	if !ok {
		reason = types.ReasonInternal
	}
	err := types.NewSDKError(reason, message, false)
	err.Code = code
	return err
}

// stripRequestNonce removes the backend's echoed request nonce from a verified
// payload and returns it alongside the remaining data.
//
// The nonce is covered by the response signature, so once the HMAC verifies it
// is as trustworthy as the signature itself. Comparing it against the nonce
// just sent is what makes a response answer *this* request. It is stripped
// before anything reaches the merchant, since it is transport bookkeeping.
//
// The third return value reports whether a usable nonce was present at all. A
// missing field is a rejection, not a pass: a lenient "check it only when
// present" would accept exactly the pre-binding responses an attacker is most
// likely to be holding.
func stripRequestNonce(data any) (any, string, bool) {
	payload, ok := data.(map[string]any)
	if !ok {
		return data, "", false
	}

	raw, exists := payload["_requestNonce"]
	if !exists {
		return data, "", false
	}

	nonce, ok := raw.(string)
	if !ok {
		return data, "", false
	}

	delete(payload, "_requestNonce")
	return payload, nonce, true
}
