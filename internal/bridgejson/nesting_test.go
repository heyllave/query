package bridgejson

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/heyllave/query/parser"
)

// A tree the parser would build must survive the round trip, however deeply
// it nests. The bound exists to stop a stack being exhausted, not to second-
// guess the grammar: the parser's own nesting count is not one-for-one with
// the nodes it builds, so holding a tree to parser.MaxNesting refused queries
// the parser had just accepted.
func TestNesting_ADeepTreeTheParserBuiltRoundTrips(t *testing.T) {
	deepest := 0
	for n := 1; n <= parser.MaxNesting; n++ {
		for _, tc := range []struct{ name, query string }{
			{"groups", strings.Repeat("(", n) + "a=1" + strings.Repeat(")", n)},
			{"negations", strings.Repeat("NOT (", n) + "a=1" + strings.Repeat(")", n)},
			{"calls", "a=" + strings.Repeat("lower(", n) + `"x"` + strings.Repeat(")", n)},
		} {
			expr, err := parser.ParseWith(tc.query, parser.Config{MaxLength: 0})
			if err != nil {
				continue // past what the grammar allows; not this test's business
			}
			raw, err := json.Marshal(AstToJSON(expr))
			if err != nil {
				t.Fatalf("%s n=%d: marshalling: %v", tc.name, n, err)
			}
			if d := jsonNestingDepth(string(raw)); d > deepest {
				deepest = d
			}
			if _, err := JSONToAST(string(raw), len(tc.query)); err != nil {
				t.Fatalf("%s n=%d: the bridge refused a tree the parser built: %v", tc.name, n, err)
			}
		}
	}
	if deepest >= maxNestingFor(256) {
		t.Fatalf("the deepest tree the parser builds reaches %d, which the bound of %d does not clear", deepest, maxNestingFor(256))
	}
	t.Logf("deepest parser-built tree: %d levels of JSON; the bound at a limit of 256 is %d", deepest, maxNestingFor(256))
}

// Posting a tree deeper than that is refused rather than walked. Nothing
// downstream of the decoder is iterative, and under WASM the stack that runs
// out is JavaScript's: not a Go panic, so not something Guard can recover
// from. The module would die and stay dead.
func TestNesting_ATreeTooDeepIsRefusedBeforeItIsDecoded(t *testing.T) {
	for _, n := range []int{maxStackNesting + 1, 5000, 9000} {
		data := strings.Repeat(`{"type":"not","expr":`, n) +
			`{"type":"presence","field":["a"]}` +
			strings.Repeat("}", n)
		_, err := JSONToAST(data, 256)
		if err == nil {
			t.Fatalf("n=%d: a tree %d levels deep was accepted", n, n)
		}
		var list parser.ErrorList
		if !errors.As(err, &list) || len(list) == 0 || list[0].Code != parser.CodeNestingTooDeep {
			t.Fatalf("n=%d: refused with %v, want code %s", n, err, parser.CodeNestingTooDeep)
		}
	}
}

// The depth count reads structure, not text: a bracket inside a string is
// neither, and an escaped quote does not end the string it is in.
func TestNesting_BracketsInsideStringsAreText(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		want int
	}{
		{"plain", `{"a":1}`, 1},
		{"nested", `{"a":{"b":[1,2]}}`, 3},
		{"brackets in a string", `{"a":"{{{{[[[["}`, 1},
		{"an escaped quote", `{"a":"\"{{{{","b":2}`, 1},
		{"a trailing backslash in a string", `{"a":"x\\","b":{"c":1}}`, 2},
		{"empty", ``, 0},
	} {
		if got := jsonNestingDepth(tc.data); got != tc.want {
			t.Errorf("%s: depth %d, want %d", tc.name, got, tc.want)
		}
	}
}

// A chain is not nesting. The parser builds `a IN (1,2,…)`, a run of ORs and
// juxtaposed terms as a left-deep spine, so their JSON is as deep as the
// chain is long — and the bridge refusing that would refuse trees the parser
// had just produced.
func TestNesting_AChainTheParserBuiltRoundTrips(t *testing.T) {
	for _, tc := range []struct{ name, query string }{
		{"an IN list of 600", "a IN (" + strings.TrimSuffix(strings.Repeat("1,", 600), ",") + ")"},
		{"600 terms joined by OR", strings.TrimSuffix(strings.Repeat("a=1 OR ", 600), " OR ")},
		{"600 juxtaposed terms", strings.TrimSpace(strings.Repeat("a ", 600))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			expr, err := parser.ParseWith(tc.query, parser.Config{MaxLength: 0})
			if err != nil {
				t.Skipf("the grammar refuses it anyway: %v", err)
			}
			raw, err := json.Marshal(AstToJSON(expr))
			if err != nil {
				t.Fatalf("marshalling: %v", err)
			}
			// Checked under a limit that admits the query it came from, which
			// is what "held to what the parser could have built" means.
			if _, err := JSONToAST(string(raw), len(tc.query)); err != nil {
				t.Fatalf("the bridge refused a tree the parser built from %d characters: %v", len(tc.query), err)
			}
		})
	}
}

// A length of zero turns off the bounds a host can reason about. It does not
// turn off the one protecting the stack, because the stack does not care what
// the host asked for — and tying the only guard to maxLength left the crash
// reachable at a limit of zero and at any limit past the cliff.
func TestNesting_TheStackBoundHoldsWhateverTheLimitSays(t *testing.T) {
	deep := func(n int) string {
		return strings.Repeat(`{"type":"not","expr":`, n) +
			`{"type":"presence","field":["a"]}` +
			strings.Repeat("}", n)
	}
	for _, limit := range []int{0, -1, 256, 4000, 100000} {
		if _, err := JSONToAST(deep(maxStackNesting+1), limit); err == nil {
			t.Errorf("at maxLength %d a tree past the stack bound was accepted", limit)
		}
	}
	// And a tree inside it still decodes at any of them.
	for _, limit := range []int{0, -1, 100000} {
		if _, err := JSONToAST(deep(maxStackNesting-10), limit); err != nil {
			t.Errorf("at maxLength %d a tree inside the stack bound was refused: %v", limit, err)
		}
	}
}

// One node can carry an arbitrarily deep payload: a value is an `any`, so a
// single qualifier with a deep value never reaches a second node and the node
// count never rises above one. The bracket count is the only guard that sees
// it, which is why the stack bound sits there.
func TestNesting_OneNodeWithADeepPayloadIsStillBounded(t *testing.T) {
	n := maxStackNesting + 500
	data := `{"type":"qualifier","field":["a"],"op":"=","value":{"type":"text","raw":"x","value":` +
		strings.Repeat("[", n) + strings.Repeat("]", n) + `}}`
	if _, err := JSONToAST(data, 256); err == nil {
		t.Fatal("a single node carrying a payload past the stack bound was accepted")
	}
}

// The bracket count is a pre-filter, not the rule. It must never refuse a
// tree the node count accepts, which is what the slack is for.
func TestNesting_TheBracketCountIsNotStricterThanTheNodeCount(t *testing.T) {
	// Exactly as many nodes as the node bound allows at this limit.
	n := maxNestingFor(256) - 1
	data := strings.Repeat(`{"type":"not","expr":`, n) +
		`{"type":"presence","field":["a"]}` +
		strings.Repeat("}", n)
	if _, err := JSONToAST(data, 256); err != nil {
		t.Fatalf("a tree of exactly %d nodes was refused: %v", maxNestingFor(256), err)
	}
}

// A record is not a tree and has no length limit to ride on, but it is
// decoded the same way: encoding/json recurses, so a deep enough one takes
// the stack with it before any check of ours runs. Nested objects reach that
// at about nine thousand levels, where nested arrays are stopped first by
// encoding/json's own limit — so the guard has to see both.
func TestNesting_CallerJSONIsBoundedToo(t *testing.T) {
	deep := func(open, close string, n int) string {
		return `{"a":` + strings.Repeat(open, n) + strings.Repeat(close, n) + `}`
	}
	for _, tc := range []struct {
		name   string
		record string
	}{
		{"nested arrays", deep("[", "]", maxStackNesting+1)},
		{"nested objects", `{"a":` + strings.Repeat(`{"b":`, 9000) + "1" + strings.Repeat("}", 9000) + "}"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := checkInputNesting("record", tc.record); err == nil {
				t.Fatal("a record deep enough to exhaust the stack was accepted")
			}
		})
	}

	// An ordinary record is nowhere near it.
	ordinary := `{"name":"checkout","labels":{"team":"payments"},"orders":[{"amount":12}]}`
	if err := checkInputNesting("record", ordinary); err != nil {
		t.Fatalf("an ordinary record was refused: %v", err)
	}
}

// The guard is only worth what its wiring is worth. checkInputNesting had a
// test of its own and none of the four places it is called from, so deleting
// any one call left the suite green — which is how the bare-null return in
// Offer got through in the first place.
//
// Each case asserts the depth refusal specifically, not merely that
// something failed: these inputs are invalid for other reasons too, and an
// "any error will do" assertion passes with the guard removed.
// fieldsEnvelope puts ParseFields on the same footing as the bridge calls,
// which answer with an envelope rather than an error.
func fieldsEnvelope(fieldsJSON string) Envelope {
	if _, err := ParseFields(fieldsJSON); err != nil {
		return Fail(err.Error())
	}
	return ok(true)
}

func TestNesting_EveryCallerJSONEntryPointIsGuarded(t *testing.T) {
	deep := strings.Repeat(`{"a":`, maxStackNesting+1) + "1" + strings.Repeat("}", maxStackNesting+1)
	deepList := strings.Repeat("[", maxStackNesting+1) + strings.Repeat("]", maxStackNesting+1)
	fields := `[{"name":"a","type":"text"}]`

	for _, tc := range []struct {
		name string
		env  Envelope
	}{
		{"the record Match reads", Match("a=x", fields, deep, 256)},
		{"the record Eval reads", Eval("a", fields, deep, 256)},
		{"the field set", fieldsEnvelope(deep)},
		{"the completion Offer reads", Offer(deep, `["x"]`)},
		{"the candidates Offer reads", Offer(`{"slot":"value"}`, deepList)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			msg, ok := tc.env["error"].(string)
			if !ok {
				t.Fatalf("no error in the envelope: %#v — a bridge call always answers with one", tc.env)
			}
			if !strings.Contains(msg, "levels deep") {
				t.Errorf("refused with %q, which is not the depth refusal — the guard on this path may be gone", msg)
			}
		})
	}
}

// The node bound has to refuse, not merely accept at its edge. Every other
// nesting test reaches past maxStackNesting, where the bracket pre-filter
// answers first and this bound is never consulted — so it could be deleted
// outright and the suite would still pass. A tree one node past what the
// limit allows is well under the bracket bound, so only the node count can
// refuse it.
func TestNesting_TheNodeCountRefusesATreePastIt(t *testing.T) {
	const limit = 256
	n := maxNestingFor(limit) + 1
	if n >= maxStackNesting {
		t.Fatalf("a tree of %d nodes would be caught by the bracket bound (%d) first; this no longer tests the node count", n, maxStackNesting)
	}
	data := strings.Repeat(`{"type":"not","expr":`, n) +
		`{"type":"presence","field":["a"]}` +
		strings.Repeat("}", n)

	_, err := JSONToAST(data, limit)
	if err == nil {
		t.Fatalf("a tree of %d nodes was accepted, one past the %d the limit allows", n, maxNestingFor(limit))
	}
	assertNestingCode(t, err)
}

// Every depth refusal carries the same code, whichever JSON it was reading.
// A client switching on the code has no other way to tell a depth refusal
// from any other reason its record was rejected.
func TestNesting_EveryDepthRefusalCarriesTheCode(t *testing.T) {
	deep := strings.Repeat(`{"a":`, maxStackNesting+1) + "1" + strings.Repeat("}", maxStackNesting+1)
	deepList := strings.Repeat("[", maxStackNesting+1) + strings.Repeat("]", maxStackNesting+1)
	deepTree := strings.Repeat(`{"type":"not","expr":`, maxStackNesting+1) +
		`{"type":"presence","field":["a"]}` + strings.Repeat("}", maxStackNesting+1)

	for _, tc := range []struct {
		name string
		err  error
	}{
		{"a tree", func() error { _, err := JSONToAST(deepTree, 256); return err }()},
		{"a record", checkInputNesting("record", deep)},
		{"a field set", func() error { _, err := ParseFields(deep); return err }()},
		{"a completion", checkInputNesting("completion", deep)},
		{"candidates", checkInputNesting("candidates", deepList)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.err == nil {
				t.Fatal("accepted JSON past the bound")
			}
			assertNestingCode(t, tc.err)
		})
	}
}

// assertNestingCode fails unless the error is the coded nesting refusal a
// client can switch on, rather than prose it would have to match.
func assertNestingCode(t *testing.T, err error) {
	t.Helper()
	var list parser.ErrorList
	if !errors.As(err, &list) {
		t.Fatalf("error %v (%T) is not a parser.ErrorList, so it carries no code", err, err)
	}
	for _, e := range list {
		if e.Code == parser.CodeNestingTooDeep {
			return
		}
	}
	t.Errorf("error %v carries no %s code", err, parser.CodeNestingTooDeep)
}

// The ceiling is fixed at maxStackNesting while the parser's chain length is
// not, so above the default limit a query can parse into a tree the bridge
// then refuses. That trade-off is deliberate and documented (issue #35); this
// pins where it falls, so moving it is a decision rather than a side effect.
func TestNesting_WhereParsingAndPostingDisagree(t *testing.T) {
	const maxLength = 4000
	inList := func(n int) string {
		return "a IN (" + strings.TrimSuffix(strings.Repeat("1,", n), ",") + ")"
	}
	roundTrips := func(n int) error {
		expr, err := parser.ParseWith(inList(n), parser.Config{MaxLength: maxLength})
		if err != nil {
			t.Fatalf("n=%d: the parser refused it, so there is no disagreement to pin: %v", n, err)
		}
		raw, err := json.Marshal(AstToJSON(expr))
		if err != nil {
			t.Fatalf("n=%d: marshalling: %v", n, err)
		}
		_, err = JSONToAST(string(raw), maxLength)
		return err
	}

	if err := roundTrips(maxStackNesting - 100); err != nil {
		t.Errorf("a chain comfortably under the ceiling was refused: %v", err)
	}
	err := roundTrips(maxStackNesting + 100)
	if err == nil {
		t.Fatal("a chain past the ceiling round-tripped; the bound moved")
	}
	assertNestingCode(t, err)
}
