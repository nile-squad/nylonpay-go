package utils

import (
	"strings"
	"unicode"
)

// DialByCurrency maps a payment currency to its country dial code. Every
// supported market uses 9-digit national numbers.
var DialByCurrency = map[string]string{
	"CDF": "243",
	"KES": "254",
	"RWF": "250",
	"TZS": "255",
	"UGX": "256",
	"XAF": "242",
	"ZMW": "260",
}

// NormalizePhone converts a phone number to international format without a
// leading "+". Strips all whitespace, removes a leading "+", and expands local
// numbers:
//
//   - leading "0" with 10 digits takes the currency's dial code: 0768499027
//     with UGX becomes 256768499027, 061234567 with XAF is 9 digits so the
//     next rule catches it.
//   - exactly 9 digits (a local number typed without its 0) takes the dial
//     code too: 712345678 with TZS becomes 255712345678. A Republic of Congo
//     number keeps its leading 0 the same way: 061234567 becomes
//     242061234567.
//
// An unknown or empty currency uses Uganda's dial code, which is what
// currency-less calls such as verify-phone mean. International numbers
// already carrying a calling code pass through.
func NormalizePhone(phone string, currency string) string {
	normalized := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, phone)

	normalized = strings.TrimPrefix(normalized, "+")

	dial := DialByCurrency[strings.ToUpper(currency)]
	if dial == "" {
		dial = "256"
	}

	switch {
	case strings.HasPrefix(normalized, "0") && len(normalized) == 10:
		normalized = dial + normalized[1:]
	case len(normalized) == 9 && isDigits(normalized):
		normalized = dial + normalized
	}

	return normalized
}

// isDigits reports whether s is one or more ASCII digits.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}
