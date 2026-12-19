// Package bridgejson is the shared JSON contract for the query language's
// foreign-language bridges: WASM for JavaScript and a C shared library for
// everything else. It converts between the AST and a stable JSON
// representation, decodes field configs and implements each bridge call
// (api.go), so every bridge produces and accepts identical shapes and a client
// in one language cannot drift from a client in another.
//
// It carries no build tag and depends only on the pure-Go library packages, so
// it compiles in every target (host, WASM, cgo).
package bridgejson

import (
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/token"
	"github.com/heyllave/query/validate"
)

// AST is the JSON-serializable representation of an AST node. This is THE wire
// contract the cross-language clients (npm, C/FFI, WASM) depend on: lowercase
// node kinds, camelCase fields, and derived field lists so a client needs no
// parser of its own. Change it only together with those clients and the
// conformance corpus. The human-facing debug JSON in the output package is a
// separate, unversioned view — do not conflate the two.
type AST struct {
	Type     string   `json:"type"`
	Op       string   `json:"op,omitempty"`
	Field    []string `json:"field,omitempty"`
	Value    *Val     `json:"value,omitempty"`
	EndValue *Val     `json:"endValue,omitempty"`
	Selector string   `json:"selector,omitempty"`
	// FieldFunc is the source form of the function a qualifier compares
	// (lower(name) in lower(name)=john); Field is empty for such a node.
	FieldFunc string `json:"fieldFunc,omitempty"`
	// Call is the source form of a function used as a predicate
	// (contains(tags, "x")); the node's type is "call".
	Call string `json:"call,omitempty"`
	// Fields lists the field paths a "call" node or a FieldFunc reads, so a
	// client can find them without parsing the source form. It is derived on
	// the way out and ignored on the way in.
	Fields []FieldPath `json:"fields,omitempty"`
	Left   *AST        `json:"left,omitempty"`
	Right  *AST        `json:"right,omitempty"`
	Expr   *AST        `json:"expr,omitempty"`
	Inner  *AST        `json:"inner,omitempty"`
	Base   *AST        `json:"base,omitempty"`
}

// FieldPath is a field name split on its dots.
type FieldPath []string

// Val is the JSON-serializable representation of a value.
type Val struct {
	Type     string `json:"type"`
	Raw      string `json:"raw"`
	Value    any    `json:"value"`
	Wildcard bool   `json:"wildcard,omitempty"`
	// Quoted records that a string was written as a "..." literal. A client
	// building a node may omit it: a string that would not read back as itself
	// unquoted is quoted on the way back regardless.
	Quoted bool `json:"quoted,omitempty"`
}

// AstToJSON converts an [ast.Expression] into a JSON-serializable structure.
func AstToJSON(expr ast.Expression) *AST {
	if expr == nil {
		return nil
	}
	switch e := expr.(type) {
	case *ast.BinaryExpr:
		op := "AND"
		if e.Op == token.Or {
			op = "OR"
		}
		return &AST{
			Type:  "binary",
			Op:    op,
			Left:  AstToJSON(e.Left),
			Right: AstToJSON(e.Right),
		}
	case *ast.UnaryExpr:
		return &AST{
			Type: "not",
			Expr: AstToJSON(e.Expr),
		}
	case *ast.QualifierExpr:
		n := &AST{
			Type:  "qualifier",
			Op:    token.OperatorSymbol(e.Operator),
			Field: []string(e.Field),
			Value: valueToJSON(&e.Value),
		}
		if e.EndValue != nil {
			n.EndValue = valueToJSON(e.EndValue)
		}
		if e.FieldFunc != nil {
			n.FieldFunc = ast.String(e.FieldFunc)
			n.Fields = fieldPaths(e.FieldFunc)
		}
		return n
	case *ast.FuncCallExpr:
		return &AST{
			Type:   "call",
			Call:   ast.String(e),
			Fields: fieldPaths(e),
		}
	case *ast.PresenceExpr:
		return &AST{
			Type:  "presence",
			Field: []string(e.Field),
		}
	case *ast.GroupExpr:
		return &AST{
			Type: "group",
			Expr: AstToJSON(e.Expr),
		}
	case *ast.SelectorExpr:
		return &AST{
			Type:     "selector",
			Selector: e.Selector,
			Base:     AstToJSON(e.Base),
			Inner:    AstToJSON(e.Inner),
		}
	default:
		return nil
	}
}

// fieldPaths lists the fields a call reads, in walk order.
func fieldPaths(fc *ast.FuncCallExpr) []FieldPath {
	paths := ast.Fields(fc)
	if len(paths) == 0 {
		return nil
	}
	out := make([]FieldPath, len(paths))
	for i, p := range paths {
		out[i] = FieldPath(p)
	}
	return out
}

// readCall reads a function call back from its source form.
func readCall(what, src string) (*ast.FuncCallExpr, error) {
	expr, err := parser.Parse(src, 0)
	if err != nil {
		return nil, fmt.Errorf("%s %q: %w", what, src, err)
	}
	fc, ok := expr.(*ast.FuncCallExpr)
	if !ok {
		return nil, fmt.Errorf("%s %q is not a function call", what, src)
	}
	return fc, nil
}

func valueToJSON(v *ast.Value) *Val {
	raw := v.Raw
	switch v.Type { //nolint:exhaustive // the other types' raw text is their literal
	case ast.ValueArith, ast.ValueFunc, ast.ValueFieldRef:
		// The parser's raw text is the source with its spaces removed, which
		// does not always read back (a space may have separated an operator
		// from an escaped operand). The printed form always does.
		raw = ast.StringValue(v)
	}
	return &Val{
		Type:     v.Type.String(),
		Raw:      raw,
		Value:    v.Any(),
		Wildcard: v.Wildcard,
		Quoted:   v.Quoted,
	}
}

// maxASTJSONLength bounds the JSON form of a tree. A tree is hundreds of times
// the size of the query it was read from (a short `f IN (...)` becomes one
// qualifier node per element, and indentation multiplies that again), so the
// bound is far above the query limit: it leaves room for any tree the parser
// builds under [DefaultMaxLength] and still caps what one call can cost.
const maxASTJSONLength = 1 << 20

// checkInputNesting refuses caller JSON too deep to decode safely.
//
// The refusal carries [parser.CodeNestingTooDeep], like the one on the tree
// path: a client switching on the code has no other way to tell a depth
// refusal from any other reason its record was rejected.
func checkInputNesting(what, data string) error {
	if depth := jsonNestingDepth(data); depth > maxStackNesting {
		return tooDeep(what, depth, maxStackNesting)
	}
	return nil
}

// maxStackNesting is how deep anything decoded here may nest, whatever the
// host allows.
//
// Recursion over a tree — decoding it, validating, printing, compiling — is
// what runs out, and under WASM the stack that runs out is JavaScript's: not
// a Go panic, so not something [Guard] can recover from. The module dies and
// stays dead.
//
// Measured, on the engine this ships to: 3,000 levels survive and 4,000
// crash. Half of the survivable depth leaves room for a smaller stack than
// the one measured, and sits far above the 130 the parser can reach at its
// default length limit.
const maxStackNesting = 1500

// maxNestingFor is how deep a tree built from a query of limit characters may
// be. It is the bridge's half of "a tree is held to what the parser could
// have built", applied to depth.
//
// Depth is not [parser.MaxNesting]. That counts what the *grammar* nests, and
// caps it at 128 — but a chain is not nesting. `a IN (1,2,…)`, a run of ORs
// and juxtaposed terms all parse into a left-deep spine as long as the chain,
// with no grammatical nesting at all, so a 4,800-character query legitimately
// yields a tree 600 deep. A constant bound refuses trees the parser had just
// produced, which is what the first version of this did.
//
// So it rides on the length limit instead: a query of n characters cannot
// build a spine longer than n, and grammatical nesting adds at most
// [parser.MaxNesting] levels on top. A host that raises the limit raises this
// with it — and a host that raises it far enough to threaten a stack could
// already do so through the parser, from a query string, which is the hole
// this does not pretend to close.
func maxNestingFor(limit int) int {
	if limit > maxASTJSONLength-parser.MaxNesting {
		return maxASTJSONLength
	}
	return limit + parser.MaxNesting
}

// jsonNestingDepth is the deepest run of open brackets in data, counted by
// walking the bytes rather than decoding them, so it costs one pass and no
// stack. Brackets inside a string are text, not structure.
func jsonNestingDepth(data string) int {
	depth, deepest := 0, 0
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		switch c := data[i]; {
		case escaped:
			escaped = false
		case inString && c == '\\':
			escaped = true
		case inString:
			if c == '"' {
				inString = false
			}
		case c == '"':
			inString = true
		case c == '{' || c == '[':
			depth++
			if depth > deepest {
				deepest = depth
			}
		case c == '}' || c == ']':
			depth--
		}
	}
	return deepest
}

func tooDeep(what string, depth, limit int) error {
	return parser.ErrorList{{
		Message: fmt.Sprintf("%s nests %d levels deep, the limit is %d", what, depth, limit),
		Code:    parser.CodeNestingTooDeep,
		Kind:    parser.ErrSyntax,
	}}
}

// tooLong is the parser's length-limit failure for a part of a JSON tree, so a
// client sees the same code whichever way an oversized query arrives.
func tooLong(what string, length, limit int) error {
	return parser.ErrorList{{
		Message: fmt.Sprintf("%s length %d exceeds maximum of %d characters", what, length, limit),
		Code:    parser.CodeQueryTooLong,
		Kind:    parser.ErrQueryTooLong,
	}}
}

// parsedTextFactor is how many times its source the printer may write text
// the parser reads back (a call, a function on the left, a value that is not
// a string): a space after each comma, and at most three characters for one
// where arithmetic over bare text is quoted and grouped (`+a` prints as
// `+"a"` inside its own parentheses). Four leaves room for all of it.
const parsedTextFactor = 4

// decoder reads a JSON tree back into an AST under a query length limit.
type decoder struct {
	// limit is the query length limit, in characters, that text copied
	// into the tree as written (a string value, a field name) is held to;
	// zero or less disables it, and the bounds below with it.
	limit int
	// parsedEach bounds one piece of text the parser reads back. written
	// and repeated bound all of it: the values and calls, each written once
	// in the query, and the functions on the left, which the parser
	// repeats. See [decoder.checkParsedLength].
	parsedEach        int
	written, repeated parsedBound
	// depth is how deep nodeToAST currently is, bounded by [maxNestingFor].
	// See [decoder.enter].
	depth int
}

// parsedBound is a running bound on text the parser reads back.
type parsedBound struct {
	what      string // what is bound, for the error
	used, max int    // in characters
}

func newDecoder(limit int) *decoder {
	d := &decoder{limit: limit}
	if limit > 0 {
		d.parsedEach = boundedProduct(parsedTextFactor, limit)
		d.written = parsedBound{what: "values and calls", max: d.parsedEach}
		d.repeated = parsedBound{what: "field functions", max: boundedProduct(limit, limit)}
	}
	return d
}

// boundedProduct is a*b for positive a and b, or the tree cap when the
// product would pass it: no text in a tree is longer than the tree, so a
// larger bound holds nothing, and stopping there keeps the product from
// overflowing.
func boundedProduct(a, b int) int {
	if a > maxASTJSONLength/b {
		return maxASTJSONLength
	}
	return a * b
}

// checkLength holds text that is printed as written to the query limit.
func (d *decoder) checkLength(what, text string) error {
	if n := utf8.RuneCountInString(text); d.limit > 0 && n > d.limit {
		return tooLong(what, n, d.limit)
	}
	return nil
}

// checkParsedLength holds text the parser reads back to what a query within
// the limit could have printed as, before it is read. Without it such text is
// bounded by the tree cap alone, and reading it is not linear: a megabyte of
// arithmetic in one value costs far more than a megabyte of nodes.
//
// One piece is held to [parsedTextFactor] times the limit, and so are the
// values and calls of a tree together: each is written once in the query, so
// a query within the limit has no more of them. A function on the left is
// the exception. The parser repeats it across the elements of an IN list
// (`f(x) IN (1, 2)` reads as two qualifiers, each carrying `f(x)`), so a
// query of n characters gives up to about n*n/3 characters of them, and
// they are held to the limit squared.
func (d *decoder) checkParsedLength(what, text string, all *parsedBound) error {
	if d.limit <= 0 {
		return nil
	}
	n := utf8.RuneCountInString(text)
	if n > d.parsedEach {
		return tooLong(what, n, d.parsedEach)
	}
	all.used += n
	if all.used > all.max {
		return tooLong(all.what, all.used, all.max)
	}
	return nil
}

// JSONToAST converts a JSON string back into an [ast.Expression]. The tree is
// untrusted: every part of it that [ast.String] prints as written is held to
// what the parser could have produced under maxLength (the query length
// limit in characters; zero or less disables it), so a tree that validates
// cannot print as a different query. Text the parser reads back is held to
// a small multiple of what such a query prints as, so the work of reading a
// tree is bound by the limit and not by the tree cap alone.
func JSONToAST(data string, maxLength int) (ast.Expression, error) {
	if len(data) > maxASTJSONLength {
		return nil, tooLong("AST JSON", len(data), maxASTJSONLength)
	}
	// Before decoding, not after: encoding/json recurses as it decodes, so a
	// tree deep enough to exhaust the stack does so inside Unmarshal, where
	// no check of ours has run yet. Under WASM that exhausts the JavaScript
	// call stack, which is not a Go panic and so is not something [Guard] can
	// recover from — the module dies and stays dead.
	//
	// Brackets rather than nodes, because a node can carry an arbitrarily
	// deep payload of its own: Val.Value is an any, so one qualifier with a
	// 5,000-deep value never reaches a second node. [decoder.enter] bounds
	// the nodes; this bounds everything.
	if depth := jsonNestingDepth(data); depth > maxStackNesting {
		return nil, tooDeep("tree", depth, maxStackNesting)
	}
	var node AST
	if err := json.Unmarshal([]byte(data), &node); err != nil {
		return nil, err
	}
	return newDecoder(maxLength).nodeToAST(&node)
}

// enter counts one level of the tree and refuses one past [maxNestingFor].
//
// A node is at least one JSON object, so [jsonNestingDepth] has already
// bounded this; it is the backstop that keeps the bound true of the tree
// itself rather than of the text it arrived in.
func (d *decoder) enter() error {
	d.depth++
	// Off with the rest when the host disables the length limit.
	if d.limit > 0 && d.depth > maxNestingFor(d.limit) {
		return tooDeep("tree", d.depth, maxNestingFor(d.limit))
	}
	return nil
}

func (d *decoder) leave() { d.depth-- }

func (d *decoder) nodeToAST(n *AST) (ast.Expression, error) {
	if n == nil {
		return nil, fmt.Errorf("nil node")
	}
	if err := d.enter(); err != nil {
		return nil, err
	}
	defer d.leave()
	switch n.Type {
	case "binary":
		var op token.Type
		switch n.Op {
		case "AND":
			op = token.And
		case "OR":
			op = token.Or
		default:
			return nil, fmt.Errorf("unknown logical operator %q", n.Op)
		}
		left, err := d.nodeToAST(n.Left)
		if err != nil {
			return nil, err
		}
		right, err := d.nodeToAST(n.Right)
		if err != nil {
			return nil, err
		}
		return &ast.BinaryExpr{Op: op, Left: left, Right: right}, nil
	case "not":
		inner, err := d.nodeToAST(n.Expr)
		if err != nil {
			return nil, err
		}
		return &ast.UnaryExpr{Op: token.Not, Expr: inner}, nil
	case "qualifier":
		op, ok := symbolToToken(n.Op)
		if !ok {
			return nil, fmt.Errorf("unknown operator %q", n.Op)
		}
		if op == token.Range && n.EndValue == nil {
			return nil, fmt.Errorf("operator %q needs an endValue", n.Op)
		}
		if err := d.checkFieldLength(n.Field); err != nil {
			return nil, err
		}
		val, err := d.jsonToValue(n.Value)
		if err != nil {
			return nil, err
		}
		q := &ast.QualifierExpr{
			Field:    ast.FieldPath(n.Field),
			Operator: op,
			Value:    *val,
		}
		if n.FieldFunc != "" {
			// The compared function is carried as its source text; read it
			// back through the parser as a standalone call.
			if err := d.checkParsedLength("fieldFunc", n.FieldFunc, &d.repeated); err != nil {
				return nil, err
			}
			fc, err := readCall("fieldFunc", n.FieldFunc)
			if err != nil {
				return nil, err
			}
			q.FieldFunc = fc
			q.Field = nil
		}
		if n.EndValue != nil {
			ev, err := d.jsonToValue(n.EndValue)
			if err != nil {
				return nil, err
			}
			q.EndValue = ev
			q.Operator = token.Range
		}
		return q, nil
	case "presence":
		if err := d.checkFieldLength(n.Field); err != nil {
			return nil, err
		}
		return &ast.PresenceExpr{Field: ast.FieldPath(n.Field)}, nil
	case "call":
		if err := d.checkParsedLength("call", n.Call, &d.written); err != nil {
			return nil, err
		}
		return readCall("call", n.Call)
	case "group":
		inner, err := d.nodeToAST(n.Expr)
		if err != nil {
			return nil, err
		}
		return &ast.GroupExpr{Expr: inner}, nil
	case "selector":
		// The selector name is printed as written, so it is one of the names
		// the parser reads, in the shape it reads them: @first and @last stand
		// alone, the others wrap an expression.
		switch n.Selector {
		case "first", "last":
			if n.Inner != nil {
				return nil, fmt.Errorf("selector %q takes no inner expression", n.Selector)
			}
		case "", "any", "all", "none":
			if n.Inner == nil {
				return nil, fmt.Errorf("selector %q needs an inner expression", n.Selector)
			}
		default:
			return nil, fmt.Errorf("unknown selector %q", n.Selector)
		}
		// A selector binds to the single term before the '@'. A base of any
		// other shape (a bare AND/OR/NOT, or none) would print as a query that
		// groups differently from this tree, so it is refused rather than
		// printed.
		if n.Base == nil {
			return nil, fmt.Errorf("selector needs a base expression")
		}
		switch n.Base.Type {
		case "qualifier", "presence", "call", "group", "selector":
		default:
			return nil, fmt.Errorf("selector base cannot be a %q node; wrap it in a group", n.Base.Type)
		}
		sel := &ast.SelectorExpr{Selector: n.Selector}
		base, err := d.nodeToAST(n.Base)
		if err != nil {
			return nil, err
		}
		sel.Base = base
		if n.Inner != nil {
			inner, err := d.nodeToAST(n.Inner)
			if err != nil {
				return nil, err
			}
			sel.Inner = inner
		}
		return sel, nil
	default:
		return nil, fmt.Errorf("unknown node type %q", n.Type)
	}
}

// jsonToValue rebuilds a value from its JSON form by reading its source text
// back through the parser, so the node carries everything the engine would
// have produced for it (a function call, an arithmetic tree, a field ref) and
// printing it writes text that parses to the same value.
//
// A string is the one type whose text is not its source: `raw` is the
// unescaped content. It stays bare only when the parser reads the bare text
// back as this very string (same content, same wildcard flag); anything else —
// a space, a keyword, a number-looking or boolean-looking word, a `*` that is
// meant literally — is quoted.
func (d *decoder) jsonToValue(v *Val) (*ast.Value, error) {
	if v == nil {
		return nil, fmt.Errorf("nil value")
	}
	if v.Type == "string" {
		// A string is printed as written (quoted or bare), so it is held
		// to the query limit; every other value is read back through the
		// parser, under the bounds for such text.
		if err := d.checkLength("value", v.Raw); err != nil {
			return nil, err
		}
		if s, ok := v.Value.(string); ok {
			if err := d.checkLength("value", s); err != nil {
				return nil, err
			}
		}
		return stringValue(v), nil
	}
	if v.Type == "list" {
		// A list is produced at match time, never by the parser: it has no
		// source text to read back, and its raw form would print unchecked.
		return nil, fmt.Errorf("a list value cannot be written in a query")
	}
	if err := d.checkParsedLength("value", v.Raw, &d.written); err != nil {
		return nil, err
	}
	parsed := readValue(v.Raw)
	if parsed == nil || !sameValueType(parsed.Type.String(), v.Type) {
		return nil, fmt.Errorf("value %q does not read back as %s", v.Raw, v.Type)
	}
	return parsed, nil
}

// stringValue is the string node for v, quoted unless its bare text reads back
// as the same string.
func stringValue(v *Val) *ast.Value {
	// `value` is the decoded content; `raw` may be its escaped source form
	// (a\(b), which is what the bare text must read back to.
	content := v.Raw
	if s, ok := v.Value.(string); ok {
		content = s
	}
	if !v.Quoted {
		if bare := readValue(v.Raw); bare != nil && bare.Type == ast.ValueString &&
			!bare.Quoted && bare.Str == content && bare.Wildcard == v.Wildcard {
			return bare
		}
	}
	// A quoted literal is never a pattern: a `*` inside quotes is a character.
	return &ast.Value{Type: ast.ValueString, Raw: content, Str: content, Quoted: true}
}

// readValue parses text in value position, or returns nil when it does not
// read as exactly one value.
func readValue(text string) *ast.Value {
	if text == "" {
		return nil
	}
	expr, err := parser.Parse("v="+text, len(text)+2)
	if err != nil {
		return nil
	}
	q, ok := expr.(*ast.QualifierExpr)
	if !ok || q.EndValue != nil {
		return nil
	}
	return &q.Value
}

// sameValueType reports whether the parsed type satisfies the declared one.
// The numeric types are one family: a client that declares 100 a float gets
// the integer the text says.
func sameValueType(parsed, declared string) bool {
	if parsed == declared {
		return true
	}
	numeric := func(t string) bool { return t == "integer" || t == "float" }
	return numeric(parsed) && numeric(declared)
}

// checkFieldLength holds a field path, as the printer writes it, to the
// query limit.
func (d *decoder) checkFieldLength(field []string) error {
	n := len(field) - 1 // the dots between segments
	for _, seg := range field {
		n += utf8.RuneCountInString(seg)
	}
	if d.limit > 0 && n > d.limit {
		return tooLong("field", n, d.limit)
	}
	return nil
}

// symbolToToken is the comparison operator a symbol names; ok is false for
// text that is not one.
func symbolToToken(op string) (tok token.Type, ok bool) {
	switch op {
	case "=":
		return token.Eq, true
	case "!=":
		return token.Neq, true
	case ">":
		return token.Gt, true
	case ">=":
		return token.Gte, true
	case "<":
		return token.Lt, true
	case "<=":
		return token.Lte, true
	case "..":
		return token.Range, true
	default:
		return token.Eq, false
	}
}

// ParseFields decodes a field-config JSON array, shared by the bridges so
// every client is held to the same rules. A field's type is its name
// ("decimal") or its number; a field that lists no operators gets the defaults
// for its type. A config that could only misbehave silently — a nameless or
// repeated field, an operator the language does not have — is an error.
func ParseFields(fieldsJSON string) ([]validate.FieldConfig, error) {
	var fields []validate.FieldConfig
	if err := checkInputNesting("field set", fieldsJSON); err != nil {
		return nil, fmt.Errorf("invalid fields config: %w", err)
	}
	if err := json.Unmarshal([]byte(fieldsJSON), &fields); err != nil {
		return nil, fmt.Errorf("invalid fields config: %w", err)
	}
	if err := checkFields(fields, ""); err != nil {
		return nil, err
	}
	return fields, nil
}

// checkFields fills in defaults and refuses a config that could only
// misbehave silently. in names the list whose elements these are, "" at the
// top, so an error inside a list says where it is.
func checkFields(fields []validate.FieldConfig, in string) error {
	where := ""
	if in != "" {
		where = fmt.Sprintf(" of list %q", in)
	}
	seen := make(map[string]bool, len(fields))
	for i := range fields {
		f := &fields[i]
		if f.Name == "" {
			return fmt.Errorf("invalid fields config: field %d%s has no name", i, where)
		}
		if seen[f.Name] {
			return fmt.Errorf("invalid fields config: field %q%s is declared twice", f.Name, where)
		}
		seen[f.Name] = true
		if f.AllowedOps == nil {
			f.AllowedOps = validate.DefaultOps(f.Type)
		}
		for _, op := range f.AllowedOps {
			if !knownOp(op) {
				return fmt.Errorf("invalid fields config: field %q%s lists unknown operator %q", f.Name, where, op)
			}
		}
		if f.Type != validate.TypeList {
			if len(f.Elements) > 0 || f.Selectors != nil {
				return fmt.Errorf("invalid fields config: field %q%s has elements or selectors but is not a list", f.Name, where)
			}
			continue
		}
		for _, sel := range f.Selectors {
			if !knownSelector(sel) {
				return fmt.Errorf("invalid fields config: field %q%s lists unknown selector %q", f.Name, where, sel)
			}
		}
		if err := checkFields(f.Elements, f.Name); err != nil {
			return err
		}
	}
	return nil
}

func knownSelector(name string) bool {
	for _, known := range ast.Selectors() {
		if known == name {
			return true
		}
	}
	return false
}

func knownOp(op validate.Op) bool {
	switch op {
	case validate.OpEq, validate.OpNeq, validate.OpGt, validate.OpGte, validate.OpLt,
		validate.OpLte, validate.OpRange, validate.OpWildcard, validate.OpPresence:
		return true
	}
	return false
}

// ValidationErrors lists each validation failure inside err as
// {code, message, offset, length, field, op}: the stable code a client renders
// its own wording from, the span to underline, and the field and operator the
// failure is about. It is empty when err carries no validation failure.
func ValidationErrors(err error) []map[string]any {
	return validationErrors("", err)
}

func validationErrors(query string, err error) []map[string]any {
	var list validate.ErrorList
	if !errors.As(err, &list) {
		var single *validate.Error
		if !errors.As(err, &single) {
			return nil
		}
		list = validate.ErrorList{single}
	}
	out := make([]map[string]any, len(list))
	for i, e := range list {
		out[i] = map[string]any{
			"code":    e.Kind.Code(),
			"message": e.Message,
			"offset":  e.Position.Offset,
			"length":  e.Position.Length,
			"field":   e.Field,
			"op":      e.Op,
		}
		if e.Hint != "" {
			out[i]["hint"] = e.Hint
		}
		if e.Fix != nil {
			if fix := fixPayload(query, e.Fix.Offset, e.Fix.Length, e.Fix.Text, e.Fix.Label, e.Field); fix != nil {
				out[i]["fix"] = fix
			}
		}
	}
	return out
}

// fixPayload is the edit a client can apply, or nil when the span is not a
// range of whole characters in query. mustEqual, when set, is the text the
// span has to be: a field correction that does not sit on that field is dropped.
func fixPayload(query string, offset, length int, text, label, mustEqual string) map[string]any {
	if text == "" || label == "" || offset < 0 || length < 0 || offset+length > len(query) {
		return nil
	}
	span := query[offset : offset+length]
	if !utf8.ValidString(query[:offset]) || !utf8.ValidString(span) {
		return nil
	}
	if mustEqual != "" && span != mustEqual {
		return nil
	}
	return map[string]any{
		"offset": offset,
		"length": length,
		"text":   text,
		"label":  label,
	}
}
