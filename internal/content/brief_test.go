package content

import (
	"reflect"
	"strings"
	"testing"
)

const briefText = "Sepet hatırlatması. Link: https://shop.example.com/sepet ve ana sayfa www.magaza.example.org " +
	"Kupon: SEPET300 Destek: destek@sirket.example.com"

func briefCodes(body string) []string {
	return codesOf(ValidateSMS(body, Options{Brief: briefText}))
}

// TestURLs pins which links are accepted and which are not. The cases marked
// "limit" document what the check deliberately does not detect.
func TestURLs(t *testing.T) {
	tests := []struct {
		name string
		text string
		want []string
	}{
		// allowed by the brief
		{"exact link", "Gör: https://shop.example.com/sepet", nil},
		{"scheme and www are ignored", "Gör: http://www.shop.example.com/sepet", nil},
		{"case is ignored", "Gör: HTTPS://Shop.Example.COM/Sepet", nil},
		{"trailing slash", "Gör: shop.example.com/sepet/", nil},
		{"trailing punctuation", "Gör shop.example.com/sepet.", nil},
		{"query string is allowed", "Gör: shop.example.com/sepet?utm_source=sms&utm_campaign=x", nil},
		{"fragment is allowed", "Gör: shop.example.com/sepet#odeme", nil},
		{"host-only brief link allows any path", "Gör: www.magaza.example.org/urun/123", nil},
		{"host-only brief link allows the host", "Gör: magaza.example.org", nil},

		// not allowed
		{"deeper path than the brief link", "Gör: shop.example.com/sepet/baska", []string{CodeURLNotInBrief}},
		{"other path on the same host", "Gör: shop.example.com/baska", []string{CodeURLNotInBrief}},
		{"host of a path link alone", "Gör: shop.example.com", []string{CodeURLNotInBrief}},
		{"subdomain of an allowed host", "Gör: https://evil.magaza.example.org/x", []string{CodeURLNotInBrief}},
		{"allowed host as a prefix of another", "Gör: https://shop.example.com.evil.net/sepet", []string{CodeURLNotInBrief}},
		{"user-info trick", "Gör: https://shop.example.com@evil.net/sepet", []string{CodeURLNotInBrief}},
		{"scheme link with any ending", "Gör: https://evil.ru/x", []string{CodeURLNotInBrief}},
		{"www link with any ending", "Gör: www.evil.ru", []string{CodeURLNotInBrief}},
		{"http scheme with port", "Gör: http://evil.example.net:8080/a", []string{CodeURLNotInBrief}},
		{"bare domain with a listed ending", "Gör: evil.example.net", []string{CodeURLNotInBrief}},
		{"bare domain with a path", "Gör: evil.com/odeme", []string{CodeURLNotInBrief}},
		{"short link", "Gör: bit.ly/abc", []string{CodeURLNotInBrief}},
		{"two bad links, one error each", "https://a.example.net ve https://b.example.net", []string{CodeURLNotInBrief, CodeURLNotInBrief}},
		{"same bad link twice, one error", "https://a.example.net ve a.example.net/", []string{CodeURLNotInBrief}},

		// e-mail addresses are not links
		{"e-mail address from the brief", "Yaz: destek@sirket.example.com", nil},
		{"e-mail address not in the brief", "Yaz: bilgi@baska.example.net", nil},
		{"e-mail with a subdomain and plus", "Yaz: ayse+kampanya@mail.baska.example.net", nil},
		{"link next to an e-mail", "Yaz: bilgi@baska.example.net veya evil.example.net", []string{CodeURLNotInBrief}},

		// not links
		{"decimal number", "Puan 3.5 oldu", nil},
		{"abbreviation", "Sn.Ayşe Hanım", nil},
		{"sentence without a space", "Sepetin seni bekliyor.Sepetin", nil},

		// limits: documented, not detected
		{"limit: ending not in the list, no scheme", "Gör: evil.ru", nil},
		{"limit: ending not in the list, with path", "Gör: evil.cc/x", nil},
		{"limit: obfuscated dot", "Gör: evil[.]com", nil},
		{"limit: spaces in the domain", "Gör: www . evil . com", nil},
		{"limit: scheme obfuscated", "Gör: hxxp://evil.ru", nil},
		{"limit: built from a variable", "Gör: {{city}}.com", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := briefCodes(tt.text); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("codes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestURLs_EmailAndSubjectAreScannedToo(t *testing.T) {
	opts := Options{Brief: briefText}
	if got := codesOf(ValidateEmail("Bak: evil.example.net", "gövde", opts)); !reflect.DeepEqual(got, []string{CodeURLNotInBrief}) {
		t.Errorf("subject: %v", got)
	}
	if got := codesOf(ValidateEmail("Konu", "Bak: https://evil.ru/x", opts)); !reflect.DeepEqual(got, []string{CodeURLNotInBrief}) {
		t.Errorf("body: %v", got)
	}
	if got := codesOf(ValidateEmail("Konu", "Bak: https://shop.example.com/sepet?u=1", opts)); got != nil {
		t.Errorf("allowed link in body: %v", got)
	}
}

// TestCoupons: explicit codes are errors, look-alikes are warnings, and
// ordinary tokens are left alone.
func TestCoupons(t *testing.T) {
	const (
		E = CodeCouponNotInBrief
		W = CodePossibleCouponInBrief
	)
	tests := []struct {
		name string
		text string
		want []string
	}{
		// explicit and in the brief
		{"explicit code from the brief", "Kupon: SEPET300", nil},
		{"explicit code, other case in message", "kupon kodu: sepet300", nil}, // lower case: not an explicit code
		{"explicit, marker 'kod'", "Kod SEPET300 ile", nil},
		{"explicit, marker with quote", `Kodu "SEPET300" gir`, nil},

		// explicit and NOT in the brief: error
		{"explicit code not in the brief", "Kod: INDIRIM50", []string{E}},
		{"whole code, not substring: SEPET30 vs SEPET300", "Kod: SEPET30", []string{E}},
		{"brief code is not a prefix match either", "Kod: SEPET3", []string{E}},
		{"letters only after marker", "kupon kodu: HOSGELDIN", []string{E}},
		{"digits only after marker", "kod: 123456", []string{E}},
		{"short explicit code", "Kod: YAZ", []string{E}},
		{"hyphenated explicit code", "kupon: YAZ-2026", []string{E}},
		{"marker kodunuz", "Kodunuz: BAHAR25", []string{E}},
		{"marker kodun", "Kodun: BAHAR25", []string{E}},
		{"marker code", "Use code SAVE20 today", []string{E}},
		{"marker coupon", "Your coupon: SAVE20", []string{E}},
		{"marker kupon with equals", "kupon=BAHAR25", []string{E}},
		{"two explicit codes, one error each", "Kod: AAA111 ve kod: BBB222", []string{E, E}},
		{"same code twice, one error", "Kod: AAA111 ve kod: AAA111", []string{E}},

		// not explicit codes
		{"marker followed by a lower-case word", "Kod kullanarak indirim", nil},
		{"marker in a longer word", "Kodlama KAMPI başladı", nil},
		{"kuponlar is not a marker", "Kuponlarınız SEPETTE", nil},
		{"promosyon is not a marker", "promosyon ÜRÜNLER", nil},
		{"marker then punctuation then word", "Kod yok. SEPET sizi bekliyor", nil},
		{"upper-case word without a marker", "HOSGELDIN", nil},
		{"shouted sentence", "SEPETİN SENİ BEKLİYOR", nil},

		// ordinary expressions that must never be flagged
		{"price", "Sadece 100TL", nil},
		{"big price", "1000000TL ödül", nil},
		{"data", "50GB internet", nil},
		{"megapixel", "12MP kamera", nil},
		{"store name", "A101 mağazasında", nil},
		{"short mixed", "B2B ve 5G ve 4G", nil},
		{"three letters and digits", "SMS160 ve YAZ2026", nil},
		{"iban-like", "TR12345678", nil},
		{"mixed case product", "iPhone15 Pro", nil},
		{"percent", "%30 indirim 2026'da", nil},
		{"phone-like", "0850 123 45 67", nil},
		{"date", "10-12-2026 tarihine kadar", nil},
		{"lower-case code-like", "sepet30 kuponu", nil},

		// look-alike codes: warning only
		{"look-alike not in brief", "SEPET30 ile indirim", []string{W}},
		{"look-alike with hyphen", "BAHAR-2026 fırsatı", []string{W}},
		{"look-alike, Turkish letters", "ŞUBAT2026 fırsatı", []string{W}},
		{"look-alike that is in the brief", "SEPET300 ile indirim", nil},
		{"look-alike in brief, other case", "sepet300 ile", nil},
		{"explicit code is not reported twice", "Kod: SEPET30", []string{E}},

		// limits: documented, not detected
		{"limit: lower-case code after marker", "Kod: sepet30", nil},
		{"limit: code split by a space", "Kod: BAHAR 25", []string{E}}, // only "BAHAR" is read as the code
		{"limit: first word of a split code is in the brief", "Kod: SEPET 30", nil},
		{"limit: marker not in the list", "İndirim anahtarı: SEPET30X1", []string{W}},
		{"limit: more than 20 characters", "Kod: ABCDEFGHIJKLMNOPQRSTU", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := briefCodes(tt.text); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("codes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestCoupons_Severity(t *testing.T) {
	explicit := ValidateSMS("Kod: INDIRIM50", Options{Brief: "x"})
	if len(explicit) != 1 || explicit[0].Severity != SeverityError {
		t.Errorf("explicit code must be an error: %v", explicit)
	}
	lookalike := ValidateSMS("SEPET30 ile", Options{Brief: "x"})
	if len(lookalike) != 1 || lookalike[0].Severity != SeverityWarning || HasErrors(lookalike) {
		t.Errorf("look-alike must be a warning only: %v", lookalike)
	}
}

// ── typographic punctuation ──────────────────────────────────────────────────

func TestTypographicWarning(t *testing.T) {
	tests := []struct {
		name       string
		text       string
		want       []string
		mentioning []string
	}{
		{"plain text", "Sepetin seni bekliyor", nil, nil},
		{"right single quote", "Sepetin seni bekliyor’", []string{CodeTypographicUCS2}, []string{"U+2019", `"'"`}},
		{"ellipsis", "Sepetin seni bekliyor…", []string{CodeTypographicUCS2}, []string{"U+2026", `"..."`}},
		{"en dash", "Sepet – %30 indirim", []string{CodeTypographicUCS2}, []string{"U+2013"}},
		{"em dash", "Sepet — indirim", []string{CodeTypographicUCS2}, []string{"U+2014"}},
		{"curly double quotes", "“Sepetin” seni bekliyor", []string{CodeTypographicUCS2}, []string{"U+201C", "U+201D"}},
		{"guillemets", "«Sepetin» seni bekliyor", []string{CodeTypographicUCS2}, []string{"U+00AB", "U+00BB"}},
		{"no-break space", "100 TL indirim", []string{CodeTypographicUCS2}, []string{"U+00A0"}},
		{"each character is named once", "a’b’c…d…", []string{CodeTypographicUCS2}, []string{"U+2019", "U+2026"}},
		{"already UCS-2 because of ş: no warning", "Sepetin şimdi seni bekliyor’", nil, nil},
		{"already UCS-2 because of an emoji: no warning", "Sepetin 😀 seni bekliyor…", nil, nil},
		{"ASCII apostrophe and hyphen are fine", "Sepet'in seni bekliyor - indirim...", nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := ValidateSMS(tt.text, Options{})
			if got := codesOf(issues); !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("codes = %v, want %v (%v)", got, tt.want, issues)
			}
			for _, issue := range issues {
				if issue.Severity != SeverityWarning || HasErrors(issues) {
					t.Errorf("must be a warning: %v", issue)
				}
				for _, sub := range tt.mentioning {
					if !strings.Contains(issue.Message, sub) {
						t.Errorf("message %q does not mention %s", issue.Message, sub)
					}
				}
			}
		})
	}
	// once per character, however often it occurs
	issues := ValidateSMS("a’b’c’", Options{})
	if len(issues) != 1 || strings.Count(issues[0].Message, "U+2019") != 1 {
		t.Errorf("issues = %v", issues)
	}
}

func TestTypographicWarning_ChangesTheLimit(t *testing.T) {
	// The reason for the warning: with ’ the text is UCS-2 and 71 units is
	// too long, without it the same text is GSM-7 and fits easily.
	withCurly := strings.Repeat("a", 70) + "’"
	plain := strings.Repeat("a", 70) + "'"
	if got := codesOf(ValidateSMS(withCurly, Options{})); !reflect.DeepEqual(got, []string{CodeSMSTooLong, CodeTypographicUCS2}) {
		t.Errorf("curly: %v", got)
	}
	// The plain version is GSM-7 (71 units, limit 160): at most the
	// "could be UCS-2 for some recipients" warning, never an error.
	if issues := ValidateSMS(plain, Options{}); HasErrors(issues) {
		t.Errorf("plain: %v", issues)
	}
}

// ── GSM-7 extension characters in the length estimate ────────────────────────

func TestExtensionCharacters(t *testing.T) {
	opts := Options{MaxValueLen: map[string]int{"first_name": 12}}

	// Fixed text: extension characters cost two units, and the template
	// check counts them.
	if issues := ValidateSMS(strings.Repeat("[", 80), opts); HasErrors(issues) {
		t.Errorf("80 extension chars = 160 units must fit: %v", issues)
	}
	if got := codesOf(ValidateSMS(strings.Repeat("[", 81), opts)); !reflect.DeepEqual(got, []string{CodeSMSTooLong}) {
		t.Errorf("81 extension chars = 162 units must not fit: %v", got)
	}

	// Values: the estimate counts one unit per character, because it cannot
	// know which characters customers have. A value full of extension
	// characters therefore passes the template check and is only caught by
	// the exact check on the rendered text. This is a known limit; the exact
	// check is what protects the send.
	tpl := strings.Repeat("a", 140) + "{{first_name}}"
	if HasErrors(ValidateSMS(tpl, opts)) {
		t.Fatalf("template check unexpectedly rejects: %v", ValidateSMS(tpl, opts))
	}
	parsed := mustParse(t, tpl)
	text, err := Render(parsed, Values{FirstName: strings.Repeat("[", 12)})
	if err != nil {
		t.Fatal(err)
	}
	m, issues := ValidateRenderedSMS(text)
	if m.Encoding != GSM7 || m.Units != 164 {
		t.Errorf("rendered measurement = %+v, want GSM7/164", m)
	}
	if got := codesOf(issues); !reflect.DeepEqual(got, []string{CodeSMSTooLong}) {
		t.Errorf("rendered issues = %v", got)
	}
}
