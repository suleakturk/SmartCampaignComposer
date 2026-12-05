package content

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Checks that links and coupon codes in a message come from the campaign
// brief, so a model cannot invent a URL or a discount code. They run on the
// fixed text of a template (variables are replaced by a space) and are a
// safety net against hallucination, not a security boundary: see the stated
// limits on each check.

// ── URLs ─────────────────────────────────────────────────────────────────────
//
// Three kinds of text are recognised, in this order:
//
//  1. Links with a scheme (http:// or https://) or starting with "www.".
//     These are always detected, whatever the domain ends with.
//  2. E-mail addresses. They are not links and are removed before step 3.
//     (Which e-mail addresses a message may mention is not checked.)
//  3. Bare domains (no scheme, no www) that end with one of bareTLDs. This is
//     a best-effort list: a bare domain with another ending ("evil.ru"), a
//     disguised one ("evil[.]com", "evil . com") or one assembled from a
//     variable ("{{city}}.com") is NOT detected.
//
// A link is allowed when the brief contains the same link. Comparison ignores
// case, the scheme, a leading "www.", a trailing "/" and trailing punctuation.
// What a brief link allows:
//   - a link that names only a host ("shop.example.com") allows any path on
//     exactly that host (not its subdomains, not other hosts);
//   - a link with a path ("shop.example.com/sepet") allows exactly that path,
//     with or without a query string or fragment (tracking parameters), but
//     not other paths and not deeper paths ("/sepet/baska").

var (
	schemeURLRE = regexp.MustCompile(`(?i)(?:https?://|\bwww\.)[^\s<>"'()\[\]]+`)
	emailRE     = regexp.MustCompile(`[^\s@<>"'()\[\]]+@[^\s@<>"'()\[\]]+\.[^\s@<>"'()\[\]]+`)
	bareTLDs    = `com|net|org|io|co|tr|app|info|biz|shop|store|link|ly|me|xyz|online|site|dev|ai|edu|gov`
	bareURLRE   = regexp.MustCompile(`(?i)\b[a-z0-9](?:[a-z0-9-]*[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)*` +
		`\.(?:` + bareTLDs + `)\b(?:/[^\s<>"'()\[\]]*)?`)
)

// findURLs returns the links in text, as written.
func findURLs(text string) []string {
	var out []string
	rest := schemeURLRE.ReplaceAllStringFunc(text, func(m string) string {
		out = append(out, m)
		return " "
	})
	rest = emailRE.ReplaceAllString(rest, " ")
	return append(out, bareURLRE.FindAllString(rest, -1)...)
}

// link is a normalised URL: host and path (no scheme, no query, no fragment,
// no trailing "/"). An empty path means the URL names only a host.
type link struct{ host, path string }

func parseLink(u string) link {
	u = strings.ToLower(strings.TrimRight(u, ".,;:!?"))
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	u = strings.TrimPrefix(u, "www.")
	if i := strings.IndexAny(u, "?#"); i >= 0 {
		u = u[:i]
	}
	u = strings.TrimRight(u, "/")
	host, path, _ := strings.Cut(u, "/")
	return link{host: host, path: path}
}

func linkAllowed(u link, brief []link) bool {
	for _, b := range brief {
		if b.host != u.host {
			continue
		}
		if b.path == "" || b.path == u.path {
			return true
		}
	}
	return false
}

// ── Coupon codes ─────────────────────────────────────────────────────────────
//
// Explicit codes are checked strictly: a code written right after a marker
// word ("kupon: SEPET30", "kod SEPET30", "promo code: X") must appear in the
// brief as a whole code. The marker words are exactly the ones in
// couponMarkers; a marker may be followed by "kodu", "kodun", "kodunuz" or
// "code", then ":" or "=" or whitespace, then the code. A code is 3–20
// characters of upper-case letters, digits and "-", with no lower-case letter.
//
// Other tokens that merely look like codes (at least 4 letters and 2 digits,
// all upper case, e.g. "SEPET30") produce a warning, not an error, when they
// are not in the brief. Common non-codes are deliberately not matched:
// "100TL", "50GB", "A101", "B2B", "5G", "SMS160", a shouted "SEPETİN".
// Codes that are written in lower case, split by a space ("SEPET 30"), shorter
// than 3 characters, or without a marker and with fewer than 4 letters or
// 2 digits are NOT detected.

var couponMarkers = `kupon|kuponu|kuponunuz|kod|kodu|kodun|kodunuz|code|coupon|promokod|promokodu`

var couponMarkerRE = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:` + couponMarkers + `)` +
	`(?:\s+(?:kodu|kodun|kodunuz|code))?` +
	`(?:\s*[:=]\s*|\s+)["'‘“(\[]?([\p{L}\p{N}][\p{L}\p{N}-]*)`)

// tokens splits text into runs of letters, digits and "-".
func tokens(s string) []string {
	f := strings.FieldsFunc(s, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-'
	})
	out := f[:0]
	for _, t := range f {
		if t = strings.Trim(t, "-"); t != "" {
			out = append(out, t)
		}
	}
	return out
}

// explicitCodes returns codes written right after a marker word.
func explicitCodes(text string) []string {
	var out []string
	for _, m := range couponMarkerRE.FindAllStringSubmatch(text, -1) {
		code := strings.Trim(m[1], "-")
		if n := utf8.RuneCountInString(code); n < 3 || n > 20 {
			continue
		}
		if strings.ContainsFunc(code, unicode.IsLower) {
			continue
		}
		out = append(out, code)
	}
	return out
}

// lookalikeCodes returns upper-case tokens with at least 4 letters and 2
// digits (and at most 20 characters).
func lookalikeCodes(text string) []string {
	var out []string
	for _, t := range tokens(text) {
		if utf8.RuneCountInString(t) > 20 {
			continue
		}
		letters, digits, ok := 0, 0, true
		for _, r := range t {
			switch {
			case unicode.IsDigit(r):
				digits++
			case unicode.IsLetter(r) && unicode.IsUpper(r):
				letters++
			case r == '-':
			default:
				ok = false
			}
		}
		if ok && letters >= 4 && digits >= 2 {
			out = append(out, t)
		}
	}
	return out
}

// ── The check ────────────────────────────────────────────────────────────────

func briefIssues(field string, t *Template, brief string) []Issue {
	text := t.staticText()
	var issues []Issue

	var briefLinks []link
	for _, u := range findURLs(brief) {
		briefLinks = append(briefLinks, parseLink(u))
	}
	seen := map[link]bool{}
	for _, u := range findURLs(text) {
		l := parseLink(u)
		if seen[l] {
			continue
		}
		seen[l] = true
		if !linkAllowed(l, briefLinks) {
			issues = append(issues, issue(field, CodeURLNotInBrief, SeverityError,
				"URL %q is not in the campaign brief; links must come from the brief", strings.TrimRight(u, ".,;:!?")))
		}
	}

	briefTokens := map[string]bool{}
	for _, tok := range tokens(brief) {
		briefTokens[strings.ToUpper(tok)] = true
	}
	flagged := map[string]bool{}
	for _, code := range explicitCodes(text) {
		if flagged[code] || briefTokens[strings.ToUpper(code)] {
			continue
		}
		flagged[code] = true
		issues = append(issues, issue(field, CodeCouponNotInBrief, SeverityError,
			"coupon code %q is not in the campaign brief; codes must come from the brief", code))
	}
	for _, code := range lookalikeCodes(text) {
		if flagged[code] || briefTokens[strings.ToUpper(code)] {
			continue
		}
		flagged[code] = true
		issues = append(issues, issue(field, CodePossibleCouponInBrief, SeverityWarning,
			"%q looks like a coupon code and is not in the campaign brief; remove it unless it is a real code from the brief", code))
	}
	return issues
}
