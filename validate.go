package nylonpay

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf16"

	"github.com/nile-squad/nylonpay-go/internal/utils"
	"github.com/nile-squad/nylonpay-go/types"
)

// Minimum amounts the backend enforces, mirrored here so bad input fails
// before a network round-trip. Uganda has the only Nylon minimum: 500 to
// collect, 5000 to pay out. Every other currency's floor is 1; the provider
// and the backend apply their own rules server-side.
const (
	ugxMinCollectionAmount = 500
	ugxMinPayoutAmount     = 5000
	otherMinAmount         = 1
	maxInvoiceItems        = 50
	smsMessageMaxLength    = 160
)

// collectionMinimum returns the smallest collection amount the backend accepts
// for the currency.
func collectionMinimum(currency types.Currency) int64 {
	if currency == types.UGX || currency == "" {
		return ugxMinCollectionAmount
	}
	return otherMinAmount
}

// payoutMinimum returns the smallest payout amount the backend accepts for the
// currency.
func payoutMinimum(currency types.Currency) int64 {
	if currency == types.UGX || currency == "" {
		return ugxMinPayoutAmount
	}
	return otherMinAmount
}

// normalizedPhonePattern matches a phone number after normalization. It is
// deliberately loose, the provider is the real authority; this only catches
// input that could never be a phone number.
var normalizedPhonePattern = regexp.MustCompile(`^[0-9]{9,15}$`)

func validationErr(format string, args ...any) error {
	return types.NewSDKError(types.ReasonValidation, fmt.Sprintf(format, args...), false)
}

// validateAmount rejects non-positive and sub-minimum amounts. Amounts are
// int64 throughout the SDK, so a non-integer amount cannot be expressed and the
// spec's integer-only wire rule holds structurally.
func validateAmount(amount int64, minimum int64, currency types.Currency, label string) error {
	if amount <= 0 {
		return validationErr("amount must be a positive integer")
	}
	if amount < minimum {
		if currency == types.UGX || currency == "" {
			return validationErr("%s amount must be at least %d UGX", label, minimum)
		}
		return validationErr("%s amount must be at least %d %s", label, minimum, currency)
	}
	return nil
}

func requireNonEmpty(value, field string) error {
	if strings.TrimSpace(value) == "" {
		return validationErr("%s is required", field)
	}
	return nil
}

// validateCurrency accepts an empty value, which lets the backend apply its
// default of UGX.
func validateCurrency(currency types.Currency) error {
	if currency == "" {
		return nil
	}
	if !types.SupportedCurrencies[currency] {
		return validationErr("currency %q is not supported", currency)
	}
	return nil
}

func validatePhone(normalized, field string) error {
	if !normalizedPhonePattern.MatchString(normalized) {
		return validationErr("%s must be a valid phone number", field)
	}
	return nil
}

func validateTestOutcome(outcome *types.SandboxTestOutcome) error {
	if outcome == nil {
		return nil
	}
	if *outcome == types.SandboxTestOutcomeSuccess || *outcome == types.SandboxTestOutcomeFail {
		return nil
	}
	for _, code := range types.FailureCodes {
		if string(*outcome) == string(code) {
			return nil
		}
	}
	return validationErr(`testOutcome must be "success", "fail", or a Nylon failure code`)
}

func validateSandboxPrompt(prompt *types.SandboxPrompt) error {
	if prompt == nil {
		return nil
	}
	if *prompt != types.SandboxPromptPin {
		return validationErr(`prompt must be "pin"`)
	}
	return nil
}

// utf16Length counts UTF-16 code units, matching JavaScript's String.length
// and the backend's SMS length rule so every SDK accepts the exact same texts.
func utf16Length(s string) int {
	return len(utf16.Encode([]rune(s)))
}

func normalizeSms(sms *types.CollectSms) (*types.CollectSms, error) {
	if sms == nil {
		return nil, nil
	}
	trimmed := strings.TrimSpace(sms.Message)
	if trimmed == "" {
		return nil, validationErr("sms.message cannot be empty. Write the text to send, up to %d characters.", smsMessageMaxLength)
	}
	if utf16Length(trimmed) > smsMessageMaxLength {
		return nil, validationErr("sms.message is too long for one SMS. Use %d characters or fewer.", smsMessageMaxLength)
	}
	return &types.CollectSms{Message: trimmed}, nil
}

// prepareCollect validates and normalizes a collection input, returning the
// exact value that should go on the wire.
//
// It is safe to run more than once, which is what lets a before* hook's output
// be re-checked: normalization is idempotent, and an already-valid reference is
// returned unchanged rather than regenerated.
func (c *NylonPayClient) prepareCollect(input types.CollectPaymentInput) (types.CollectPaymentInput, error) {
	reference, err := resolveReference(input.Reference)
	if err != nil {
		return input, err
	}
	input.Reference = reference

	if err := validateAmount(input.Amount, collectionMinimum(input.Currency), input.Currency, "Collection"); err != nil {
		return input, err
	}
	if err := validateCurrency(input.Currency); err != nil {
		return input, err
	}
	if err := validateTestOutcome(input.TestOutcome); err != nil {
		return input, err
	}
	if err := validateSandboxPrompt(input.Prompt); err != nil {
		return input, err
	}
	if err := requireNonEmpty(input.Customer.Name, "customer.name"); err != nil {
		return input, err
	}
	if err := requireNonEmpty(input.Customer.PhoneNumber, "customer.phoneNumber"); err != nil {
		return input, err
	}

	input.Customer.PhoneNumber = utils.NormalizePhone(input.Customer.PhoneNumber, string(input.Currency))
	if err := validatePhone(input.Customer.PhoneNumber, "customer.phoneNumber"); err != nil {
		return input, err
	}

	if err := requireNonEmpty(input.Description, "description"); err != nil {
		return input, err
	}
	if input.Method != nil && *input.Method == types.PaymentMethodBank && input.Bank == nil {
		return input, validationErr(`bank details are required when method is "bank"`)
	}
	sms, err := normalizeSms(input.Sms)
	if err != nil {
		return input, err
	}
	input.Sms = sms

	return input, nil
}

// preparePayout validates and normalizes a payout input. Like prepareCollect it
// is safe to run twice.
func (c *NylonPayClient) preparePayout(input types.MakePayoutInput) (types.MakePayoutInput, error) {
	reference, err := resolveReference(input.Reference)
	if err != nil {
		return input, err
	}
	input.Reference = reference

	if err := validateAmount(input.Amount, payoutMinimum(input.Currency), input.Currency, "Payout"); err != nil {
		return input, err
	}
	if err := validateCurrency(input.Currency); err != nil {
		return input, err
	}
	if err := validateTestOutcome(input.TestOutcome); err != nil {
		return input, err
	}
	if err := validateSandboxPrompt(input.Prompt); err != nil {
		return input, err
	}
	if err := requireNonEmpty(input.Customer.Name, "customer.name"); err != nil {
		return input, err
	}
	if err := requireNonEmpty(input.Customer.PhoneNumber, "customer.phoneNumber"); err != nil {
		return input, err
	}

	input.Customer.PhoneNumber = utils.NormalizePhone(input.Customer.PhoneNumber, string(input.Currency))
	if err := validatePhone(input.Customer.PhoneNumber, "customer.phoneNumber"); err != nil {
		return input, err
	}

	if err := requireNonEmpty(input.Description, "description"); err != nil {
		return input, err
	}
	if err := requireNonEmpty(input.Destination.AccountHolderName, "destination.accountHolderName"); err != nil {
		return input, err
	}
	if err := requireNonEmpty(input.Destination.AccountNumber, "destination.accountNumber"); err != nil {
		return input, err
	}

	// The server requires destination.phone on every payout.
	if err := requireNonEmpty(input.Destination.Phone, "destination.phone"); err != nil {
		return input, err
	}
	input.Destination.Phone = utils.NormalizePhone(input.Destination.Phone, string(input.Currency))
	if err := validatePhone(input.Destination.Phone, "destination.phone"); err != nil {
		return input, err
	}

	return input, nil
}

// prepareInvoice validates and normalizes an invoice input.
func (c *NylonPayClient) prepareInvoice(input types.CreateInvoiceInput) (types.CreateInvoiceInput, error) {
	if err := validateAmount(input.Amount, collectionMinimum(input.Currency), input.Currency, "Invoice"); err != nil {
		return input, err
	}
	if err := validateCurrency(input.Currency); err != nil {
		return input, err
	}
	if err := requireNonEmpty(input.CustomerEmail, "customerEmail"); err != nil {
		return input, err
	}

	if input.CustomerPhone != nil {
		normalized := utils.NormalizePhone(*input.CustomerPhone, string(input.Currency))
		if err := validatePhone(normalized, "customerPhone"); err != nil {
			return input, err
		}
		input.CustomerPhone = &normalized
	}

	// MerchantReference is the merchant's own order label (any non-empty string).
	// It is not the same field as the transaction idempotency reference.

	if len(input.Items) > maxInvoiceItems {
		return input, validationErr("items must not exceed %d", maxInvoiceItems)
	}
	for _, item := range input.Items {
		if err := requireNonEmpty(item.Name, "item name"); err != nil {
			return input, err
		}
		if item.Quantity <= 0 {
			return input, validationErr("item quantity must be a positive integer")
		}
		if item.UnitPrice <= 0 {
			return input, validationErr("item unitPrice must be a positive integer")
		}
	}

	return input, nil
}
