# sift

[![CI](https://github.com/heyllave/query/actions/workflows/ci.yml/badge.svg)](https://github.com/heyllave/query/actions/workflows/ci.yml)

`sift` is a pure Go query language library. It handles lexing, parsing, AST construction, validation, and evaluation of a unified query syntax used across all clients (CLI, Web UI, API, VS Code, WASM). Import `github.com/heyllave/query` and write `sift.Parse`.

Zero external dependencies. Compiles to WebAssembly.

**Documentation and a live playground: <https://heyllave.github.io/query/>**

A query has **two result domains**:

- **Boolean predicate** (the default) — `state=draft AND total>50000` evaluates to `true`/`false` against a record. Compile with `eval.Compile` and run with `Match`.
- **Value** — `(50000+1000)*1.1`, `now()-7d`, `upper(name)`, or a list — *computes and returns a value*. Compile with `eval.CompileValue` and run with `Eval`. See [Value Queries](#value-queries).

## Install

```bash
go get github.com/heyllave/query
```

## Packages

| Package | Purpose |
|---------|---------|
| `sift` | Top-level API: `Parse()`, `Validate()`, `ParseAndValidate()`, and one-shot `Match()` / `Eval()` |
| `sift/token` | Lexical token types and position tracking |
| `sift/ast` | AST nodes, `Visitor[T]` pattern, `Walk`, `String` |
| `sift/parser` | Lexer and recursive descent parser |
| `sift/validate` | Field configuration and AST validation |
| `sift/eval` | Compile-and-match engine (`Compile`/`Match`), value evaluation (`CompileValue`/`Eval`), functions, struct binding |
| `sift/complete` | Completion for a query being typed: what belongs at the cursor, and what the schema can suggest there |

**Lightweight core.** A host that only parses and validates — turning a query
into SQL, a filter, or JSON, and rejecting bad input — imports `token`, `ast`,
`parser`, `validate` and, optionally, `complete`. These never import the
evaluator, the CLI, or the WASM/C bridges, so none of that surface is compiled
into such a build. Importing the top-level `sift` package or `sift/eval`
brings in the evaluator and its functions. The boundary is enforced by a test
(`boundary_test.go`), and the whole module is zero-dependency.

## Quick Start

```go
// Parse
expr, err := sift.Parse("state=draft AND total>50000")

// Validate
fields := []validate.FieldConfig{
    {Name: "state", Type: validate.TypeText, AllowedOps: validate.TextOps},
    {Name: "total", Type: validate.TypeDecimal, AllowedOps: validate.NumericOps},
}
err = sift.Validate(expr, fields)

// Or compile and evaluate in one shot
prog, err := eval.Compile("state=draft AND total>50000", fields)
prog.Match(map[string]any{"state": "draft", "total": 60000}) // true
```

## Query Syntax

```
state=draft                                        # equality
state!=cancelled                                   # not equal
year>2020                                          # comparison (>, >=, <, <=)
total!>50000                                       # negated comparison (≡ NOT total>50000)
name=John*                                         # wildcard (prefix, suffix, contains)
name="John Doe"                                    # quoted string (spaces, special chars)
tire_size                                          # presence check
state=draft AND customer_id=customer_john-doe      # logical AND
state=draft total>1000                             # implicit AND (juxtaposition)
state=draft and customer_id=cust_jd                # keywords are case-insensitive (and/or/not/in)
(state=draft OR state=issued) AND total>50000      # grouping with precedence
state IN (draft, issued, paid)                     # IN shorthand (desugars to OR chain)
NOT state=cancelled                                # negation
created_at:2026-01-01..2026-03-31                  # date range
created_at>=now()                                  # function in value position
created_at>=now()-7d                               # arithmetic on dates/durations
total>=(50000+1000)*1.1                            # arithmetic with parens & precedence
total>=[base]*1.1                                  # field reference as an arithmetic operand
cpu>[cpu_limit]                                    # cross-field comparison
["line-item"]-1                                    # bracketed name with hyphen (value position)
created_at:daysAgo(30)..now()                      # functions on both ends of a range
ttl.duration>1d                                    # duration comparison
labels.dev=jane                                    # nested field access (flat key or nested map)
labels.example.com/team=platform                   # label keys: slashes and hyphens are part of a name
["billing address"]=remote                         # bracket-quoted name for spaces, dots or other chars
id=550e8400-e29b-41d4-a716-446655440000            # unquoted values with letters are never arithmetic
total>10 - 3                                       # whitespace around arithmetic is fine
created_at>=2026-01-01T10:00:00Z                   # datetime literal (RFC 3339)
name!=Jo*                                          # negated wildcard
code=a\*b                                          # \* \( \) \\ escape a literal character
lower(name)=john*                                  # function call as field transform
len(name)>5                                        # function in comparison
contains(tags, "urgent")                           # function with string-literal arg
contains(tags, category)                           # function comparing two fields
coalesce(nickname, name)="John"                    # nullish-style fallback via function
if(active, "on", "off")="on"                       # ternary-style via function
orders@first                                       # selector: list is non-empty
orders@(status=shipped)                            # selector: any element satisfies (EXISTS)
orders@all(status=shipped)                         # selector: every element satisfies
orders@none(status=cancelled)                      # selector: no element satisfies
```

## Compile and Evaluate

The `eval` package compiles a query into an executable program:

```go
import "github.com/heyllave/query/eval"

prog, err := eval.Compile("state=draft AND total>50000", fields)

// Match against a map
prog.Match(map[string]any{"state": "draft", "total": 60000}) // true

// Match with a custom accessor
prog.MatchFunc(func(field string) (any, bool) {
    return myRecord.Get(field)
})

// Inspect
prog.Fields()    // []ast.FieldPath{["state"], ["total"]}
prog.Stringify() // "state=draft AND total>50000"
prog.AST()       // ast.Expression
```

Evaluation semantics worth knowing:

- **Equality on text is case-insensitive** (`state=Draft` matches `"draft"`), as are wildcards.
- **A value that cannot be read as the literal's type never compares** — `n=0`, `n!=0` and `n<1` are all false when the record's `n` is `"abc"`, and `created_at<2026-01-01` is false for an unparseable date. Numbers compare exactly: every Go integer and float kind is read, and `price>3` against `3.5` is true.
- **A missing or nil field** makes any comparison false, including through functions: `len(name)>3` does not match a record without a name. The negated operators are the one exception by construction: `total!>5` is `NOT total>5`, so it is true for a record without a total; `NOT IN` is not (`state NOT IN (a, b)` is `state!=a AND state!=b`, false without a state, as in SQL).
- **Presence** (`name`) means the field exists and is non-empty: nil, `""` and an empty list or map count as absent.
- **Dotted fields** read the flat key `"labels.dev"` first, then descend nested maps (`data["labels"]["dev"]`). A key may itself contain dots: `labels.example.com/team` finds `data["labels"]["example.com/team"]`. Any map with string keys is descended, including `map[string]string` and the `map[any]any` a YAML decoder produces.
- **A date literal without a time is a whole day**: `created_at=2026-09-28` matches 13:45 on that day, not only midnight.
- **Literals follow the field's declared type**: `zip=90210` on a text field compares the text `"90210"`, and a quoted RFC 3339 string on a date field compares as a date. Arithmetic on a text or boolean field is a validation error (quote the value).

## Value Queries

A query can also *compute and return a value* rather than evaluate to a boolean. `eval.CompileValue` compiles a value expression — arithmetic, a function call, or a literal — and `Eval` returns the typed Go value:

```go
import "github.com/heyllave/query/eval"

// Arithmetic — precedence and grouping honored; integer division promotes to float
prog, _ := eval.CompileValue("(50000+1000)*1.1", nil)
v, _ := prog.Eval(nil)                       // 56100.00000000001 (float64)

// Functions over record fields (field refs reached through function args)
fields := []validate.FieldConfig{{Name: "name", Type: validate.TypeText, AllowedOps: validate.TextOps}}
prog, _ = eval.CompileValue("upper(name)", fields)
v, _ = prog.Eval(map[string]any{"name": "draft"})   // "DRAFT"

// Time arithmetic
prog, _ = eval.CompileValue("now()-7d", nil)
v, _ = prog.Eval(nil)                        // time.Time, seven days ago

// Lists — a function returning a slice is preserved as a collection
labels := eval.WithFunctions(eval.Func{Name: "labels",
    Call: func(...any) (any, error) { return []string{"urgent", "backend"}, nil }})
prog, _ = eval.CompileValue("labels()", nil, labels)
v, _ = prog.Eval(nil)                        // []any{"urgent", "backend"}
prog, _ = eval.CompileValue("len(labels())", nil, labels)
v, _ = prog.Eval(nil)                        // int64(2)
```

The result is the typed Go value: `int64`, `float64`, `string`, `bool`, `time.Time`, `time.Duration`, or `[]any` for a list. When an expression cannot resolve — division or modulo by zero, a missing field — `Eval` returns `eval.ErrNoValue` rather than a silently-wrong zero. (In a boolean predicate the same condition folds to a false comparison.)

`CompileValue` accepts the same options as `Compile` (`WithFunctions`, `WithAllowedFields`, `WithAllowedOps`, `WithMaxLength`, `WithCustomValidator`). Boolean predicates and value expressions have separate entry points — `Compile`/`Match` parse a predicate, `CompileValue`/`Eval` parse a value via `parser.ParseValue` — so a value expression never reaches the predicate engine and vice versa.

```bash
go run ./examples/value   # arithmetic, functions, time, lists, error handling
```

## Struct Binding

Compile against Go structs for type-safe evaluation:

```go
type Invoice struct {
    State     string    `sift:"state"`
    Total     float64   `sift:"total"`
    CreatedAt time.Time `sift:"created_at"`
    Internal  string    // no tag = not queryable
}

prog, err := eval.CompileFor[Invoice]("state=draft AND total>50000")
prog.MatchStruct(Invoice{State: "draft", Total: 60000}) // true
```

Every Go numeric kind is supported (signed and unsigned, any width, named types). A pointer field is dereferenced, and a nil pointer is a missing field. A `sift` tag on an unexported field is ignored, since reflection cannot read it.

```go

// Type mismatches caught at compile time:
_, err = eval.CompileFor[Invoice]("total=notanumber") // error: type mismatch
_, err = eval.CompileFor[Invoice]("Internal=secret")  // error: unknown field
```

## Built-in Functions

Functions can transform fields or act as boolean predicates:

```go
// String functions
lower(name)=john*         // case-insensitive match
upper(name)=JOHN          // uppercase transform
trim(description)=hello   // strip whitespace
len(name)>5               // string length

// String predicates (two field references)
contains(name, tags)      // field value contains other field's value
startsWith(name, prefix)  // prefix check
endsWith(name, suffix)    // suffix check

// Date functions
year(created_at)=2026     // extract year
month(created_at)=3       // extract month
day(created_at)=15        // extract day
hour(created_at)>=9       // hour of day, 0..23
minute(created_at)=0      // minute of hour, 0..59
second(created_at)=0      // second of minute, 0..59
weekday(created_at)=1     // day of week, Sunday=0..Saturday=6
isBusinessDay(created_at) // true Mon–Fri (weekends excluded)
addDays(created_at, 7)    // calendar-day arithmetic (value position)
addBusinessDays(created_at, 3) // add days, skipping weekends

// Date generators
// (use in eval context)
now()                     // current instant
today()                   // today, as a whole day: created_at=today()
                          // is anything created today, not just midnight
addDays(today(), -1)      // yesterday, as a whole day (today()-1d is an
                          // instant 24h back, which DST can move off the day)
daysAgo(7)                // this moment 7 days ago (an instant, not a day)

// Numeric functions
abs(balance)>=100         // absolute value (preserves int/float kind)
ceil(rate)                // round up; floor() rounds down
round(price, 2)           // round to N places (half away from zero)
sqrt(area)                // square root; pow(base, exp)
min(a, b, c)              // smallest; max(...) largest (variadic or over a list)

// List aggregations (value position)
count(tags)>=2            // element count
sum(amounts)>1000         // numeric total; avg(...) mean
first(tags)               // first/last element

// Type coercions (evaluation-time, not static casts)
int("42")                 // parse to int64; float(...), string(...)
```

Every built-in declares its argument count and its signature — what each parameter takes and what the result is — so `lower(a, b)`, a misspelled name, `month(12)` (month takes a date) or `createdAt=len(name)` (a number compared with a date field) is a compile error with a hint, rather than a predicate that is silently false. A built-in given a missing field (nil) resolves to no value, so `len(name)>3` does not match a record without a name.

## Custom Functions

Register domain-specific functions:

```go
prog, err := eval.Compile("wordCount(description)>3", fields,
    eval.WithFunctions(eval.Func{
        Name:  "wordCount",
        Arity: eval.Exactly(1), // checked at compile time; omit to leave unchecked
        Call: func(args ...any) (any, error) {
            if args[0] == nil {
                return nil, nil // a missing field resolves to no value
            }
            s := strings.TrimSpace(fmt.Sprint(args[0]))
            return int64(len(strings.Fields(s))), nil
        },
    }),
)
```

A call to a function that is not registered, or with an argument count outside its `Arity` (`eval.Exactly`, `eval.AtLeast`, `eval.Between`), is a compile error (`eval.ErrUnknownFunction`, `eval.ErrArity`) rather than a predicate that is silently false. A function that returns `nil` or an error resolves to no value, so the surrounding comparison is false; an error from a nested call propagates the same way.

A custom function may also declare a `Signature` (`validate.Signature`) naming the kind each parameter takes and the kind its result is; calls are then type-checked the way the built-ins are. Without one, calls are checked for arity and nothing else.

Disable built-ins if you want full control:

```go
prog, err := eval.Compile(q, fields,
    eval.WithNoBuiltins(),
    eval.WithFunctions(myFunc1, myFunc2),
)
```

## Query Restrictions

Sandbox queries for different user roles or API contexts:

```go
// Public API: only allow specific fields
prog, err := eval.Compile(q, fields,
    eval.WithAllowedFields("state", "total", "year"),
)

// Read-only: only equality checks
prog, err := eval.Compile(q, fields,
    eval.WithAllowedOps(validate.OpEq, validate.OpNeq),
)

// DoS protection: limit nesting depth and query length
prog, err := eval.Compile(q, fields,
    eval.WithMaxDepth(3),
    eval.WithMaxLength(256),
)
```

The restrictions are enforced inside the validator, after field resolution, so they also bind a custom validator installed with `WithCustomValidator`, and they apply to fields referenced inside function arguments and bracketed field references.

`WithAllowedOps` governs every comparison, including one whose left side is a function (`lower(name)=x`). A field's own `AllowedOps` bounds every way a query can read the field, not only `field op value`:

- **Through a function** the operator must be in the field's list (`trim(secret)=a*` needs the wildcard operator on `secret`). A text field has no ordering operators of its own, so ordering a function's result (`len(name)>5`, `lower(name)>=m`) is allowed exactly when the field allows wildcards, which reveal as much.
- **On the value side** (`name=[secret]`, `total>len(secret)`) the referenced field is checked against the same operator, mirrored.
- **A predicate function** (`startsWith(secret, "a")`, `contains(tags, "x")`) needs the wildcard operator on each text field it reads and `=` on any other field, and the same operator in `WithAllowedOps` when that is set.

So a field declared with only `=` can be tested for equality and nothing else.

`WithMaxDepth` measures nesting (groups, negations, selectors and alternating connectives), not length: `a AND b AND c AND d` and an `IN` list of any size have depth 2. Use `WithMaxLength` to bound length.

The built-in day-count functions (`daysAgo`, `addDays`, `addBusinessDays`) accept at most ±`eval.MaxCalendarDays` days (about 10,000 years). `addBusinessDays` skips whole weeks arithmetically outside the span of the holiday list, so its cost does not grow with the count.

Independently of `WithMaxLength`, the parser refuses a query that nests groups, negations, selectors, parenthesised values or function calls more than `parser.MaxNesting` (128) levels deep (`nestingTooDeep`).

That bounds *nesting*, not the tree. A chain is not nesting: `a IN (1,2,…)`, a run of `OR`s and a run of juxtaposed terms each parse into a left-deep spine as long as the chain, which walking the tree recurses down. A length limit bounds the chain, but only to the length it allows: at a limit of a few thousand characters a query can still build a tree deep enough to exhaust the stack, and disabling the limit removes the bound entirely. Keep `WithMaxLength` set, and modest — the default 256 is comfortably safe.

A **tree posted to a bridge** is bounded separately, and not by either of those. The WASM and C entry points refuse JSON nesting more than **1,500 levels** deep (`nestingTooDeep`), whatever `maxLength` is set to. The figure is measured rather than chosen — 3,000 survives and 4,000 crashes — and it is fixed, because the stack it protects does not grow with the length limit. Under WASM the stack that runs out is JavaScript's, which is not a Go panic and so cannot be recovered: the module dies for the life of the page.

The parser and the bridge therefore disagree at the margin. A host that raises `maxLength` well past the default can write a chain longer than 1,500 links, which parses but is refused on the way back out: `a IN (…)` with 1,600 values at a `maxLength` of 4,000 builds a tree 1,601 deep. Refusing is the safe side, and at the default limit nothing can reach it; [#35](https://github.com/signadot/sift/issues/35) tracks making the two agree.

A consumer that only parses and validates, then translates the tree itself (to SQL, to an API filter), should also name the functions it can translate. The validator otherwise accepts any function name, because which functions exist is the evaluator's business:

```go
v := validate.New(fields,
    validate.WithAllowedFunctions("lower", "now"), // none listed: no functions at all
)
err := v.Validate(expr) // upper(name)=X fails with code functionNotAllowed, positioned at upper
```

## Custom Validation Rules

For rules beyond field/type/op checks (per-tenant access, cross-field
constraints, value ranges), implement `validate.AstValidator` and install it
via `eval.WithCustomValidator` (or `validate.WithCustomValidator` if you are
using the `validate` package directly):

```go
type tenantValidator struct {
    tenantID string
    fields   map[string]validate.FieldConfig
    denied   map[string]bool
}

// GetFieldConfig overrides the static config. Returning (_, false) marks
// the field as unknown — even if declared statically. Use this for
// per-tenant field allow/denylists.
func (t *tenantValidator) GetFieldConfig(name string) (validate.FieldConfig, bool) {
    if t.denied[name] {
        return validate.FieldConfig{}, false
    }
    cfg, ok := t.fields[name]
    return cfg, ok
}

// ValidateCustomRules runs once on the root after built-in checks.
// Walk the AST to implement cross-field rules, value ranges, etc.
func (t *tenantValidator) ValidateCustomRules(node ast.Expression) error {
    var start, end *ast.QualifierExpr
    ast.Walk(node, func(e ast.Expression) bool {
        if q, ok := e.(*ast.QualifierExpr); ok {
            switch q.Field.String() {
            case "start_date": start = q
            case "end_date":   end = q
            }
        }
        return true
    })
    if start != nil && end != nil && !start.Value.Date.Before(end.Value.Date) {
        return fmt.Errorf("start_date must be before end_date")
    }
    return nil
}

prog, err := eval.Compile(q, fields, eval.WithCustomValidator(&tenantValidator{...}))
```

Errors returned from `ValidateCustomRules` are merged into the validator's
`ErrorList` alongside built-in errors. Returning a `*validate.Error` or
`validate.ErrorList` preserves positions and kinds; any other error is wrapped
as `ErrCustomRule` anchored at the root position.

See [`examples/customvalidator/`](examples/customvalidator/) for a complete
runnable example covering all three use cases.

## Code Generation via Visitor

Implement `ast.Visitor[T]` to transform the AST into any target:

```go
// columns is the allowlist: the only text a query can put into the SQL.
var columns = map[string]string{
    "state": "invoices.state",
    "total": "invoices.total",
}

type sqlVisitor struct {
    params []any
    err    error
}

func (v *sqlVisitor) VisitBinary(e *ast.BinaryExpr) string {
    left := ast.Visit[string](v, e.Left)
    right := ast.Visit[string](v, e.Right)
    if e.Op == token.And {
        return left + " AND " + right
    }
    return left + " OR " + right
}

func (v *sqlVisitor) VisitQualifier(e *ast.QualifierExpr) string {
    col, ok := columns[e.Field.String()]
    if !ok {
        v.err = fmt.Errorf("field %q cannot be queried", e.Field.String())
        return ""
    }
    v.params = append(v.params, e.Value.Any())
    return fmt.Sprintf("%s %s $%d", col, output.SQLOperator(e.Operator, false), len(v.params))
}
// ... implement remaining 5 methods ...

v := &sqlVisitor{}
where := ast.Visit[string](v, expr)
// "invoices.state = $1 AND invoices.total > $2", params: ["draft", 50000]
```

A field name is text the query supplies: `["1=1 OR state"]=x` parses, and a field declared `Nested` accepts any key under it, so a name is not safe to write into SQL even after validation. Look every field up in your own table, bind a nested key as a parameter, map every function through a table of its own, and bind every value. [`examples/sql`](examples/sql/) is the complete version.

See [`examples/`](examples/) for complete implementations of SQL, JSON, filter function, and struct binding visitors.

## AST Utilities

```go
ast.Fields(expr)      // []FieldPath — all referenced fields, including inside functions and [refs]
ast.Qualifiers(expr)  // []*QualifierExpr — all field=value pairs
ast.Calls(expr)       // []*FuncCallExpr — every function call, wherever it appears
ast.IsSimple(expr)    // bool — single condition (no AND/OR)?
ast.Depth(expr)       // int — nesting depth (a chain of one connective is one level)
ast.Walk(expr, fn)    // depth-first traversal; visits function calls in field, value and argument position
ast.String(expr)      // round-trip back to query string
```

`ast.String(parse(q))` re-parses to the same tree: names outside the identifier alphabet print in the `["..."]` form, and unquoted values that would not lex back as one token print quoted. A function-wrapped qualifier (`lower(name)=john`) has `FieldFunc` set and an empty `Field`; it prints with its function.

## Selectors (list fields)

Selectors apply a predicate to a list-valued field. Six forms are supported:

```
items@first              # list exists and has ≥ 1 element
items@last               # list exists and has ≥ 1 element (distinct for codegen)
orders@(status=shipped)  # EXISTS: at least one element satisfies the inner
orders@any(status=shipped)   # alias of @(...)
orders@all(price>0)      # universal: every element satisfies inner
orders@none(status=cancelled) # no element satisfies inner
```

Semantics on edge cases:

| Selector | Empty list | Missing field |
|----------|------------|---------------|
| `@first` / `@last` | `false` | `false` |
| `@(...)` / `@any(...)` | `false` | `false` |
| `@all(...)` | `true` (vacuously) | `false` |
| `@none(...)` | `true` | `true` (≡ empty list) |

Element shapes inside `@(...)`, `@any`, `@all`, `@none`:

- `map[string]any` — inner fields resolve by key: `orders@(status=shipped)` reads `"status"` on each map.
- Struct with `sift:"..."` tags — inner fields resolve by tag, same contract as `StructAccessor`.
- Any other type (primitives, untyped slices) — inner field lookups return `(nil, false)` and do not match.

Validation of list fields only requires the field to be declared. `OpPresence` is not required for a field used as a selector base.

Composition works as expected:

```
(orders@(status=shipped) OR orders@(status=delivered)) AND total>500
NOT line_items@(price>100)
orders@all(price>0) AND orders@none(status=cancelled)
```

Codegen via `Visitor[T]` is the consumer's responsibility — the library does not translate selectors into SQL `EXISTS` or JSON path queries. See `ast.VisitSelector` to plug in your target. `examples/sql/main.go` shows a translation to `EXISTS` / `NOT EXISTS` correlated subqueries.

## Completion

`sift.Complete` tells a search box what to suggest at the cursor of a query that is still being typed. It answers from the schema, so it needs no network and never suggests what validation would refuse:

```go
fields := []validate.FieldConfig{
    {Name: "status", Type: validate.TypeText, AllowedOps: validate.TextOps,
        Values: []string{"ready", "not ready", "failed"}},
    {Name: "cluster", Type: validate.TypeText, AllowedOps: validate.TextOps},
}

c := sift.Complete("status=", 7, fields, sift.WithStrict())
// c.Slot  = value, c.Field = "status"
// c.Items = ready, "not ready", failed   (a value with a space comes quoted)
```

Values that live in your own data go through `Offer`, which writes each candidate the way the grammar needs it:

```go
c = sift.Complete("cluster=", 8, fields, sift.WithStrict())
if c.Slot == parser.SlotValue && c.Field == "cluster" {
    c.Items = c.Offer("prod", "staging us", "812") // prod, "staging us", "812"
}
```

The TypeScript client has the same calls (`complete`, `offer`, `applyCompletion`) for use in the browser, and the C library has `QueryComplete` and `QueryOffer`. See the [completion guide](https://heyllave.github.io/query/completion/).

## Other Languages

JavaScript and TypeScript use the npm package in `clients/npm`, which runs the Go engine compiled to WASM. Every other language uses the C shared library in `clients/ffi`:

```bash
make -C clients/ffi build   # libquery.so / libquery.dylib and libquery.h
make -C clients/ffi test    # the shared corpus, run from Python through the library
```

Each of the eight functions (`QueryParse`, `QueryValidate`, `QueryStringify`, `QueryParseAndValidate`, `QueryMatch`, `QueryEval`, `QueryComplete`, `QueryOffer`) takes one JSON object as a C string and returns one, which the caller frees with `QueryFree`. They are safe to call from many threads, never return `NULL` and never abort the process. `clients/ffi/conformance_test.py` is a complete binding in about forty lines:

```python
lib.call("QueryMatch",
         query="labels.team=payments AND replicas>=2",
         fields=[{"name": "labels", "type": "text", "nested": True},
                 {"name": "replicas", "type": "integer"}],
         record={"labels": {"team": "payments"}, "replicas": 3})
# {"result": true}
```

A field's `type` is its name (`text`, `integer`, `decimal`, `boolean`, `date`, `datetime`, `duration`); a field that lists no `allowedOps` gets the operators that suit its type. Failures carry `error` (English, for logs) and a list of coded entries with the span to underline: `errors` for syntax, `validationErrors` for validation. Both bridges are thin wrappers over one implementation (`internal/bridgejson`), so the JavaScript and C results cannot differ.

## Stability

What a caller can rely on, and what holds the library to it:

| Promise | Held by |
|---|---|
| A query keeps its meaning. | `internal/bridgejson/testdata/golden.jsonl` records, for several hundred queries, the printed form and the JSON tree, or the error codes. Any change shows up as a diff of that file and has to be made on purpose (`go test ./internal/bridgejson -run TestGolden -update`). |
| Error codes never change once shipped. | The same file, plus `parser/code_test.go`, which requires an input for every code. English messages and hints may be reworded. |
| Every client agrees. | `conformance/corpus.json` runs against the Go API, the bridge envelopes, the JavaScript client and the C library. |
| The evaluator agrees with SQL. | `conformance/sql` runs every case through the evaluator and a real SQLite database. |
| No input panics, and printing a query gives a query that parses to the same tree. | Four fuzz targets, run on every push and for longer every week. |
| A compiled program is safe to share between goroutines. | Race-detector runs of concurrent `Match` and `Validate`. |
| A record cannot crash the evaluator. | `eval/robust_test.go` matches against channels, functions, nil pointers, NaN, cyclic maps and other values a real record should never hold. |
| The host's own functions cannot crash it either. | A panic inside a function registered with `WithFunctions` becomes an error from that call. |
| It behaves the same everywhere Go runs. | CI runs the tests on Linux, macOS and Windows, on the oldest supported Go and the newest, and on a 32-bit build. |

Limits that apply to every query: 256 characters unless `WithMaxLength` says otherwise, `parser.MaxNesting` (128) levels of nesting, and ±`eval.MaxCalendarDays` for day arithmetic. A tree posted to the WASM or C bridge is bounded separately, at 1,500 levels of JSON nesting whatever the length limit says. A query runs in time proportional to its length and the size of the record; there are no loops, no recursion and no user-defined functions in the language.

Pin a tag (`go get github.com/heyllave/query@v0.5.0`). Before `v1.0.0` the Go API may still change between minor versions; the changelog lists every such change. From `v1.0.0` on, versions follow semantic versioning: the grammar, the error codes, the JSON tree and the exported Go API only change incompatibly in a major version. See `SECURITY.md` for what counts as a vulnerability and how to report one.

## Operators

| Operator | Allowed Types | Description |
|----------|--------------|-------------|
| `=` | all | Equality or wildcard match (`name=John*`) |
| `!=` | all | Not equal (`name!=Jo*` negates the wildcard) |
| `>` `>=` `<` `<=` | number, date, duration | Comparison |
| `!>` `!>=` `!<` `!<=` | number, date, duration | Negated comparison (`total!>50000` ≡ `NOT total>50000`; missing field is `true`) |
| `..` | number, date, duration | Inclusive range (`field:start..end`) |
| `IN` | all literal types | List shorthand (`state IN (draft, issued)` desugars to OR chain) |
| `NOT IN` | all literal types | `state NOT IN (draft, issued)` desugars to `state!=draft AND state!=issued` (false for a missing field) |
| `<field>` (bare) | any | Presence — field exists and is non-empty (nil, `""`, empty list/map are absent) |
| `@first` `@last` | list | Non-emptiness |
| `@(...)` `@any(...)` | list | EXISTS — at least one element satisfies |
| `@all(...)` | list | Universal — every element satisfies (empty list is vacuously true) |
| `@none(...)` | list | No element satisfies (missing field ≡ empty list) |
| `+` `-` `*` `/` `%` | numeric, date±duration, duration*number | Arithmetic in value position; precedence `* / % > + -`, parens override |
| `[field]` | any | Field reference in value position — an arithmetic/comparison operand (`[base]*1.1`, `cpu>[cpu_limit]`); `["name"]` for hyphen/space/dot names |
| `NOT` | expression | Boolean negation (case-insensitive) |
| `AND` | expressions | Logical AND, higher precedence than OR (juxtaposition is implicit AND) |
| `OR` | expressions | Logical OR (case-insensitive) |

## Strengths

- **URL-native syntax** — `state=draft AND total>50000` works directly in `?q=` params. No quotes, no `==`, no `&&` (writing `==`, `=>` or `<>` is a parse error, not a comparison against the text `=draft`).
- **Zero dependencies** — stdlib only. Compiles to WASM without issues.
- **Compile-time type safety** — `CompileFor[T]` catches field name typos and type mismatches before any data is evaluated.
- **Multi-target code generation** — one AST, many outputs. The `Visitor[T]` pattern makes it trivial to generate SQL, JSON, React components, or filter functions.
- **Query sandboxing** — `WithAllowedFields`, `WithAllowedOps`, `WithMaxDepth` let you expose different query capabilities to different user roles.
- **Built-in + custom functions** — string (`lower`, `contains`), date-component (`year`, `hour`, `weekday`), numeric math (`abs`, `round`, `min`/`max`), and list aggregation (`count`, `sum`, `avg`) families out of the box; register your own with `WithFunctions`.
- **Rich value types** — native support for dates (`2026-01-01`), durations (`1d`, `4h`), wildcards (`John*`), and ranges (`field:start..end`).
- **Struct binding** — `sift:"field_name"` tags on Go structs auto-generate field configs.
- **Round-trip fidelity** — `ast.String(ast.Parse(q)) == q` for all normalized queries.
- **TypeScript package** — full type definitions, visitor pattern, and WASM loader for browser/Node.js.
- **Any other language** — a C shared library (`clients/ffi`) exposes the same engine with the same JSON contract to anything that can call C.
- **Cross-language conformance** — the Go API, the JavaScript client over WASM and a Python runner over the C library all run one shared corpus in CI, so drift between them fails the build.

## Scope

The language covers most of what general-purpose expression engines offer for filter queries, while staying URL-safe and statically validatable. The lists below describe what's in scope and what's deliberately out.

### Supported

- **String literals in function args** — `contains(name, "urgent")`.
- **Functions in value position** — `created_at>=now()`, `total>=threshold()`.
- **Value-returning queries** — a query can compute and return a value (number, string, time, duration, or list), via `eval.CompileValue` → `Eval`, in addition to boolean predicates; see [Value Queries](#value-queries).
- **Lists as values** — a function returning a slice is preserved as a list (`labels()` → `[]any{...}`); `len()` counts list elements; element extraction is a function (`first(tags)`), not a selector.
- **Quoted strings** — `field="hello world"` with `\"`, `\\`, `\n`, `\t`, `\r` escapes.
- **`IN` shorthand** — `state IN (draft, issued, paid)` desugars to an OR chain, and `state NOT IN (...)` to an AND chain of `!=`. The left side may be a function: `lower(name) IN (a, b)`.
- **Calls need no space** — a function call is a name directly followed by `(`. With a space it is a term and a group: `urgent (state=open OR state=new)` is `urgent AND (...)`.
- **Case-insensitive keywords** — `and`/`or`/`not`/`in` accepted in any case.
- **Negated comparisons** — `total!>50000` desugars to `NOT total>50000`; missing-field safe. The same holds through a function: `len(name)!>5`.
- **Negated wildcards** — `name!=Jo*` is the negation of the pattern on a present field; `output.SQLOperator` renders it as `NOT LIKE`.
- **Datetime literals** — `created_at>=2026-01-01T10:00:00Z` (RFC 3339, optional fraction and zone) is an instant. A quoted timestamp on a date field is read the same way.
- **Day literals** — a date without a time (`created_at=2026-09-28`) denotes the whole UTC day: `=` matches any instant in it, `!=` any instant outside it, `<=` anything before its end, `>` anything at or after its end, and a range `created_at:2026-01-01..2026-01-31` covers all of the 31st. A value stored at midnight reads the same either way, so pure date fields are unaffected. SQL backends should lower `=` on a day literal to `>= day AND < day+1` (see `examples/sql`). On a field declared as a date, the day may be written without its leading zeros, `created_at=2026-9-5`; anywhere else that run is the subtraction it looks like, and a text or number field refuses it (see the Grammar page).
- **Non-ASCII terms** — a bare word may contain any non-ASCII character (`café`, `日本`), in field position or as a value. Unicode spaces (no-break, ideographic) separate terms like an ASCII space.
- **Addresses and versions are one value** — a digit run with more than one dot is not a number, so `ip=10.0.0.1/24` is the string `10.0.0.1/24`, not a division.
- **Signed literals in arguments and lists** — `addDays(d, -7)`, `n IN (-1, 2)`; wildcards are allowed in `IN` lists too. Arguments may be arithmetic (`addDays(d, 1-8)`), and an operand may be signed (`n>10*-3`).
- **Escapes in unquoted values** — `\*`, `\(`, `\)` and `\\` stand for the literal character, including inside a wildcard pattern (`a\*b*` matches values starting with `a*b`).
- **Unquoted values that contain letters are strings** — a UUID, a version (`1.2.3-beta`) or an e-mail address is one value even when it contains `-`, `+` or `/`; only runs made purely of numbers, operators, durations, parens, `[refs]` and calls are arithmetic. `10-3`, `10 - 3` and `10+3` all compute.
- **Arithmetic in value position** — `total>=50000*1.1`, `created_at>=now()-7d`, `(50000+1000)*1.1` with `* / % > + -` precedence and paren override. Operands may be numeric literals, durations, dates, function results, and bracketed field references.
- **Field references in value position** — a field is referenced in brackets, `[base]`, as an arithmetic operand (`total>=[base]*1.1`) or a comparison operand. The bracket disambiguates from hyphenated bareword field names; use the quoted form `["line-item"]` for names with spaces or dots.
- **Field names** — identifiers may contain letters, digits, `_`, `-` and `/` (`labels.example.com/team`); any other name is written `["billing address"]` or `"billing address"` in field position. The reserved words `true`, `false` and `in` may be field names anywhere; `and`, `or` and `not` only when an operator follows (`not=1`).
- **Cross-field comparison** — compare two fields by referencing the right-hand one: `cpu>[cpu_limit]`, `start<[end]`. A missing right-hand field makes the comparison false.
- **Implicit AND** — `state=draft total>1000` parses identically to the explicit form.
- **Array quantifiers** — `@all(inner)`, `@any(inner)` (alias for `@(...)`), `@none(inner)` complement `@first` / `@last`.
- **Ternary / nullish** — `if(cond, a, b)` and `coalesce(a, b, c)` built-ins.
- **Numeric / date / duration literals in function args** — `addDays(start, 7)`, `daysAgo(30)`.
- **Numeric math built-ins** — `abs`, `ceil`, `floor`, `round` (half away from zero), `sqrt`, `pow`, and variadic/list `min` / `max`. Operations with no real result (`sqrt` of a negative, `pow` overflow, `min`/`max` of an empty list) resolve to no value, so a comparison against them is false.
- **Time-component extractors** — `hour`, `minute`, `second`, and `weekday` (Sunday=0 .. Saturday=6, matching cron) complement `year` / `month` / `day`. A recurrence schedule is then a predicate over `now()`, e.g. `weekday(now())>=1 AND weekday(now())<=5 AND hour(now())>=9`.
- **Business days** — `isBusinessDay(date)` is true Monday–Friday; `addBusinessDays(date, n)` moves `n` days forward (or back for negative `n`) skipping weekends. Public holidays are calendar- and locale-specific and stay out of scope — register a custom function for those.
- **List aggregations** — `count`, `sum`, `avg`, `first`, `last` reduce a list to a value; `contains(list, x)` tests membership. `avg`/`first`/`last` of an empty list resolve to no value; `sum` of an empty list is 0.
- **Type coercions** — `int`, `float`, `string` coerce a value at evaluation time. These are coercion *hints*, not statically-checked casts; an unparseable input resolves to no value.

### Out of scope (no plans to add)

These features would compromise the URL-safe identity or the static-validation contract:

- **String concatenation** — `firstName + " " + lastName` is not a query. Build the string in a custom function instead.
- **Bareword field references in arithmetic** — `total>=base*1.1` (without brackets) is not supported, because a bareword would collide with hyphenated field names (`customer-id`). Bracket the reference instead: `total>=[base]*1.1`.
- **Text-pattern and string-construction functions** — regular-expression match, `replace`, `split`, `substr`, `indexOf`, and `join` are intentionally excluded from the built-in set: their primary arguments are patterns, delimiters, or arbitrary text that would require quoting and `%`-encoding in a `?q=` param, breaking the URL-safe identity. Register them with `WithFunctions` when a non-URL consumer needs them.

### Performance characteristics

Not language features, but worth knowing before deploying at scale:

- **Closure-based eval** — the eval engine compiles to a closure tree once, then runs it per record; there is no bytecode VM. A compiled `Program` is reusable and concurrency-safe, so the model is compile once, match many. A bytecode compiler could squeeze more from the absolute hottest paths, but the closure tree already evaluates a typical predicate in tens of nanoseconds.
- **Reflection in struct binding** — `CompileFor[T]` / `MatchStruct` use reflection to read struct fields. The per-type tag lookup is computed once and cached, so steady-state matching is a map lookup plus a field read (no tag parsing or map building per record). When fields are already in a `map[string]any`, `Match` avoids reflection entirely.

## Comparison with expr-lang/expr

| Feature | query | expr-lang/expr |
|---------|-------|---------------|
| **Use case** | Search bars, URL params, API filters | Business rules, computed fields, templates |
| **Syntax** | `state=draft AND total>50000` | `state == "draft" && total > 50000` |
| **URL-safe** | Yes (no quotes, no special chars) | No (requires URL encoding) |
| **Wildcards** | `name=John*` native | Regex or custom function |
| **Ranges** | `created_at:2026-01-01..2026-03-31` | Manual `>=` and `<=` |
| **Presence** | `tire_size` | `tire_size != nil` |
| **Quoted strings** | `name="John Doe"` with `\"`, `\n`, etc. | `"John Doe"` |
| **IN list** | `state IN (draft, issued)` | `state in ["draft", "issued"]` |
| **Negated comparisons** | `total!>50000` (≡ `NOT total>50000`) | `!(total > 50000)` |
| **Case-insensitive keywords** | `and`/`or`/`not`/`in` in any case | Lowercase keywords |
| **Functions in value position** | `created_at>=now()` | `createdAt >= now()` |
| **String literals in func args** | `contains(name, "urgent")` | `contains(name, "urgent")` |
| **Field validation** | Per-field type + operator config | Struct-based type checking |
| **Code generation** | `Visitor[T]` for SQL/JSON/React/etc. | Not designed for this |
| **Dependencies** | Zero (stdlib only) | reflect, unsafe, internal |
| **WASM** | First-class target | Possible but heavy |
| **Functions** | Built-in + custom registry | Rich expression language |
| **Arithmetic** | `total>=50000*1.1`, `now()-7d` (literals/durations/dates/calls; no field refs) | Full arithmetic including field refs |
| **String operations** | Via functions (`lower`, `len`, `contains`); no concatenation | Native (`+`, `contains`, etc.) |
| **Ternary/nullish** | Via `if()` and `coalesce()` builtins | `?:`, `??` |
| **Array operations** | `@(...)` / `@any` / `@all` / `@none` selectors | `map`, `filter`, `all`, `any` |
| **Implicit AND** | `state=draft total>1000` works | `&&` required |
| **Maturity** | New | Battle-tested, years of production |

**Choose this library** when you need a search/filter language for end users (search bars, `?q=` params, API filters) with multi-target code generation and query sandboxing.

**Choose expr-lang** when you need a general-purpose expression engine for business rules, computed fields, or template evaluation where the full power of arithmetic, arrays, and ternary operators matters.

## CLI — `sift explain`, `filter`, `eval`, `map`

`sift filter`, `sift eval` and `sift map` run a query over JSON records from a pipe, the way `jq` does. Records are one object per line or one array; the fields a query names are typed from the records unless `--schema` gives a field list.

```bash
sift filter 'state=draft AND total>50000' < events.jsonl             # matching records, unchanged
sift eval -r 'upper([name])' < events.jsonl                           # one value per record
sift map 'id, total=[total]*1.1, team=[labels.team]' < events.jsonl  # one reshaped object per record
yq -o json '.events[]' data.yaml | sift filter 'created_at>=now()-7d' | jq '{id}'
```

The `sift explain` command parses a query expression and visualizes the AST for debugging:

```bash
go run ./cmd/sift explain "status=active AND priority>3"
```

```
AndExpr
├── QualifierExpr (=)
│   ├── Field: status
│   └── Value: active (string)
└── QualifierExpr (>)
    ├── Field: priority
    └── Value: 3 (integer)
```

Nested groups and NOT:

```bash
go run ./cmd/sift explain "(state=draft OR state=issued) AND NOT cancelled"
```

```
AndExpr
├── GroupExpr
│   └── OrExpr
│       ├── QualifierExpr (=)
│       │   ├── Field: state
│       │   └── Value: draft (string)
│       └── QualifierExpr (=)
│           ├── Field: state
│           └── Value: issued (string)
└── NotExpr
    └── PresenceExpr
        └── Field: cancelled
```

JSON output for programmatic use:

```bash
go run ./cmd/sift explain --json "status=active"
```

```json
{
  "type": "QualifierExpr",
  "op": "=",
  "field": "status",
  "value": "active",
  "value_type": "string"
}
```

### Flags

| Flag | Description |
|------|-------------|
| `--json` | Emit AST as JSON |
| `--tokens` | Print lexer tokens instead of AST |
| `--schema <path>` | Validate against a JSON schema file |
| `--positions` | Include source position spans on each node |

`filter`, `eval` and `map` take `--schema` and `--pretty`; `eval` also takes `--raw` (`-r`) to write strings bare. The [command line page](https://heyllave.github.io/query/cli/) compares them with `jq` and `yq`.

[query and jq](https://heyllave.github.io/query/jq/) runs the two side by side on the same records: untidy data, time zones, nested lists, and where `jq` is the tool to use.

## Examples

See the [`examples/`](examples/) directory for runnable programs:

```bash
go run ./examples/sql "state=draft AND total>50000"   # schema-validated, allowlisted SQL
go run ./examples/json "(state=draft OR state=issued) AND total>50000"
go run ./examples/explain                               # tokens, tree, fields, depth
go run ./examples/filter                                # in-memory filter via Visitor
go run ./examples/selector                              # @first / @any / @all / @none
go run ./examples/functions
go run ./examples/value
go run ./examples/rules
go run ./examples/struct
go run ./examples/restrictions
go run ./examples/customvalidator
go run ./examples/colombia
```

Every example runs under `go test ./examples/` (see `examples/examples_test.go`), so they stay in step with the library.

The `conformance/sql/` module checks the language against a real database: a corpus of invoices with NULLs, empty strings, non-ASCII names, LIKE metacharacters and boundary timestamps, and queries that must return the same rows from the evaluator and from SQLite through the reference lowering in `conformance/sql/dialect.go`. That lowering is the one to copy for a SQL backend: two-valued comparisons via `COALESCE`, `NOCASE` text, half-open intervals for day literals.

## License

Apache License 2.0
