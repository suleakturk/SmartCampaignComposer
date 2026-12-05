// Package segment defines the audience segment language: a small JSON AST
// that the LLM may propose and the user may edit, a validator, a compiler to
// parameterised SQL, and a deterministic explanation (ARCHITECTURE §4.2, §8;
// DECISIONS D-03).
//
// LLM output is never executed as SQL. The only text that reaches Postgres is
// produced by Compile from whitelisted field names; every value travels as a
// bind parameter.
package segment

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// Group operators.
const (
	OpAnd = "and"
	OpOr  = "or"
)

// Condition operators.
const (
	OpEq           = "eq"            // city, language: exactly one value
	OpIn           = "in"            // city, language: one or more values
	OpNotIn        = "not_in"        // city, language: one or more values
	OpPerformed    = "performed"     // event fields: at least one event in the window
	OpNotPerformed = "not_performed" // event fields: no event in the window
)

// Fields a condition may reference.
const (
	FieldCity     = "city"      // users.city_code, compared with cities.code
	FieldLanguage = "language"  // users.language
	FieldCartAdd  = "cart_add"  // events.type = 'cart_add'
	FieldPurchase = "purchase"  // events.type = 'purchase'
	FieldPageView = "page_view" // events.type = 'page_view'
)

// Limits enforced by the validator.
const (
	MaxDepth         = 4   // nodes on the longest root-to-condition path, both ends included
	MaxConditions    = 12  // total conditions (leaves) in the tree
	MaxValues        = 20  // values in one eq/in/not_in condition
	MaxValueLen      = 64  // bytes in one value
	MinWithinDays    = 1   // event window, inclusive
	MaxWithinDays    = 365 // event window, inclusive
	MaxUnsupported   = 10  // entries in Proposal.UnsupportedCriteria
	MaxUnsupportedSz = 200 // runes in one unsupported criterion
)

// Node is either a group (Op is "and" or "or", Children set) or a condition
// (Field and Op set, plus Values or WithinDays depending on the field).
//
//	{"op":"and","children":[
//	  {"field":"city","op":"in","values":["istanbul"]},
//	  {"field":"cart_add","op":"performed","within_days":30},
//	  {"field":"purchase","op":"not_performed","within_days":30}]}
type Node struct {
	Op         string   `json:"op"`
	Children   []Node   `json:"children,omitempty"`
	Field      string   `json:"field,omitempty"`
	Values     []string `json:"values,omitempty"`
	WithinDays *int     `json:"within_days,omitempty"`
}

// IsGroup reports whether n combines child nodes.
func (n Node) IsGroup() bool { return n.Op == OpAnd || n.Op == OpOr }

// Proposal is what the LLM returns for a segment request (phase 5 fills it).
// UnsupportedCriteria lists parts of the brief the segment language cannot
// express; they are shown to the user instead of being silently dropped.
type Proposal struct {
	Segment             Node     `json:"segment"`
	UnsupportedCriteria []string `json:"unsupported_criteria"`
}

// Parse decodes a segment from JSON. Unknown keys and trailing data are
// errors, so a typo in a key can never silently widen or narrow a segment.
func Parse(data []byte) (Node, error) {
	var n Node
	if err := decodeStrict(data, &n); err != nil {
		return Node{}, fmt.Errorf("segment: %w", err)
	}
	return n, nil
}

// ParseProposal decodes an LLM proposal with the same strictness as Parse.
func ParseProposal(data []byte) (Proposal, error) {
	var p Proposal
	if err := decodeStrict(data, &p); err != nil {
		return Proposal{}, fmt.Errorf("segment proposal: %w", err)
	}
	return p, nil
}

func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the JSON value")
	}
	return nil
}
