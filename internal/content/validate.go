package content

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SubjectLimit is the maximum e-mail subject length in characters (runes),
// measured after rendering. It matches the CHECK on deliveries.subject.
const SubjectLimit = 80

// DefaultMaxValueLen is the assumed longest value of a variable, in UTF-16
// units, when Options.MaxValueLen has no entry for it.
const DefaultMaxValueLen = 30

// Options configure template validation.
type Options struct {
	// Brief is the campaign brief. A URL or coupon code in the message must
	// also appear in the brief, so the model cannot invent one.
	Brief string
	// MaxValueLen holds the longest value of each variable in the audience,
	// in UTF-16 units (characters for the subject). Used for the worst-case
	// length estimate. Missing entries use DefaultMaxValueLen.
	MaxValueLen map[string]int
}

func (o Options) maxLen(variable string) int {
	if n, ok := o.MaxValueLen[variable]; ok {
		return n
	}
	return DefaultMaxValueLen
}

func issue(field, code string, sev Severity, format string, args ...any) Issue {
	return Issue{Field: field, Code: code, Severity: sev, Message: fmt.Sprintf(format, args...)}
}

// ValidateSMS validates an SMS template (before rendering).
//
// Length is judged by the worst case over the audience (D-07):
//   - If the fixed text itself needs UCS-2, the message is certainly UCS-2
//     and a longest-possible rendering over 70 units is an error.
//   - If the fixed text is GSM-7 compatible, a longest-possible rendering
//     over 160 units is an error, and one over 70 units is a warning only:
//     it matters just for recipients whose data forces UCS-2.
//
// The exact, per-recipient decision is made on the rendered text
// (ValidateRenderedSMS) at preview and approval.
func ValidateSMS(body string, opts Options) []Issue {
	t, issues := Parse(FieldSMSBody, body)
	if t == nil {
		return issues
	}
	if strings.TrimSpace(body) == "" {
		return append(issues, issue(FieldSMSBody, CodeSMSEmpty, SeverityError, "SMS text is empty"))
	}

	varUnits := 0
	for name, n := range t.varCounts() {
		varUnits += n * opts.maxLen(name)
	}
	fixed := t.literal()
	ucs2 := ucs2Units(fixed) + varUnits
	if gsmUnits, ok := gsmCompatible(fixed); ok {
		gsm := gsmUnits + varUnits
		switch {
		case gsm > GSM7Limit:
			issues = append(issues, issue(FieldSMSBody, CodeSMSTooLong, SeverityError,
				"SMS can reach %d units in GSM-7 for the longest values, limit is %d", gsm, GSM7Limit))
		case ucs2 > UCS2Limit:
			issues = append(issues, issue(FieldSMSBody, CodeSMSMayExceed, SeverityWarning,
				"SMS fits in GSM-7 (%d/%d units at most), but would reach %d units in UCS-2 (limit %d) for recipients whose name or city has characters such as ş, ğ or ı",
				gsm, GSM7Limit, ucs2, UCS2Limit))
		}
	} else if ucs2 > UCS2Limit {
		issues = append(issues, issue(FieldSMSBody, CodeSMSTooLong, SeverityError,
			"SMS uses UCS-2 (the fixed text has characters outside GSM-7) and can reach %d units for the longest values, limit is %d", ucs2, UCS2Limit))
	}
	issues = append(issues, typographicIssues(fixed)...)
	return append(issues, briefIssues(FieldSMSBody, t, opts.Brief)...)
}

// ValidateEmail validates an e-mail subject and body template (before
// rendering). The subject limit is judged like the SMS limit: a fixed text
// over the limit is an error, a longest-possible rendering over it a warning.
func ValidateEmail(subject, body string, opts Options) []Issue {
	var issues []Issue

	st, subjectIssues := Parse(FieldEmailSubject, subject)
	issues = append(issues, subjectIssues...)
	if st != nil {
		if strings.TrimSpace(subject) == "" {
			issues = append(issues, issue(FieldEmailSubject, CodeSubjectEmpty, SeverityError, "e-mail subject is empty"))
		}
		if hasControl(subject) {
			issues = append(issues, issue(FieldEmailSubject, CodeSubjectControlChars, SeverityError, "e-mail subject cannot contain line breaks or control characters"))
		}
		fixed := utf8.RuneCountInString(st.literal())
		worst := fixed
		for name, n := range st.varCounts() {
			worst += n * opts.maxLen(name)
		}
		switch {
		case fixed > SubjectLimit:
			issues = append(issues, issue(FieldEmailSubject, CodeSubjectTooLong, SeverityError,
				"e-mail subject has %d characters, limit is %d", fixed, SubjectLimit))
		case worst > SubjectLimit:
			issues = append(issues, issue(FieldEmailSubject, CodeSubjectMayExceed, SeverityWarning,
				"e-mail subject can reach %d characters for the longest values, limit is %d", worst, SubjectLimit))
		}
		issues = append(issues, briefIssues(FieldEmailSubject, st, opts.Brief)...)
	}

	bt, bodyIssues := Parse(FieldEmailBody, body)
	issues = append(issues, bodyIssues...)
	if bt != nil {
		if strings.TrimSpace(body) == "" {
			issues = append(issues, issue(FieldEmailBody, CodeBodyEmpty, SeverityError, "e-mail body is empty"))
		}
		issues = append(issues, briefIssues(FieldEmailBody, bt, opts.Brief)...)
	}
	return issues
}

// ValidateRenderedSMS is the exact check on one recipient's final SMS text.
// The returned Measurement is what the delivery snapshot stores.
func ValidateRenderedSMS(text string) (Measurement, []Issue) {
	m := Measure(text)
	var issues []Issue
	if strings.TrimSpace(text) == "" {
		issues = append(issues, issue(FieldSMSBody, CodeSMSEmpty, SeverityError, "rendered SMS is empty"))
	}
	issues = append(issues, unresolved(FieldSMSBody, text)...)
	if !m.Fits() {
		issues = append(issues, issue(FieldSMSBody, CodeSMSTooLong, SeverityError,
			"rendered SMS is %d units in %s, limit is %d", m.Units, m.Encoding, m.Limit()))
	}
	return m, issues
}

// ValidateRenderedEmail is the exact check on one recipient's final e-mail.
func ValidateRenderedEmail(subject, body string) []Issue {
	var issues []Issue
	if strings.TrimSpace(subject) == "" {
		issues = append(issues, issue(FieldEmailSubject, CodeSubjectEmpty, SeverityError, "rendered e-mail subject is empty"))
	}
	if hasControl(subject) {
		issues = append(issues, issue(FieldEmailSubject, CodeSubjectControlChars, SeverityError, "rendered e-mail subject contains a line break or control character"))
	}
	if n := utf8.RuneCountInString(subject); n > SubjectLimit {
		issues = append(issues, issue(FieldEmailSubject, CodeSubjectTooLong, SeverityError,
			"rendered e-mail subject has %d characters, limit is %d", n, SubjectLimit))
	}
	issues = append(issues, unresolved(FieldEmailSubject, subject)...)
	if strings.TrimSpace(body) == "" {
		issues = append(issues, issue(FieldEmailBody, CodeBodyEmpty, SeverityError, "rendered e-mail body is empty"))
	}
	issues = append(issues, unresolved(FieldEmailBody, body)...)
	return issues
}

// unresolved flags "{{" or "}}" left in rendered text (a template that was
// not rendered, or a customer value that contains braces).
func unresolved(field, text string) []Issue {
	if strings.Contains(text, "{{") || strings.Contains(text, "}}") {
		return []Issue{issue(field, CodeUnresolvedPlaceholder, SeverityError, "rendered text still contains \"{{\" or \"}}\"")}
	}
	return nil
}

func hasControl(s string) bool {
	return strings.ContainsFunc(s, unicode.IsControl)
}
