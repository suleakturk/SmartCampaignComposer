// Package content handles campaign message text: the {{variable}} template
// language, rendering, SMS encoding and unit counting, and content
// validation (ARCHITECTURE §8–9; DECISIONS D-07).
//
// Everything here is pure: no database, no clock, no network.
package content

import (
	"fmt"
	"regexp"
	"strings"
)

// Channel is a delivery channel. The values match the channel column in the
// database.
type Channel string

const (
	SMS   Channel = "sms"
	Email Channel = "email"
)

// Template variables a message may use. Anything else is rejected, so a model
// cannot invent a variable that the renderer would have to guess.
const (
	VarFirstName = "first_name"
	VarLastName  = "last_name"
	VarCity      = "city"
)

// Variables lists the whitelisted variable names.
var Variables = []string{VarFirstName, VarLastName, VarCity}

func isVariable(name string) bool {
	for _, v := range Variables {
		if v == name {
			return true
		}
	}
	return false
}

// Severity of a validation Issue. Errors block approval; warnings are shown
// to the user but do not.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Issue codes. They are stable: the LLM repair loop sends them back to the
// model and the UI may key messages on them.
const (
	CodeUnclosedPlaceholder   = "unclosed_placeholder"
	CodeStrayClosingBraces    = "stray_closing_braces"
	CodeEmptyPlaceholder      = "empty_placeholder"
	CodeInvalidPlaceholder    = "invalid_placeholder"
	CodeUnknownVariable       = "unknown_variable"
	CodeUnresolvedPlaceholder = "unresolved_placeholder"
	CodeSMSEmpty              = "sms_empty"
	CodeSMSTooLong            = "sms_too_long"
	CodeSMSMayExceed          = "sms_may_exceed_ucs2_limit"
	CodeSubjectEmpty          = "subject_empty"
	CodeSubjectTooLong        = "subject_too_long"
	CodeSubjectMayExceed      = "subject_may_exceed_limit"
	CodeSubjectControlChars   = "subject_control_characters"
	CodeBodyEmpty             = "body_empty"
	CodeURLNotInBrief         = "url_not_in_brief"
	CodeCouponNotInBrief      = "coupon_not_in_brief"          // explicit "kupon/kod: X" with X not in the brief
	CodePossibleCouponInBrief = "possible_coupon_not_in_brief" // letter+digit token that looks like a code (warning)
	CodeTypographicUCS2       = "sms_typographic_forces_ucs2"
)

// Field names used in Issue.Field.
const (
	FieldSMSBody      = "sms_body"
	FieldEmailSubject = "email_subject"
	FieldEmailBody    = "email_body"
)

// Issue is one validation finding about one message field.
type Issue struct {
	Field    string   `json:"field"`
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
}

func (i Issue) String() string {
	return fmt.Sprintf("%s: %s (%s, %s)", i.Field, i.Message, i.Code, i.Severity)
}

// HasErrors reports whether any issue is an error (warnings do not count).
func HasErrors(issues []Issue) bool {
	for _, i := range issues {
		if i.Severity == SeverityError {
			return true
		}
	}
	return false
}

// Part is a piece of a template: literal Text, or a Var reference.
// Exactly one of the two is set.
type Part struct {
	Text string
	Var  string
}

// Template is a parsed message with whitelisted variables.
type Template struct {
	Parts []Part
}

var variableNameRE = regexp.MustCompile(`^[a-z_]+$`)

// Parse reads a template. Variables are written {{name}} (spaces inside the
// braces are allowed). A single "{" or "}" is ordinary text. Parse reports
// every problem it finds and returns a nil Template when there is any, so an
// unparsed template can never be rendered. field names the message field in
// the returned issues.
func Parse(field, src string) (*Template, []Issue) {
	var (
		parts  []Part
		issues []Issue
		text   strings.Builder
	)
	bad := func(code, format string, args ...any) {
		issues = append(issues, Issue{Field: field, Code: code, Severity: SeverityError, Message: fmt.Sprintf(format, args...)})
	}
	flush := func() {
		if text.Len() > 0 {
			parts = append(parts, Part{Text: text.String()})
			text.Reset()
		}
	}
	// addText appends literal text, flagging a closing "}}" with no opener.
	addText := func(s string) {
		if strings.Contains(s, "}}") {
			bad(CodeStrayClosingBraces, "eşleşen \"{{\" olmadan \"}}\" var")
		}
		text.WriteString(s)
	}

	rest := src
	for {
		open := strings.Index(rest, "{{")
		if open < 0 {
			addText(rest)
			break
		}
		addText(rest[:open])
		after := rest[open+2:]
		end := strings.Index(after, "}}")
		if end < 0 {
			bad(CodeUnclosedPlaceholder, "\"{{\" hiç \"}}\" ile kapatılmamış")
			text.WriteString(rest[open:])
			break
		}
		name := strings.Trim(after[:end], " ")
		switch {
		case name == "":
			bad(CodeEmptyPlaceholder, "boş değişken \"{{}}\"")
		case !variableNameRE.MatchString(name):
			bad(CodeInvalidPlaceholder, "%q geçerli bir değişken değil; {{first_name}} gibi bir ad kullanın", "{{"+after[:end]+"}}")
		case !isVariable(name):
			bad(CodeUnknownVariable, "%q değişkenine izin verilmiyor; şunlardan birini kullanın: %s", name, strings.Join(Variables, ", "))
		default:
			flush()
			parts = append(parts, Part{Var: name})
		}
		rest = after[end+2:]
	}
	flush()
	if len(issues) > 0 {
		return nil, issues
	}
	return &Template{Parts: parts}, nil
}

// staticText returns the literal text of the template with variables
// replaced by a separator, so scans for URLs or codes never glue text on
// either side of a variable together.
func (t *Template) staticText() string {
	var b strings.Builder
	for _, p := range t.Parts {
		if p.Var != "" {
			b.WriteByte(' ')
			continue
		}
		b.WriteString(p.Text)
	}
	return b.String()
}

// varCounts returns how many times each variable occurs.
func (t *Template) varCounts() map[string]int {
	counts := map[string]int{}
	for _, p := range t.Parts {
		if p.Var != "" {
			counts[p.Var]++
		}
	}
	return counts
}

// literal returns only the literal text, with variables dropped.
func (t *Template) literal() string {
	var b strings.Builder
	for _, p := range t.Parts {
		b.WriteString(p.Text)
	}
	return b.String()
}
