package segment

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// CompileOptions configure Compile.
type CompileOptions struct {
	// Now is the reference time for within_days windows. It is passed to
	// Postgres as a parameter, so preview and approval can use one instant
	// and tests are deterministic. Required.
	Now time.Time
	// FirstParam is the number of the first $n placeholder to use (default 1),
	// so the caller can append its own parameters after the segment's.
	FirstParam int
}

// Fragment is a parameterised SQL boolean expression over the alias "u"
// (the users table). SQL contains $n placeholders only; every value is in
// Args. Callers embed SQL in WHERE and pass Args to the driver.
type Fragment struct {
	SQL  string
	Args []any
	// NextParam is the first placeholder number the caller may use after
	// the segment's own parameters.
	NextParam int
}

// ErrInvalid wraps the validation issues that stopped Compile.
var ErrInvalid = errors.New("segment is invalid")

// Compile turns a segment into a parameterised SQL fragment. It validates the
// structure first and refuses to compile anything invalid, so a bug upstream
// of the validator cannot reach the database. City existence is not checked
// here (it is data, not safety: values are parameters either way).
//
// The only text in the output that is not a placeholder comes from fixed
// string literals in this file selected by whitelisted field and operator
// names.
func Compile(n Node, opts CompileOptions) (Fragment, error) {
	if opts.Now.IsZero() {
		return Fragment{}, errors.New("segment: CompileOptions.Now is required")
	}
	if issues := validateStructure(n); len(issues) > 0 {
		msgs := make([]string, len(issues))
		for i, is := range issues {
			msgs[i] = is.String()
		}
		return Fragment{}, fmt.Errorf("%w: %s", ErrInvalid, strings.Join(msgs, "; "))
	}
	first := opts.FirstParam
	if first == 0 {
		first = 1
	}
	c := &compiler{next: first, now: opts.Now.UTC()}
	sql := c.node(n)
	return Fragment{SQL: sql, Args: c.args, NextParam: c.next}, nil
}

type compiler struct {
	next   int
	args   []any
	now    time.Time
	nowRef string // "$n" once the reference time has been added
}

// param registers a value and returns its placeholder.
func (c *compiler) param(v any) string {
	p := fmt.Sprintf("$%d", c.next)
	c.next++
	c.args = append(c.args, v)
	return p
}

func (c *compiler) nowParam() string {
	if c.nowRef == "" {
		c.nowRef = c.param(c.now)
	}
	return c.nowRef
}

func (c *compiler) node(n Node) string {
	if n.IsGroup() {
		parts := make([]string, len(n.Children))
		for i, ch := range n.Children {
			parts[i] = c.node(ch)
		}
		if len(parts) == 1 {
			return parts[0]
		}
		join := " AND "
		if n.Op == OpOr {
			join = " OR "
		}
		return "(" + strings.Join(parts, join) + ")"
	}

	switch n.Field {
	case FieldCity:
		return c.valueCondition("u.city_code", n)
	case FieldLanguage:
		return c.valueCondition("u.language", n)
	default: // validated: an event field
		typ := c.param(n.Field)
		ts := c.nowParam()
		days := c.param(*n.WithinDays) // validated: 1–365
		exists := "EXISTS (SELECT 1 FROM events e WHERE e.user_id = u.id" +
			" AND e.type = " + typ + "::text" +
			" AND e.occurred_at >= " + ts + "::timestamptz - make_interval(days => " + days + "::int)" +
			" AND e.occurred_at <= " + ts + "::timestamptz)"
		if n.Op == OpNotPerformed {
			return "NOT " + exists
		}
		return exists
	}
}

// valueCondition compiles eq / in / not_in over a NOT NULL users column.
// col is one of two fixed literals chosen by the caller, never user input.
func (c *compiler) valueCondition(col string, n Node) string {
	switch n.Op {
	case OpEq:
		return col + " = " + c.param(n.Values[0]) + "::text"
	case OpIn:
		return col + " = ANY(" + c.param(append([]string(nil), n.Values...)) + "::text[])"
	default: // OpNotIn
		return "NOT (" + col + " = ANY(" + c.param(append([]string(nil), n.Values...)) + "::text[]))"
	}
}
