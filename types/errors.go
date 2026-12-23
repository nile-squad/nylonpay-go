package types

import "fmt"

// ErrorCategory is the machine-readable classification carried by every
// SDKError. Branch on this, never on the message text and never on an HTTP
// status code: the backend answers 200 for success and 400 for every failure
// regardless of cause, so the status tells you nothing about what went wrong.
type ErrorCategory string

const (
	// CategoryAuth covers an invalid, missing, revoked or expired key, a bad
	// signature, a replayed request, or a scope violation.
	CategoryAuth ErrorCategory = "auth"
	// CategoryValidation means the input was rejected, either by this SDK
	// before the request left, or by the server.
	CategoryValidation ErrorCategory = "validation"
	// CategoryLimit means an account or KYC transaction limit was exceeded.
	CategoryLimit ErrorCategory = "limit"
	// CategoryRateLimit means too many requests were sent. Back off before
	// retrying rather than retrying immediately.
	CategoryRateLimit ErrorCategory = "rate_limit"
	// CategoryAccount means the merchant account is missing or not active.
	CategoryAccount ErrorCategory = "account"
	// CategoryProvider means the payment provider rejected the operation.
	CategoryProvider ErrorCategory = "provider"
	// CategoryDuplicate means the reference is already taken and cannot be
	// replayed to you because it belongs to another account. Retry with a new,
	// unique reference. Reusing a reference you own is not an error: the server
	// replays your existing transaction and flags it with Transaction.Duplicate.
	CategoryDuplicate ErrorCategory = "duplicate"
	// CategoryNotFound means the referenced transaction does not exist.
	CategoryNotFound ErrorCategory = "not_found"
	// CategoryInternal means an unexpected server-side failure, or a response
	// this SDK could not verify.
	CategoryInternal ErrorCategory = "internal"
	// CategoryNetwork means the request never reached the server (DNS, TLS,
	// connection).
	CategoryNetwork ErrorCategory = "network"
	// CategoryTimeout means the request exceeded the configured timeout.
	CategoryTimeout ErrorCategory = "timeout"
)

// KnownCategories is the fixed taxonomy. A category the backend sends that is
// not in this set is treated as CategoryInternal rather than trusted.
var KnownCategories = map[ErrorCategory]bool{
	CategoryAuth:       true,
	CategoryValidation: true,
	CategoryLimit:      true,
	CategoryRateLimit:  true,
	CategoryAccount:    true,
	CategoryProvider:   true,
	CategoryDuplicate:  true,
	CategoryNotFound:   true,
	CategoryInternal:   true,
	CategoryNetwork:    true,
	CategoryTimeout:    true,
}

// SdkErrorReason is the ALL-CAPS reason merchants branch on. Reason is the
// primary signal; Category is derived from it for readers of the older field.
type SdkErrorReason string

const (
	ReasonAuth       SdkErrorReason = "AUTH"
	ReasonValidation SdkErrorReason = "VALIDATION"
	ReasonLimit      SdkErrorReason = "LIMIT"
	ReasonRateLimit  SdkErrorReason = "RATE_LIMIT"
	ReasonAccount    SdkErrorReason = "ACCOUNT"
	ReasonProvider   SdkErrorReason = "PROVIDER"
	ReasonDuplicate  SdkErrorReason = "DUPLICATE"
	ReasonNotFound   SdkErrorReason = "NOT_FOUND"
	ReasonInternal   SdkErrorReason = "INTERNAL"
	// ReasonNetwork means this machine never reached the server: the host is
	// offline or a DNS failure.
	ReasonNetwork SdkErrorReason = "NETWORK"
	// ReasonServicesDown means the request went out but Nylon Pay did not
	// complete it: the answer could not be verified, or its edge reported the
	// service down.
	ReasonServicesDown SdkErrorReason = "SERVICES_DOWN"
	ReasonTimeout      SdkErrorReason = "TIMEOUT"
)

// ReasonToCategory mirrors every reason to the older category value, which
// stays for readers of the deprecated field.
var ReasonToCategory = map[SdkErrorReason]ErrorCategory{
	ReasonAuth:         CategoryAuth,
	ReasonValidation:   CategoryValidation,
	ReasonLimit:        CategoryLimit,
	ReasonRateLimit:    CategoryRateLimit,
	ReasonAccount:      CategoryAccount,
	ReasonProvider:     CategoryProvider,
	ReasonDuplicate:    CategoryDuplicate,
	ReasonNotFound:     CategoryNotFound,
	ReasonInternal:     CategoryInternal,
	ReasonNetwork:      CategoryNetwork,
	ReasonServicesDown: CategoryNetwork,
	ReasonTimeout:      CategoryTimeout,
}

// CategoryToReason is the inverse map, used when an error arrives with only a
// category tag.
var CategoryToReason = map[ErrorCategory]SdkErrorReason{
	CategoryAuth:       ReasonAuth,
	CategoryValidation: ReasonValidation,
	CategoryLimit:      ReasonLimit,
	CategoryRateLimit:  ReasonRateLimit,
	CategoryAccount:    ReasonAccount,
	CategoryProvider:   ReasonProvider,
	CategoryDuplicate:  ReasonDuplicate,
	CategoryNotFound:   ReasonNotFound,
	CategoryInternal:   ReasonInternal,
	CategoryNetwork:    ReasonNetwork,
	CategoryTimeout:    ReasonTimeout,
}

// SDKError is the structured error returned by every SDK operation.
//
// Recover it with errors.As to branch on the reason:
//
//	tx, err := client.CollectPaymentAndResolve(ctx, input)
//	if err != nil {
//	    var sdkErr *nylonpay.SDKError
//	    if errors.As(err, &sdkErr) {
//	        switch sdkErr.Reason {
//	        case nylonpay.ReasonDuplicate:
//	            // reference is taken, retry with a new one
//	        case nylonpay.ReasonRateLimit:
//	            // back off before retrying
//	        }
//	    }
//	}
//
// Message is written for a person to read and may change between releases.
// Reason and Retryable are the stable, machine-readable signals; Category is
// derived from Reason and kept for older readers.
type SDKError struct {
	// Reason is the ALL-CAPS signal merchants branch on.
	Reason SdkErrorReason `json:"reason"`
	// Category is derived from Reason and kept for readers of the older field.
	Category  ErrorCategory `json:"category"`
	Message   string        `json:"message"`
	Retryable bool          `json:"retryable"`
	// Code is the optional machine code the backend appends after the
	// category (` -- error-code: pin_invalid`), present only when the SDK
	// advertises the error-code feature and the backend sent one.
	Code string `json:"code,omitempty"`
}

// Error implements the error interface.
func (e *SDKError) Error() string {
	return fmt.Sprintf("[%s] %s", e.Reason, e.Message)
}

// UnreachableReason is the stable message when Reason is NETWORK or SERVICES_DOWN.
type UnreachableReason string

const (
	// UnreachableHostOffline means this machine has no usable network or DNS failed.
	UnreachableHostOffline UnreachableReason = "host has no internet connection"
	// UnreachableNylonDown means Nylon Pay did not complete the request.
	UnreachableNylonDown UnreachableReason = "Nylon Pay services seem to be down"
	// UnreachableCode is the deprecated code alias set on NETWORK and SERVICES_DOWN errors.
	UnreachableCode = "unreachable"
)

// SDKErrorHandler receives final structured errors from operations on a client.
type SDKErrorHandler func(*SDKError)

// NewSDKError builds an SDKError from a reason, deriving the older category
// field from it. Use this everywhere an error is constructed so Reason and
// Category never disagree.
func NewSDKError(reason SdkErrorReason, message string, retryable bool) *SDKError {
	err := &SDKError{
		Reason:    reason,
		Category:  ReasonToCategory[reason],
		Message:   message,
		Retryable: retryable,
	}
	if reason == ReasonNetwork || reason == ReasonServicesDown {
		err.Code = UnreachableCode
	}
	return err
}

// IsKnownReason reports whether r is in the fixed SDK error reason taxonomy.
func IsKnownReason(r SdkErrorReason) bool {
	_, ok := ReasonToCategory[r]
	return ok
}
