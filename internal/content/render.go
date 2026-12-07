package content

import (
	"fmt"
	"strings"
	"unicode"
)

// Values are the recipient data a template may use. City is the display
// name ("İstanbul"), not the code.
type Values struct {
	FirstName string
	LastName  string
	City      string
}

func (v Values) get(name string) string {
	switch name {
	case VarFirstName:
		return v.FirstName
	case VarLastName:
		return v.LastName
	case VarCity:
		return v.City
	}
	return ""
}

// MissingValueError is returned by Render when a variable the template uses
// has no usable value for the recipient.
type MissingValueError struct{ Variable string }

func (e *MissingValueError) Error() string {
	return fmt.Sprintf("%q değişkeninin değeri yok", e.Variable)
}

// Render fills the template in one pass. Values are inserted as plain text
// and are never parsed again, so a customer whose name is "{{city}}" cannot
// pull other data into a message. Control characters and line breaks in
// values are replaced with spaces and runs of whitespace are collapsed, so a
// value cannot add lines to an SMS or break out of an e-mail subject.
//
// Render fails with *MissingValueError when a used variable is empty: the
// caller decides how to treat that recipient; the renderer never invents a
// placeholder text such as "Değerli müşterimiz".
func Render(t *Template, v Values) (string, error) {
	var b strings.Builder
	for _, p := range t.Parts {
		if p.Var == "" {
			b.WriteString(p.Text)
			continue
		}
		val := cleanValue(v.get(p.Var))
		if val == "" {
			return "", &MissingValueError{Variable: p.Var}
		}
		b.WriteString(val)
	}
	return b.String(), nil
}

func cleanValue(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.IsSpace(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// Personalization is the set of values used to render one message, stored
// with the delivery snapshot (deliveries.personalization).
func (v Values) Personalization() map[string]string {
	return map[string]string{
		VarFirstName: cleanValue(v.FirstName),
		VarLastName:  cleanValue(v.LastName),
		VarCity:      cleanValue(v.City),
	}
}
