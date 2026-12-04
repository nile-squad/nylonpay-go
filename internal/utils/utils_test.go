package utils

import "testing"

func TestNormalizePhone(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		currency string
		want     string
	}{
		{
			name:     "local 10-digit prefixed with 0",
			input:    "0771234567",
			currency: "UGX",
			want:     "256771234567",
		},
		{
			name:     "international with plus",
			input:    "+256771234567",
			currency: "UGX",
			want:     "256771234567",
		},
		{
			name:     "international without plus",
			input:    "256771234567",
			currency: "UGX",
			want:     "256771234567",
		},
		{
			name:     "strips leading spaces",
			input:    "  0771234567",
			currency: "UGX",
			want:     "256771234567",
		},
		{
			name:     "strips trailing spaces",
			input:    "0771234567  ",
			currency: "UGX",
			want:     "256771234567",
		},
		{
			name:     "strips internal spaces",
			input:    "077 123 4567",
			currency: "UGX",
			want:     "256771234567",
		},
		{
			name:     "strips tabs and newlines",
			input:    "077\t123\n4567",
			currency: "UGX",
			want:     "256771234567",
		},
		{
			name:     "with plus and spaces",
			input:    "+256 771 234 567",
			currency: "UGX",
			want:     "256771234567",
		},
		// A 9-digit number is a local number typed without its 0: it takes the
		// dial code for its currency. This is the rule the old Uganda-only
		// normalizer missed for every market outside Uganda.
		{
			name:     "9 digits take the dial code",
			input:    "712345678",
			currency: "TZS",
			want:     "255712345678",
		},
		{
			name:     "Congo keeps its leading 0",
			input:    "061234567",
			currency: "XAF",
			want:     "242061234567",
		},
		{
			name:     "Kenya local takes 254",
			input:    "0712345678",
			currency: "KES",
			want:     "254712345678",
		},
		{
			name:     "Kenya international passes through",
			input:    "+254 710 000 000",
			currency: "KES",
			want:     "254710000000",
		},
		{
			name:     "Rwanda local takes 250",
			input:    "0723456789",
			currency: "RWF",
			want:     "250723456789",
		},
		{
			name:     "DR Congo local takes 243",
			input:    "0812345678",
			currency: "CDF",
			want:     "243812345678",
		},
		{
			name:     "unknown currency falls back to Uganda",
			input:    "0771234567",
			currency: "GBP",
			want:     "256771234567",
		},
		{
			name:     "empty currency falls back to Uganda",
			input:    "0771234567",
			currency: "",
			want:     "256771234567",
		},
		{
			name:     "lowercase currency code still matches",
			input:    "712345678",
			currency: "tzs",
			want:     "255712345678",
		},
		// Numbers that start with 0 but aren't 10 digits, and aren't 9 digits
		// either, pass through: the provider is the strict authority.
		{
			name:     "0-prefix but 11 digits pass through",
			input:    "07712345678",
			currency: "UGX",
			want:     "07712345678",
		},
		{
			name:     "non-digit input passes through",
			input:    "not-a-phone",
			currency: "UGX",
			want:     "not-a-phone",
		},
		{
			name:     "empty string",
			input:    "",
			currency: "UGX",
			want:     "",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := NormalizePhone(tc.input, tc.currency)
			if got != tc.want {
				t.Errorf("NormalizePhone(%q, %q) = %q, want %q", tc.input, tc.currency, got, tc.want)
			}
		})
	}
}
