package contact

import "testing"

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
	}
	for _, tt := range tests {
		if got := Email(tt.in); got != tt.want {
			t.Errorf("Email(%q) = %s, want %s", tt.in, got, tt.want)
		}
	}
}
