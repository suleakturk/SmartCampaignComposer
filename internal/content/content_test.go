package content

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func codesOf(issues []Issue) []string {
	var out []string // nil when there are no issues, to compare with want == nil
	for _, is := range issues {
		out = append(out, is.Code)
	}
	return out
}

// ── template parser ──────────────────────────────────────────────────────────

func TestParse_Valid(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []Part
	}{
		{"plain text", "Merhaba dünya", []Part{{Text: "Merhaba dünya"}}},
		{"empty", "", nil},
		{"one variable", "{{first_name}}", []Part{{Var: "first_name"}}},
		{"variable in text", "Merhaba {{first_name}}!", []Part{{Text: "Merhaba "}, {Var: "first_name"}, {Text: "!"}}},
		{"spaces inside braces", "{{ city }}", []Part{{Var: "city"}}},
		{"adjacent variables", "{{first_name}}{{last_name}}", []Part{{Var: "first_name"}, {Var: "last_name"}}},
		{"repeated variable", "{{city}} {{city}}", []Part{{Var: "city"}, {Text: " "}, {Var: "city"}}},
		{"single braces are text", "{a} ve {b}", []Part{{Text: "{a} ve {b}"}}},
		{"single close brace is text", "a } b", []Part{{Text: "a } b"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, issues := Parse("f", tt.src)
			if len(issues) != 0 {
				t.Fatalf("issues: %v", issues)
			}
			if !reflect.DeepEqual(tpl.Parts, tt.want) {
				t.Errorf("parts = %#v, want %#v", tpl.Parts, tt.want)
			}
		})
	}
}

func TestParse_Invalid(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"unknown variable", "Merhaba {{email}}", []string{CodeUnknownVariable}},
		{"unclosed", "Merhaba {{first_name", []string{CodeUnclosedPlaceholder}},
		{"only opener", "{{", []string{CodeUnclosedPlaceholder}},
		{"stray close", "Merhaba first_name}}", []string{CodeStrayClosingBraces}},
		{"empty placeholder", "a {{}} b", []string{CodeEmptyPlaceholder}},
		{"blank placeholder", "a {{   }} b", []string{CodeEmptyPlaceholder}},
		{"triple braces", "{{{first_name}}}", []string{CodeInvalidPlaceholder}},
		{"upper case name", "{{First_Name}}", []string{CodeInvalidPlaceholder}},
		{"expression", "{{first_name | upper}}", []string{CodeInvalidPlaceholder}},
		{"digits in name", "{{name1}}", []string{CodeInvalidPlaceholder}},
		{"two problems", "{{email}} ve {{phone}}", []string{CodeUnknownVariable, CodeUnknownVariable}},
		{"good and bad", "{{first_name}} {{coupon}}", []string{CodeUnknownVariable}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tpl, issues := Parse("f", tt.src)
			if tpl != nil {
				t.Errorf("template returned despite issues")
			}
			if got := codesOf(issues); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("codes = %v, want %v (%v)", got, tt.want, issues)
			}
			for _, is := range issues {
				if is.Severity != SeverityError || is.Field != "f" {
					t.Errorf("issue = %+v", is)
				}
			}
		})
	}
}

// ── renderer ─────────────────────────────────────────────────────────────────

func mustParse(t *testing.T, src string) *Template {
	t.Helper()
	tpl, issues := Parse("f", src)
	if len(issues) != 0 {
		t.Fatalf("parse %q: %v", src, issues)
	}
	return tpl
}

func TestRender(t *testing.T) {
	v := Values{FirstName: "Ayşe", LastName: "Yılmaz", City: "İstanbul"}
	got, err := Render(mustParse(t, "Merhaba {{first_name}} {{ last_name }}, {{city}} için %30 indirim"), v)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Merhaba Ayşe Yılmaz, İstanbul için %30 indirim"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestRender_MissingValue(t *testing.T) {
	tpl := mustParse(t, "Merhaba {{first_name}}, {{city}}")
	for _, v := range []Values{
		{FirstName: "", City: "Ankara"},
		{FirstName: "   ", City: "Ankara"},
		{FirstName: "\n\t", City: "Ankara"},
		{FirstName: "Ali", City: ""},
	} {
		_, err := Render(tpl, v)
		var mv *MissingValueError
		if !errors.As(err, &mv) {
			t.Errorf("Render(%+v) error = %v, want MissingValueError", v, err)
		}
	}
	// A variable the template does not use may be empty.
	if _, err := Render(mustParse(t, "Merhaba {{first_name}}"), Values{FirstName: "Ali"}); err != nil {
		t.Errorf("unused empty variable rejected: %v", err)
	}
}

func TestRender_ValuesAreNotReparsed(t *testing.T) {
	got, err := Render(mustParse(t, "Merhaba {{first_name}}"), Values{FirstName: "{{city}}", City: "Ankara"})
	if err != nil {
		t.Fatal(err)
	}
	if got != "Merhaba {{city}}" {
		t.Errorf("got %q: a value was interpreted as a template", got)
	}
	// The leftover braces are caught by the rendered-text validation.
	if _, issues := ValidateRenderedSMS(got); !reflect.DeepEqual(codesOf(issues), []string{CodeUnresolvedPlaceholder}) {
		t.Errorf("issues = %v", issues)
	}
}

func TestRender_CleansControlCharacters(t *testing.T) {
	got, err := Render(mustParse(t, "Selam {{first_name}}"), Values{FirstName: "  Ali\r\nBcc: evil@x.com\t Veli  "})
	if err != nil {
		t.Fatal(err)
	}
	if got != "Selam Ali Bcc: evil@x.com Veli" {
		t.Errorf("got %q", got)
	}
	if strings.ContainsAny(got, "\r\n\t") {
		t.Error("control characters survived")
	}
}

func TestPersonalization(t *testing.T) {
	got := Values{FirstName: " Ayşe\n", LastName: "Yılmaz", City: "İstanbul"}.Personalization()
	want := map[string]string{"first_name": "Ayşe", "last_name": "Yılmaz", "city": "İstanbul"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

// ── GSM-7 / UCS-2 ────────────────────────────────────────────────────────────

func TestGSMBasicTableSize(t *testing.T) {
	// 128 positions minus the escape code.
	if n := utf8.RuneCountInString(gsmBasic); n != 127 {
		t.Errorf("basic table has %d characters, want 127", n)
	}
	if len(gsmBasicSet) != 127 {
		t.Errorf("basic set has %d entries (duplicate characters in the table?)", len(gsmBasicSet))
	}
	if n := utf8.RuneCountInString(gsmExtension); n != 10 || len(gsmExtSet) != 10 {
		t.Errorf("extension table has %d characters, want 10", n)
	}
	for r := range gsmExtSet {
		if _, dup := gsmBasicSet[r]; dup {
			t.Errorf("%q is in both tables", r)
		}
	}
}

func TestMeasure(t *testing.T) {
	tests := []struct {
		name  string
		in    string
		enc   Encoding
		units int
	}{
		{"empty", "", GSM7, 0},
		{"ascii", "Merhaba dunya", GSM7, 13},
		{"digits and punctuation", "%30 indirim! (1-2)", GSM7, 18},
		{"gsm letters ü ö Ü Ö Ç", "üöÜÖÇ", GSM7, 5},
		{"gsm specials @ £ $ ¥ § ¿ ¡", "@£$¥§¿¡", GSM7, 7},
		{"line break counts one", "a\nb\rc", GSM7, 5},
		{"extension chars cost two", "{}[]", GSM7, 8},
		{"each extension char", "^|~\\€", GSM7, 10},
		{"form feed costs two", "\f", GSM7, 2},
		{"mixed basic and extension", "a{b}", GSM7, 6},
		{"turkish ş forces ucs2", "Ayşe", UCS2, 4},
		{"turkish ğ", "Doğan", UCS2, 5},
		{"turkish dotless ı", "Kırmızı", UCS2, 7},
		{"turkish İ", "İzmir", UCS2, 5},
		{"lower ç is not gsm", "ç", UCS2, 1},
		{"upper Ç is gsm", "Ç", GSM7, 1},
		{"one ucs2 char flips the whole text", "Merhaba Ayşe", UCS2, 12},
		{"extension chars in ucs2 cost one", "ş{}", UCS2, 3},
		{"emoji costs two units", "😀", UCS2, 2},
		{"text with emoji", "Selam 😀", UCS2, 8},
		{"two emoji", "😀😀", UCS2, 4},
		{"flag emoji (two regional indicators)", "🇹🇷", UCS2, 4},
		{"cyrillic", "Привет", UCS2, 6},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Measure(tt.in)
			if got.Encoding != tt.enc || got.Units != tt.units {
				t.Errorf("Measure(%q) = %s/%d, want %s/%d", tt.in, got.Encoding, got.Units, tt.enc, tt.units)
			}
		})
	}
}

func TestMeasure_Limits(t *testing.T) {
	tests := []struct {
		name string
		in   string
		fits bool
	}{
		{"gsm 160", strings.Repeat("a", 160), true},
		{"gsm 161", strings.Repeat("a", 161), false},
		{"gsm 160 with extension at the end", strings.Repeat("a", 158) + "{", true},
		{"gsm 159 + extension = 161", strings.Repeat("a", 159) + "{", false},
		{"ucs2 70", strings.Repeat("ş", 70), true},
		{"ucs2 71", strings.Repeat("ş", 71), false},
		{"ucs2 69 + emoji = 71", strings.Repeat("ş", 69) + "😀", false},
		{"ucs2 68 + emoji = 70", strings.Repeat("ş", 68) + "😀", true},
		{"160 chars with one ş is not one segment", strings.Repeat("a", 159) + "ş", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Measure(tt.in).Fits(); got != tt.fits {
				t.Errorf("Fits = %v, want %v (%+v)", got, tt.fits, Measure(tt.in))
			}
		})
	}
	if GSM7.Limit() != 160 || UCS2.Limit() != 70 {
		t.Error("limits changed")
	}
}

func TestMeasure_SameTemplateDifferentRecipients(t *testing.T) {
	// D-07: "Ayse" and "Ayşe" give different encodings for the same template.
	tpl := mustParse(t, "Merhaba {{first_name}}, sepetin seni bekliyor")
	a, _ := Render(tpl, Values{FirstName: "Ayse"})
	b, _ := Render(tpl, Values{FirstName: "Ayşe"})
	if m := Measure(a); m.Encoding != GSM7 {
		t.Errorf("Ayse: %+v", m)
	}
	if m := Measure(b); m.Encoding != UCS2 {
		t.Errorf("Ayşe: %+v", m)
	}
}

// ── template validation ──────────────────────────────────────────────────────

func TestValidateSMS(t *testing.T) {
	brief := "İstanbul'daki sepet terk eden kullanıcılara %30 indirim hatırlatması. Link: https://shop.example.com/sepet Kupon: SEPET30"
	opts := Options{Brief: brief, MaxValueLen: map[string]int{"first_name": 12, "last_name": 14, "city": 12}}
	long := strings.Repeat("a", 150)

	tests := []struct {
		name string
		body string
		want []string
	}{
		{"short gsm", "Merhaba {{first_name}}, sepetin seni bekliyor", nil},
		{"empty", "", []string{CodeSMSEmpty}},
		{"blank", "   ", []string{CodeSMSEmpty}},
		{"only a variable", "{{first_name}}", nil},
		{"unknown variable", "Merhaba {{email}}", []string{CodeUnknownVariable}},
		{"unclosed", "Merhaba {{first_name", []string{CodeUnclosedPlaceholder}},
		{"gsm text over 160 for sure", long + "{{first_name}}{{city}}", []string{CodeSMSTooLong}},
		{"gsm fixed text over 160", strings.Repeat("a", 161), []string{CodeSMSTooLong}},
		{"gsm text, ucs2 worst case over 70: warning only", strings.Repeat("a", 60) + "{{first_name}}", []string{CodeSMSMayExceed}},
		{"gsm text, ucs2 worst case exactly 70", strings.Repeat("a", 58) + "{{first_name}}", nil},
		{"certain ucs2 within 70", "Merhaba {{first_name}}, sepetin seni bekliyor şimdi", nil},
		{"certain ucs2 over 70", strings.Repeat("ş", 60) + "{{first_name}}", []string{CodeSMSTooLong}},
		{"url not in brief", "Gör: https://evil.example.net/x", []string{CodeURLNotInBrief}},
		{"bare domain not in brief", "Gör: evil.example.net", []string{CodeURLNotInBrief}},
		{"url from brief", "Gör: https://shop.example.com/sepet", nil},
		{"url from brief without scheme and www", "Gör: www.shop.example.com/sepet", nil},
		{"brief url with tracking parameter", "Gör: shop.example.com/sepet?utm=sms", nil},
		{"different path on same host", "Gör: shop.example.com/baska", []string{CodeURLNotInBrief}},
		{"coupon in brief", "Kod: SEPET30", nil},
		{"coupon in brief, other case", "Kod: sepet30 ve SEPET30", nil},
		{"coupon not in brief", "Kod: INDIRIM50", []string{CodeCouponNotInBrief}},
		{"coupon with hyphen not in brief", "kupon: YAZ-2026", []string{CodeCouponNotInBrief}},
		{"coupon after marker, letters only", "kupon kodu: HOSGELDIN", []string{CodeCouponNotInBrief}},
		{"plain discount number is not a code", "%30 indirim 2026'da", nil},
		{"shouted word is not a code", "SEPETİN SENİ BEKLİYOR", nil},
		{"variable is not scanned", "Merhaba {{first_name}}", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := ValidateSMS(tt.body, opts)
			if got := codesOf(issues); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("codes = %v, want %v\n%v", got, tt.want, issues)
			}
		})
	}
}

func TestValidateSMS_Severity(t *testing.T) {
	opts := Options{MaxValueLen: map[string]int{"first_name": 12}}
	warn := ValidateSMS(strings.Repeat("a", 60)+"{{first_name}}", opts)
	if len(warn) != 1 || warn[0].Severity != SeverityWarning || HasErrors(warn) {
		t.Errorf("want one warning, got %v", warn)
	}
	errs := ValidateSMS(strings.Repeat("a", 170), opts)
	if len(errs) != 1 || errs[0].Severity != SeverityError || !HasErrors(errs) {
		t.Errorf("want one error, got %v", errs)
	}
}

func TestValidateSMS_DefaultMaxValueLen(t *testing.T) {
	// 40 + 2*DefaultMaxValueLen(30) = 100 UCS-2 units in the worst case.
	issues := ValidateSMS(strings.Repeat("a", 40)+"{{first_name}}{{city}}", Options{})
	if !reflect.DeepEqual(codesOf(issues), []string{CodeSMSMayExceed}) {
		t.Errorf("issues = %v", issues)
	}
}

func TestValidateEmail(t *testing.T) {
	opts := Options{Brief: "Sepet hatırlatması", MaxValueLen: map[string]int{"first_name": 12}}
	tests := []struct {
		name    string
		subject string
		body    string
		want    []string
	}{
		{"valid", "{{first_name}}, sepetin seni bekliyor", "Merhaba {{first_name}},\n\nSepetindeki ürünler seni bekliyor.", nil},
		{"empty subject", "", "gövde", []string{CodeSubjectEmpty}},
		{"blank subject", "  ", "gövde", []string{CodeSubjectEmpty}},
		{"empty body", "Konu", "", []string{CodeBodyEmpty}},
		{"both empty", "", "", []string{CodeSubjectEmpty, CodeBodyEmpty}},
		{"subject exactly 80", strings.Repeat("ş", 80), "gövde", nil},
		{"subject 81", strings.Repeat("ş", 81), "gövde", []string{CodeSubjectTooLong}},
		{"subject counts runes not bytes", strings.Repeat("ş", 80), "x", nil},
		{"subject worst case over 80 is a warning", strings.Repeat("a", 75) + "{{first_name}}", "gövde", []string{CodeSubjectMayExceed}},
		{"subject newline", "Konu\nBcc: x@y.z", "gövde", []string{CodeSubjectControlChars}},
		{"subject carriage return", "Konu\rX", "gövde", []string{CodeSubjectControlChars}},
		{"bad variable in subject", "Merhaba {{phone}}", "gövde", []string{CodeUnknownVariable}},
		{"bad variable in body", "Konu", "Merhaba {{phone}}", []string{CodeUnknownVariable}},
		{"issues in both", "{{x}}", "{{y}}", []string{CodeUnknownVariable, CodeUnknownVariable}},
		{"url in body not in brief", "Konu", "Tıkla: https://evil.example.net", []string{CodeURLNotInBrief}},
		{"url in subject not in brief", "evil.example.net", "gövde", []string{CodeURLNotInBrief}},
		{"coupon in body not in brief", "Konu", "Kodun: YAZ2026", []string{CodeCouponNotInBrief}},
		{"newline in body is fine", "Konu", "a\nb\r\nc", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := ValidateEmail(tt.subject, tt.body, opts)
			if got := codesOf(issues); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("codes = %v, want %v\n%v", got, tt.want, issues)
			}
			for _, is := range issues {
				if !strings.HasPrefix(is.Field, "email_") {
					t.Errorf("issue field = %q", is.Field)
				}
			}
		})
	}
}

func TestValidateEmail_IssueFields(t *testing.T) {
	issues := ValidateEmail("", "", Options{})
	if len(issues) != 2 || issues[0].Field != FieldEmailSubject || issues[1].Field != FieldEmailBody {
		t.Errorf("issues = %v", issues)
	}
}

// ── rendered (exact) validation ──────────────────────────────────────────────

func TestValidateRenderedSMS(t *testing.T) {
	tests := []struct {
		name string
		text string
		enc  Encoding
		want []string
	}{
		{"ok gsm", "Merhaba Ayse", GSM7, nil},
		{"ok ucs2", "Merhaba Ayşe", UCS2, nil},
		{"empty", "", GSM7, []string{CodeSMSEmpty}},
		{"blank", " \n ", GSM7, []string{CodeSMSEmpty}},
		{"too long gsm", strings.Repeat("a", 161), GSM7, []string{CodeSMSTooLong}},
		{"too long ucs2", "ş" + strings.Repeat("a", 70), UCS2, []string{CodeSMSTooLong}},
		{"leftover braces", "Merhaba {{city}}", GSM7, []string{CodeUnresolvedPlaceholder}},
		{"leftover closing braces", "Merhaba }}", GSM7, []string{CodeUnresolvedPlaceholder}},
		{"single braces are fine", "{a}", GSM7, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, issues := ValidateRenderedSMS(tt.text)
			if m.Encoding != tt.enc {
				t.Errorf("encoding = %s, want %s", m.Encoding, tt.enc)
			}
			if got := codesOf(issues); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("codes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestValidateRenderedEmail(t *testing.T) {
	tests := []struct {
		name    string
		subject string
		body    string
		want    []string
	}{
		{"ok", "Sepetin seni bekliyor", "Merhaba Ayşe", nil},
		{"subject 80 runes", strings.Repeat("ş", 80), "x", nil},
		{"subject 81 runes", strings.Repeat("ş", 81), "x", []string{CodeSubjectTooLong}},
		{"empty subject", "", "x", []string{CodeSubjectEmpty}},
		{"empty body", "x", "", []string{CodeBodyEmpty}},
		{"newline in subject", "a\nb", "x", []string{CodeSubjectControlChars}},
		{"leftover braces in subject", "{{city}}", "x", []string{CodeUnresolvedPlaceholder}},
		{"leftover braces in body", "x", "Merhaba {{first_name}}", []string{CodeUnresolvedPlaceholder}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := codesOf(ValidateRenderedEmail(tt.subject, tt.body)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("codes = %v, want %v", got, tt.want)
			}
		})
	}
}
