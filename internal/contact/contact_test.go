package contact

import (
	"strings"
	"testing"
	"unicode"
)

func TestPhone(t *testing.T) {
	tests := []struct {
		in   string
		want AddressState
	}{
		{"", AddressMissing},
		{"   ", AddressMissing},
		{"+905321234567", AddressValid},
		{" +905321234567 ", AddressValid},
		{"+12025550123", AddressValid},
		{"05321234567", AddressInvalid},    // national format, no +
		{"+90532123", AddressValid},        // 8 digits is the minimum
		{"+9053212", AddressInvalid},       // too short
		{"+0905321234567", AddressInvalid}, // country code cannot start with 0
		{"+90 532 123 45 67", AddressInvalid},
		{"+9053212345678901", AddressInvalid}, // 16 digits
		{"phone", AddressInvalid},
	}
	for _, tt := range tests {
		if got := Phone(tt.in); got != tt.want {
			t.Errorf("Phone(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

func TestEmail(t *testing.T) {
	tests := []struct {
		in   string
		want AddressState
	}{
		{"", AddressMissing},
		{"ayse.yilmaz@example.com", AddressValid},
		{"a@b.co", AddressValid},
		{"ayse.yilmaz@", AddressInvalid},
		{"ayse.yilmaz.example.com", AddressInvalid},
		{"ayse yilmaz@example.com", AddressInvalid},
		{"ayse@example", AddressInvalid},
		{"a@@example.com", AddressInvalid},
		{"a\tb@example.com", AddressInvalid},
		{"a\u00a0b@example.com", AddressInvalid},
		{"a\u3000b@example.com", AddressInvalid},
		{"a@exa\u2003mple.com", AddressInvalid},
		{"a@example.com\u200b", AddressValid}, // zero-width space is not whitespace
		{"  \u3000ayse@example.com\n", AddressValid},
	}
	for _, tt := range tests {
		if got := Email(tt.in); got != tt.want {
			t.Errorf("Email(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}

// TestTrimCutset proves TrimCutset is exactly the set strings.TrimSpace
// removes, over every Unicode code point.
func TestTrimCutset(t *testing.T) {
	inCutset := map[rune]bool{}
	for _, r := range TrimCutset {
		inCutset[r] = true
	}
	for r := rune(0); r <= unicode.MaxRune; r++ {
		if r >= 0xD800 && r <= 0xDFFF {
			continue // surrogates are not valid runes in Go strings
		}
		trimmed := strings.TrimSpace(string(r)) == ""
		if trimmed != inCutset[r] {
			t.Fatalf("U+%04X: TrimSpace removes=%v, in TrimCutset=%v", r, trimmed, inCutset[r])
		}
	}
}
