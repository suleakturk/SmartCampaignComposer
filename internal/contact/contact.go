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

// EmailPattern is a deliberately simple address check: one @, no spaces,
// and a dot in the domain. It is compatible with both Go RE2 and
// PostgreSQL's POSIX regular expressions.
const EmailPattern = `^[^@[:space:]]+@[^@[:space:]]+\.[^@[:space:]]+$`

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
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return AddressMissing
	case re.MatchString(v):
		return AddressValid
	default:
		return AddressInvalid
	}
}
