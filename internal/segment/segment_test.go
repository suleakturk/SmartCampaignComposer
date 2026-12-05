package segment

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var update = flag.Bool("update", false, "rewrite golden files")

var testCities = map[string]struct{}{"istanbul": {}, "ankara": {}, "izmir": {}}

func intp(i int) *int { return &i }

func cond(field, op string, values ...string) Node {
	return Node{Field: field, Op: op, Values: values}
}

func event(field, op string, days int) Node {
	return Node{Field: field, Op: op, WithinDays: intp(days)}
}

func group(op string, children ...Node) Node { return Node{Op: op, Children: children} }

// briefSegment is the example from the case: Istanbul, added to cart in the
// last 30 days, did not buy.
func briefSegment() Node {
	return group(OpAnd,
		cond(FieldCity, OpIn, "istanbul"),
		event(FieldCartAdd, OpPerformed, 30),
		event(FieldPurchase, OpNotPerformed, 30))
}

func codes(issues []Issue) []string {
	out := make([]string, len(issues))
	for i, is := range issues {
		out[i] = is.Code
	}
	return out
}

func many(n int) []Node {
	out := make([]Node, n)
	for i := range out {
		out[i] = event(FieldPageView, OpPerformed, 5)
	}
	return out
}

func repeat(s string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func TestValidate_Valid(t *testing.T) {
	tests := map[string]Node{
		"case brief":           briefSegment(),
		"single condition":     cond(FieldCity, OpEq, "ankara"),
		"language not_in":      cond(FieldLanguage, OpNotIn, "en"),
		"page view":            event(FieldPageView, OpPerformed, 1),
		"window upper bound":   event(FieldPurchase, OpPerformed, 365),
		"nested or":            group(OpAnd, group(OpOr, cond(FieldCity, OpEq, "ankara"), cond(FieldCity, OpEq, "izmir")), event(FieldCartAdd, OpPerformed, 7)),
		"depth exactly four":   group(OpAnd, group(OpOr, group(OpAnd, cond(FieldCity, OpEq, "ankara")))),
		"twenty values":        cond(FieldLanguage, OpIn, repeat("tr", MaxValues)...),
		"twelve conditions ok": group(OpOr, many(12)...),
	}
	for name, n := range tests {
		t.Run(name, func(t *testing.T) {
			if issues := Validate(n, testCities); len(issues) != 0 {
				t.Errorf("want valid, got %v", issues)
			}
		})
	}
}

func TestValidate_Invalid(t *testing.T) {
	longValue := strings.Repeat("a", MaxValueLen+1)
	tests := []struct {
		name string
		node Node
		want []string // exact issue codes, in order
	}{
		{"missing op", Node{Field: FieldCity, Values: []string{"ankara"}}, []string{CodeMissingOp}},
		{"unknown op", Node{Op: "xor"}, []string{CodeUnknownOp}},
		{"sql text as op", Node{Field: FieldCity, Op: "= 'x' OR 1=1 --", Values: []string{"x"}}, []string{CodeUnknownOp}},
		{"condition op without field", Node{Op: OpEq}, []string{CodeUnknownField}},
		{"unknown field", cond("email", OpEq, "a@b.c"), []string{CodeUnknownField}},
		{"sql text as field", cond("1=1; DROP TABLE users", OpEq, "x"), []string{CodeUnknownField}},
		{"empty group", group(OpAnd), []string{CodeEmptyGroup}},
		{"group with field", Node{Op: OpAnd, Field: FieldCity, Children: []Node{cond(FieldCity, OpEq, "ankara")}}, []string{CodeUnexpectedAttr}},
		{"condition with children", Node{Field: FieldCity, Op: OpEq, Values: []string{"ankara"}, Children: []Node{cond(FieldCity, OpEq, "ankara")}}, []string{CodeUnexpectedAttr}},
		{"city with performed", cond(FieldCity, OpPerformed, "ankara"), []string{CodeOpNotAllowed}},
		{"event with eq", Node{Field: FieldPurchase, Op: OpEq, WithinDays: intp(5)}, []string{CodeOpNotAllowed}},
		{"city without values", cond(FieldCity, OpIn), []string{CodeValuesRequired}},
		{"eq with two values", cond(FieldCity, OpEq, "ankara", "izmir"), []string{CodeEqNeedsOneValue}},
		{"21 values", cond(FieldLanguage, OpIn, repeat("tr", MaxValues+1)...), []string{CodeTooManyValues}},
		{"empty value", cond(FieldCity, OpIn, ""), []string{CodeBadValue}},
		{"oversized value", cond(FieldCity, OpIn, longValue), []string{CodeBadValue}},
		{"invalid utf8 value", cond(FieldCity, OpIn, "\xff\xfe"), []string{CodeBadValue}},
		{"display name instead of code", cond(FieldCity, OpIn, "İstanbul"), []string{CodeUnknownCity}},
		{"upper-case code", cond(FieldCity, OpIn, "Istanbul"), []string{CodeUnknownCity}},
		{"city injection string", cond(FieldCity, OpIn, "istanbul' OR '1'='1"), []string{CodeUnknownCity}},
		{"two bad cities", cond(FieldCity, OpIn, "mars", "venus"), []string{CodeUnknownCity, CodeUnknownCity}},
		{"language upper case", cond(FieldLanguage, OpEq, "TR"), []string{CodeBadLanguage}},
		{"language three letters", cond(FieldLanguage, OpEq, "tur"), []string{CodeBadLanguage}},
		{"event without window", Node{Field: FieldCartAdd, Op: OpPerformed}, []string{CodeWithinDaysRequired}},
		{"window zero", event(FieldCartAdd, OpPerformed, 0), []string{CodeWithinDaysRange}},
		{"window negative", event(FieldCartAdd, OpPerformed, -5), []string{CodeWithinDaysRange}},
		{"window 366", event(FieldCartAdd, OpPerformed, 366), []string{CodeWithinDaysRange}},
		{"event with values", Node{Field: FieldCartAdd, Op: OpPerformed, WithinDays: intp(3), Values: []string{"x"}}, []string{CodeUnexpectedAttr}},
		{"city with window", Node{Field: FieldCity, Op: OpEq, Values: []string{"ankara"}, WithinDays: intp(3)}, []string{CodeUnexpectedAttr}},
		{"depth five", group(OpAnd, group(OpOr, group(OpAnd, group(OpOr, cond(FieldCity, OpEq, "ankara"))))), []string{CodeMaxDepth}},
		{"thirteen conditions", group(OpOr, many(13)...), []string{CodeMaxConditions}},
		{"several problems at once", group(OpAnd, cond("age", OpEq, "3"), event(FieldPurchase, OpPerformed, 999), cond(FieldCity, OpIn, "mars")),
			[]string{CodeUnknownField, CodeWithinDaysRange, CodeUnknownCity}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			issues := Validate(tt.node, testCities)
			if got := codes(issues); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("issue codes = %v, want %v\nissues: %v", got, tt.want, issues)
			}
		})
	}
}

func TestValidate_IssuePaths(t *testing.T) {
	n := group(OpAnd,
		cond(FieldCity, OpIn, "ankara"),
		group(OpOr, cond(FieldCity, OpIn, "ankara", "mars")))
	issues := Validate(n, testCities)
	if len(issues) != 1 || issues[0].Path != "$.children[1].children[0].values[1]" {
		t.Fatalf("issues = %v", issues)
	}
}

func TestValidate_NilCitySetRejectsEveryCity(t *testing.T) {
	if issues := Validate(cond(FieldCity, OpEq, "ankara"), nil); len(issues) != 1 || issues[0].Code != CodeUnknownCity {
		t.Errorf("issues = %v", issues)
	}
}

func TestValidateProposal(t *testing.T) {
	ok := Proposal{Segment: briefSegment(), UnsupportedCriteria: []string{"müşteri memnuniyeti puanı"}}
	if issues := ValidateProposal(ok, testCities); len(issues) != 0 {
		t.Errorf("valid proposal: %v", issues)
	}

	tests := []struct {
		name string
		p    Proposal
		want []string
	}{
		{"empty entry", Proposal{Segment: briefSegment(), UnsupportedCriteria: []string{"  "}}, []string{CodeBadUnsupported}},
		{"too long entry", Proposal{Segment: briefSegment(), UnsupportedCriteria: []string{strings.Repeat("ş", MaxUnsupportedSz+1)}}, []string{CodeBadUnsupported}},
		{"too many entries", Proposal{Segment: briefSegment(), UnsupportedCriteria: repeat("x", MaxUnsupported+1)}, []string{CodeBadUnsupported}},
		{"bad segment still reported", Proposal{Segment: cond("age", OpEq, "3")}, []string{CodeUnknownField}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := codes(ValidateProposal(tt.p, testCities)); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("codes = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParse(t *testing.T) {
	good := `{"op":"and","children":[{"field":"city","op":"in","values":["istanbul"]},{"field":"cart_add","op":"performed","within_days":30}]}`
	n, err := Parse([]byte(good))
	if err != nil {
		t.Fatal(err)
	}
	if len(n.Children) != 2 || *n.Children[1].WithinDays != 30 {
		t.Errorf("parsed = %+v", n)
	}
	b, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	var gotDoc, wantDoc any
	if err := json.Unmarshal(b, &gotDoc); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(good), &wantDoc); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotDoc, wantDoc) {
		t.Errorf("round trip changed the document:\n got %s\nwant %s", b, good)
	}

	bad := map[string]string{
		"unknown key":      `{"op":"and","children":[],"where":"1=1"}`,
		"typo in key":      `{"field":"city","op":"in","value":["istanbul"]}`,
		"trailing data":    `{"op":"and"} {"op":"or"}`,
		"not json":         `select * from users`,
		"wrong type":       `{"op":"and","children":"x"}`,
		"fractional days":  `{"field":"cart_add","op":"performed","within_days":2.5}`,
		"days as string":   `{"field":"cart_add","op":"performed","within_days":"30"}`,
		"empty input":      ``,
		"array at the top": `[]`,
	}
	for name, doc := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(doc)); err == nil {
				t.Errorf("Parse(%s) succeeded, want error", doc)
			}
		})
	}
}

func TestParseProposal(t *testing.T) {
	p, err := ParseProposal([]byte(`{"segment":{"field":"city","op":"eq","values":["ankara"]},"unsupported_criteria":["x"]}`))
	if err != nil || len(p.UnsupportedCriteria) != 1 {
		t.Fatalf("p=%+v err=%v", p, err)
	}
	if _, err := ParseProposal([]byte(`{"segment":{},"extra":1}`)); err == nil {
		t.Error("unknown key accepted")
	}
}

var fixedNow = time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)

func TestCompile_Golden(t *testing.T) {
	cases := []struct {
		name string
		node Node
	}{
		{"case_brief", briefSegment()},
		{"city_eq", cond(FieldCity, OpEq, "ankara")},
		{"city_not_in_or_language", group(OpOr, cond(FieldCity, OpNotIn, "ankara", "izmir"), cond(FieldLanguage, OpEq, "en"))},
		{"nested_groups", group(OpAnd,
			group(OpOr, cond(FieldCity, OpIn, "istanbul", "ankara"), event(FieldPageView, OpPerformed, 7)),
			event(FieldPurchase, OpNotPerformed, 90))},
		{"single_child_group", group(OpAnd, event(FieldCartAdd, OpPerformed, 1))},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			frag, err := Compile(tc.node, CompileOptions{Now: fixedNow})
			if err != nil {
				t.Fatal(err)
			}
			got := fmt.Sprintf("%s\n-- args:\n", frag.SQL)
			for i, a := range frag.Args {
				got += fmt.Sprintf("$%d = %#v\n", i+1, a)
			}
			got += fmt.Sprintf("-- next param: $%d\n", frag.NextParam)

			path := filepath.Join("testdata", tc.name+".golden")
			if *update {
				if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatalf("read golden (run go test -update to create): %v", err)
			}
			if got != string(want) {
				t.Errorf("compiled SQL changed.\n--- got\n%s\n--- want\n%s", got, want)
			}
		})
	}
}

func TestCompile_FirstParamOffset(t *testing.T) {
	frag, err := Compile(cond(FieldCity, OpEq, "ankara"), CompileOptions{Now: fixedNow, FirstParam: 5})
	if err != nil {
		t.Fatal(err)
	}
	if frag.SQL != "u.city_code = $5::text" || frag.NextParam != 6 || len(frag.Args) != 1 {
		t.Errorf("frag = %+v", frag)
	}
}

// TestCompile_InjectionStaysParameter feeds hostile strings through the city
// value position. Compile validates structure only (city existence is data),
// so a hostile city is accepted here as a plain value, which is exactly what
// must be safe: it appears in Args and never in the SQL text.
func TestCompile_InjectionStaysParameter(t *testing.T) {
	hostile := []string{
		"'; DROP TABLE users; --",
		"istanbul' OR '1'='1",
		`" OR ""="`,
		"$1; SELECT pg_sleep(10)",
		"\\'; COMMIT; --",
		"ankara) OR (1=1",
		"%' UNION SELECT password FROM admins --",
	}
	for _, h := range hostile {
		for _, op := range []string{OpEq, OpIn, OpNotIn} {
			frag, err := Compile(cond(FieldCity, op, h), CompileOptions{Now: fixedNow})
			if err != nil {
				t.Fatalf("%s %q: %v", op, h, err)
			}
			if strings.Contains(frag.SQL, h) || strings.ContainsAny(frag.SQL, "'\"\\;") {
				t.Errorf("%s: hostile text reached the SQL: %s", op, frag.SQL)
			}
			if len(frag.Args) != 1 {
				t.Fatalf("args = %v", frag.Args)
			}
			switch a := frag.Args[0].(type) {
			case string:
				if a != h {
					t.Errorf("arg = %q", a)
				}
			case []string:
				if len(a) != 1 || a[0] != h {
					t.Errorf("arg = %q", a)
				}
			default:
				t.Errorf("unexpected arg type %T", a)
			}
		}
	}
}

// Language values are validated by shape (two lower-case letters), so a
// hostile string is refused even before it could become a parameter.
func TestCompile_HostileLanguageIsRefused(t *testing.T) {
	for _, h := range []string{"'; DROP TABLE users; --", "tr' OR '1'='1", "TR", "t"} {
		if _, err := Compile(cond(FieldLanguage, OpEq, h), CompileOptions{Now: fixedNow}); err == nil {
			t.Errorf("language %q was accepted", h)
		}
	}
}

func TestCompile_HostileFieldAndOpAreRefused(t *testing.T) {
	bad := []Node{
		cond("city_code; DROP TABLE users", OpEq, "x"),
		cond("u.city_code", OpEq, "x"),
		{Field: FieldCity, Op: "= 'x' OR 1=1 --", Values: []string{"x"}},
		{Op: "and; DROP TABLE users"},
		event(FieldCartAdd, OpPerformed, 0),
	}
	for _, n := range bad {
		if _, err := Compile(n, CompileOptions{Now: fixedNow}); err == nil {
			t.Errorf("Compile(%+v) succeeded", n)
		}
	}
}

func TestCompile_RequiresNow(t *testing.T) {
	if _, err := Compile(cond(FieldCity, OpEq, "ankara"), CompileOptions{}); err == nil {
		t.Error("zero Now accepted")
	}
}

func TestCompile_DoesNotAliasNodeValues(t *testing.T) {
	n := cond(FieldCity, OpIn, "ankara", "izmir")
	frag, err := Compile(n, CompileOptions{Now: fixedNow})
	if err != nil {
		t.Fatal(err)
	}
	frag.Args[0].([]string)[0] = "changed"
	if n.Values[0] != "ankara" {
		t.Error("mutating compiled args changed the AST")
	}
}

func TestExplain(t *testing.T) {
	names := map[string]string{"istanbul": "İstanbul", "ankara": "Ankara"}
	tests := []struct {
		name string
		node Node
		want string
	}{
		{"case brief", briefSegment(), "Kitle: şehir: İstanbul ve son 30 günde sepete ürün eklemiş ve son 30 günde satın alma yapmamış"},
		{"two cities", cond(FieldCity, OpIn, "istanbul", "ankara"), "Kitle: şehir: İstanbul veya Ankara"},
		{"not in", cond(FieldCity, OpNotIn, "ankara"), "Kitle: şehir: Ankara dışında"},
		{"unknown city shown as code", cond(FieldCity, OpEq, "izmir"), "Kitle: şehir: izmir"},
		{"languages", cond(FieldLanguage, OpIn, "tr", "en", "de"), "Kitle: dil: Türkçe veya İngilizce veya DE"},
		{"page view", event(FieldPageView, OpPerformed, 7), "Kitle: son 7 günde sayfa görüntülemiş"},
		{"nested or inside and", group(OpAnd, cond(FieldCity, OpEq, "ankara"), group(OpOr, event(FieldPurchase, OpPerformed, 5), event(FieldCartAdd, OpPerformed, 5))),
			"Kitle: şehir: Ankara ve (son 5 günde satın alma yapmış veya son 5 günde sepete ürün eklemiş)"},
		{"single child group", group(OpOr, cond(FieldCity, OpEq, "ankara")), "Kitle: şehir: Ankara"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Explain(tt.node, names); got != tt.want {
				t.Errorf("got  %q\nwant %q", got, tt.want)
			}
		})
	}
}
