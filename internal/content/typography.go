package content

import (
	"fmt"
	"strings"
)

// typographic maps punctuation that language models and word processors
// produce, and that GSM-7 lacks, to the plain character that does exist in
// GSM-7. A single one of them silently turns the whole SMS into UCS-2, which
// cuts the limit from 160 to 70 units.
var typographic = map[rune]string{
	'‘': "'",   // ‘
	'’': "'",   // ’
	'‚': ",",   // ‚
	'“': `"`,   // “
	'”': `"`,   // ”
	'„': `"`,   // „
	'‹': "<",   // ‹
	'›': ">",   // ›
	'«': `"`,   // «
	'»': `"`,   // »
	'–': "-",   // – en dash
	'—': "-",   // — em dash
	'−': "-",   // − minus sign
	'…': "...", // …
	' ': " ",   // no-break space
}

// typographicIssues warns when fixed SMS text contains typographic
// punctuation that is the reason the message cannot be GSM-7: the text
// would be GSM-7 if those characters were replaced by their plain forms.
// Text that is UCS-2 for another reason (ş, ğ, an emoji…) gets no warning,
// because replacing the punctuation would not change anything.
//
// The warning names every offending character with its code point, so the
// author (or the model in a repair round) knows exactly what to change.
func typographicIssues(fixed string) []Issue {
	var found []rune
	seen := map[rune]bool{}
	for _, r := range fixed {
		if _, ok := typographic[r]; ok && !seen[r] {
			seen[r] = true
			found = append(found, r)
		}
	}
	if len(found) == 0 {
		return nil
	}
	plain := strings.Map(func(r rune) rune {
		if s, ok := typographic[r]; ok {
			return []rune(s)[0]
		}
		return r
	}, fixed)
	if _, ok := gsmCompatible(plain); !ok {
		return nil
	}
	parts := make([]string, len(found))
	for i, r := range found {
		if r == '\u00a0' {
			parts[i] = "bölünmez boşluk yerine normal boşluk"
			continue
		}
		parts[i] = fmt.Sprintf("%q yerine %q", string(r), typographic[r])
	}
	return []Issue{issue(FieldSMSBody, CodeTypographicUCS2, SeverityWarning,
		"Bu işaretler sınırı %d karakterden %d karaktere düşürüyor; şöyle değiştirin: %s.",
		GSM7Limit, UCS2Limit, strings.Join(parts, ", "))}
}
