package segment

import (
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Issue codes returned by Validate. They are stable: the LLM repair loop
// sends them back to the model and the UI may key messages on them.
const (
	CodeMissingOp          = "missing_op"
	CodeUnknownOp          = "unknown_op"
	CodeUnknownField       = "unknown_field"
	CodeOpNotAllowed       = "op_not_allowed_for_field"
	CodeUnexpectedAttr     = "unexpected_attribute"
	CodeEmptyGroup         = "empty_group"
	CodeMaxDepth           = "max_depth_exceeded"
	CodeMaxConditions      = "max_conditions_exceeded"
	CodeValuesRequired     = "values_required"
	CodeTooManyValues      = "too_many_values"
	CodeBadValue           = "bad_value"
	CodeEqNeedsOneValue    = "eq_needs_exactly_one_value"
	CodeUnknownCity        = "unknown_city"
	CodeBadLanguage        = "bad_language"
	CodeWithinDaysRequired = "within_days_required"
	CodeWithinDaysRange    = "within_days_out_of_range"
	CodeBadUnsupported     = "bad_unsupported_criteria"
)

// Issue is one validation failure. Path points into the JSON document
// ("$" is the root), so the message can be shown next to the faulty part.
type Issue struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (i Issue) String() string { return fmt.Sprintf("%s: %s (%s)", i.Path, i.Message, i.Code) }

var languageRE = regexp.MustCompile(`^[a-z]{2}$`)

// Validate checks n against the segment language. cities is the set of valid
// city codes (the cities table); a nil or empty set makes every city invalid.
// It reports every problem it finds, not just the first. An empty result
// means n is valid.
func Validate(n Node, cities map[string]struct{}) []Issue {
	v := &validator{cities: cities, checkCities: true}
	v.node(n, "$", 1)
	return v.finish()
}

// validateStructure is Validate without the city lookup. Compile uses it:
// whether a city exists is data, not safety, because values are parameters.
func validateStructure(n Node) []Issue {
	v := &validator{}
	v.node(n, "$", 1)
	return v.finish()
}

type validator struct {
	cities      map[string]struct{}
	checkCities bool
	conditions  int
	issues      []Issue
	depthFlag   bool
}

func (v *validator) add(path, code, format string, args ...any) {
	v.issues = append(v.issues, Issue{Path: path, Code: code, Message: fmt.Sprintf(format, args...)})
}

func (v *validator) finish() []Issue {
	if v.conditions > MaxConditions {
		v.add("$", CodeMaxConditions, "segmentte %d koşul var, en fazla %d koşula izin veriliyor", v.conditions, MaxConditions)
	}
	return v.issues
}

func (v *validator) node(n Node, path string, depth int) {
	if depth > MaxDepth && !v.depthFlag {
		v.depthFlag = true // report once, at the first node that goes too deep
		v.add(path, CodeMaxDepth, "segment %d seviyeden daha derin iç içe", MaxDepth)
	}
	switch {
	case n.Op == "":
		v.add(path, CodeMissingOp, "düğümde \"op\" yok")
	case n.IsGroup():
		v.group(n, path, depth)
	case !knownConditionOp(n.Op):
		v.add(path, CodeUnknownOp, "%q operatörü desteklenmiyor", n.Op)
	default:
		v.condition(n, path)
	}
}

func knownConditionOp(op string) bool {
	switch op {
	case OpEq, OpIn, OpNotIn, OpPerformed, OpNotPerformed:
		return true
	}
	return false
}

func (v *validator) group(n Node, path string, depth int) {
	if n.Field != "" || n.Values != nil || n.WithinDays != nil {
		v.add(path, CodeUnexpectedAttr, "%q grubu yalnızca \"children\" alır", n.Op)
	}
	if len(n.Children) == 0 {
		v.add(path, CodeEmptyGroup, "%q grubunda en az bir alt öğe olmalı", n.Op)
	}
	for i, c := range n.Children {
		v.node(c, fmt.Sprintf("%s.children[%d]", path, i), depth+1)
	}
}

func (v *validator) condition(n Node, path string) {
	v.conditions++
	if len(n.Children) > 0 {
		v.add(path, CodeUnexpectedAttr, "bir koşulda \"children\" olamaz")
	}
	switch n.Field {
	case FieldCity, FieldLanguage:
		v.valueCondition(n, path)
	case FieldCartAdd, FieldPurchase, FieldPageView:
		v.eventCondition(n, path)
	case "":
		v.add(path, CodeUnknownField, "koşulda \"field\" yok ve %q bir grup operatörü değil", n.Op)
	default:
		v.add(path, CodeUnknownField, "%q alanı desteklenmiyor", n.Field)
	}
}

func (v *validator) valueCondition(n Node, path string) {
	if n.WithinDays != nil {
		v.add(path, CodeUnexpectedAttr, "%q alanı \"within_days\" almaz", n.Field)
	}
	switch n.Op {
	case OpEq, OpIn, OpNotIn:
	default:
		v.add(path, CodeOpNotAllowed, "%q operatörü %q alanıyla kullanılamaz (eq, in ya da not_in kullanın)", n.Op, n.Field)
		return
	}
	switch {
	case len(n.Values) == 0:
		v.add(path, CodeValuesRequired, "%q için \"values\" gerekli", n.Op)
		return
	case len(n.Values) > MaxValues:
		v.add(path, CodeTooManyValues, "%d değer verildi, en fazla %d değere izin veriliyor", len(n.Values), MaxValues)
		return
	case n.Op == OpEq && len(n.Values) != 1:
		v.add(path, CodeEqNeedsOneValue, "\"eq\" tam olarak bir değer alır, %d değer verildi (\"in\" kullanın)", len(n.Values))
	}
	for i, val := range n.Values {
		vp := fmt.Sprintf("%s.values[%d]", path, i)
		if val == "" || len(val) > MaxValueLen || !utf8.ValidString(val) {
			v.add(vp, CodeBadValue, "değer 1–%d bayt uzunluğunda geçerli UTF-8 olmalı", MaxValueLen)
			continue
		}
		switch n.Field {
		case FieldCity:
			if v.checkCities {
				if _, ok := v.cities[val]; !ok {
					v.add(vp, CodeUnknownCity, "%q diye bir şehir yok; \"istanbul\" gibi bir şehir kodu kullanın", val)
				}
			}
		case FieldLanguage:
			if !languageRE.MatchString(val) {
				v.add(vp, CodeBadLanguage, "%q dili \"tr\" gibi iki harfli küçük harf bir kod olmalı", val)
			}
		}
	}
}

func (v *validator) eventCondition(n Node, path string) {
	if len(n.Values) > 0 {
		v.add(path, CodeUnexpectedAttr, "%q alanı \"values\" almaz", n.Field)
	}
	switch n.Op {
	case OpPerformed, OpNotPerformed:
	default:
		v.add(path, CodeOpNotAllowed, "%q operatörü %q alanıyla kullanılamaz (performed ya da not_performed kullanın)", n.Op, n.Field)
	}
	switch {
	case n.WithinDays == nil:
		v.add(path, CodeWithinDaysRequired, "%q alanı için \"within_days\" gerekli", n.Field)
	case *n.WithinDays < MinWithinDays || *n.WithinDays > MaxWithinDays:
		v.add(path, CodeWithinDaysRange, "within_days %d, %d ile %d arasında olmalı", *n.WithinDays, MinWithinDays, MaxWithinDays)
	}
}

// ValidateProposal validates an LLM proposal: the segment itself plus the
// list of unsupported criteria.
func ValidateProposal(p Proposal, cities map[string]struct{}) []Issue {
	issues := Validate(p.Segment, cities)
	if len(p.UnsupportedCriteria) > MaxUnsupported {
		issues = append(issues, Issue{Path: "$.unsupported_criteria", Code: CodeBadUnsupported,
			Message: fmt.Sprintf("%d öğe var, en fazla %d öğeye izin veriliyor", len(p.UnsupportedCriteria), MaxUnsupported)})
	}
	for i, c := range p.UnsupportedCriteria {
		path := fmt.Sprintf("$.unsupported_criteria[%d]", i)
		switch r := utf8.RuneCountInString(c); {
		case strings.TrimSpace(c) == "":
			issues = append(issues, Issue{Path: path, Code: CodeBadUnsupported, Message: "öğe boş"})
		case r > MaxUnsupportedSz:
			issues = append(issues, Issue{Path: path, Code: CodeBadUnsupported,
				Message: fmt.Sprintf("öğe %d karakter, en fazla %d karaktere izin veriliyor", r, MaxUnsupportedSz)})
		}
	}
	return issues
}
