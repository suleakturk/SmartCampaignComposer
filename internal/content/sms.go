package content

import "unicode/utf16"

// Encoding of an SMS. The values match deliveries.sms_encoding.
type Encoding string

const (
	GSM7 Encoding = "GSM7"
	UCS2 Encoding = "UCS2"
)

// Single-segment limits (D-07). A message longer than its limit would be
// split into several segments and billed as several messages.
const (
	GSM7Limit = 160
	UCS2Limit = 70
)

// Limit returns the single-segment limit for the encoding.
func (e Encoding) Limit() int {
	if e == UCS2 {
		return UCS2Limit
	}
	return GSM7Limit
}

// gsmBasic is the GSM 03.38 default alphabet: one unit per character.
// The escape code (0x1B) is not a character. Note that lower-case ç, and the
// Turkish ş, ğ, ı, İ are not in it, while ü, ö, Ç, Ü, Ö are.
const gsmBasic = "@£$¥èéùìòÇ\nØø\rÅå" +
	"Δ_ΦΓΛΩΠΨΣΘΞ" + "ÆæßÉ" +
	" !\"#¤%&'()*+,-./0123456789:;<=>?" +
	"¡ABCDEFGHIJKLMNOPQRSTUVWXYZÄÖÑÜ§" +
	"¿abcdefghijklmnopqrstuvwxyzäöñüà"

// gsmExtension characters are sent as escape + character: two units each.
// The list is the GSM 03.38 extension table: ^ { } \ [ ~ ] | € and form feed.
const gsmExtension = "\f^{}\\[~]|€"

var (
	gsmBasicSet = runeSet(gsmBasic)
	gsmExtSet   = runeSet(gsmExtension)
)

func runeSet(s string) map[rune]struct{} {
	m := make(map[rune]struct{}, len(s))
	for _, r := range s {
		m[r] = struct{}{}
	}
	return m
}

// Measurement is the encoding and size of one SMS text.
type Measurement struct {
	Encoding Encoding
	Units    int
}

// Limit is the single-segment limit for the measured encoding.
func (m Measurement) Limit() int { return m.Encoding.Limit() }

// Fits reports whether the text is one segment.
func (m Measurement) Fits() bool { return m.Units <= m.Limit() }

// Measure picks the encoding and counts units for a text.
//
// If every character is in the GSM-7 basic or extension table, the text is
// GSM-7: basic characters cost 1 unit, extension characters 2. A single other
// character (ş, ğ, ı, İ, ç, an emoji…) makes the whole message UCS-2, where
// the size is the number of UTF-16 code units (an emoji outside the Basic
// Multilingual Plane costs 2). National language shift tables are not used.
func Measure(s string) Measurement {
	units := 0
	gsm := true
	for _, r := range s {
		if _, ok := gsmBasicSet[r]; ok {
			units++
		} else if _, ok := gsmExtSet[r]; ok {
			units += 2
		} else {
			gsm = false
			break
		}
	}
	if gsm {
		return Measurement{Encoding: GSM7, Units: units}
	}
	return Measurement{Encoding: UCS2, Units: ucs2Units(s)}
}

func ucs2Units(s string) int { return len(utf16.Encode([]rune(s))) }

// gsmCompatible reports whether every character of s is GSM-7 encodable, and
// the GSM-7 units it would take if so.
func gsmCompatible(s string) (units int, ok bool) {
	for _, r := range s {
		if _, in := gsmBasicSet[r]; in {
			units++
		} else if _, in := gsmExtSet[r]; in {
			units += 2
		} else {
			return 0, false
		}
	}
	return units, true
}
