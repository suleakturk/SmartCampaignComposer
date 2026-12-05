// Package contact defines what counts as a usable phone number or e-mail
// address. The same patterns are used in Go and passed as parameters to SQL,
// so the audience preview and the approval transaction classify addresses
// identically (ARCHITECTURE §4.2).
package contact

import (
	"regexp"
	"strings"
)

// PhonePattern accepts E.164 numbers: a plus sign, a non-zero country code
// digit and 8–15 digits in total.
const PhonePattern = `^\+[1-9][0-9]{7,14}$`

// TrimCutset lists exactly the characters strings.TrimSpace removes
// (unicode.IsSpace). SQL queries pass it as the second argument of btrim so
// Postgres trims addresses the way Go does; plain btrim(x) removes only
// spaces and would classify a tab- or NBSP-padded address differently.
const TrimCutset = " \t\n\v\f\r\u0085\u00a0\u1680\u2000\u2001\u2002\u2003\u2004\u2005\u2006\u2007\u2008\u2009\u200a\u2028\u2029\u202f\u205f\u3000"

// EmailPattern is a deliberately simple address check: one @, no whitespace,
// and a dot in the domain. Whitespace is spelled out as the literal
// characters of TrimCutset instead of [[:space:]], because that class is
// ASCII-only in Go's RE2 but locale-aware in PostgreSQL, so the two engines
// disagreed about addresses containing e.g. U+3000 (found by the audience
// integration tests). With literal characters both engines reject exactly the
// same addresses.
//
// Known limit: zero-width characters (U+200B, U+2060, U+FEFF) are not
// whitespace in Unicode (unicode.IsSpace is false), so neither TrimCutset nor
// this pattern treats them as such. An address that contains or ends with one
// is accepted by both Go and PostgreSQL, and a phone number with one is
// rejected by both. This is deliberate and pinned by tests; widening the
// definition of an invalid address is out of scope.
const EmailPattern = "^[^@" + TrimCutset + "]+@[^@" + TrimCutset + "]+\\.[^@" + TrimCutset + "]+$"

// Trim removes leading and trailing whitespace the same way SQL
// btrim(x, TrimCutset) does.
func Trim(v string) string { return strings.TrimSpace(v) }

var (
	phoneRE = regexp.MustCompile(PhonePattern)
	emailRE = regexp.MustCompile(EmailPattern)
)

// AddressState classifies a contact value for one channel.
type AddressState string

const (
	AddressMissing AddressState = "missing_address"
	AddressInvalid AddressState = "invalid_address"
	AddressValid   AddressState = "valid"
)

// Phone classifies a phone number.
func Phone(v string) AddressState { return classify(v, phoneRE) }

// Email classifies an e-mail address.
func Email(v string) AddressState { return classify(v, emailRE) }

func classify(v string, re *regexp.Regexp) AddressState {
	v = Trim(v)
	switch {
	case v == "":
		return AddressMissing
	case re.MatchString(v):
		return AddressValid
	default:
		return AddressInvalid
	}
}
