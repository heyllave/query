package query

import (
	"errors"

	"github.com/heyllave/query/eval"
	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/validate"
)

// Issue is one failure inside an error any entry point of this module
// returned, in a single shape whatever stage raised it: a stable code to
// branch on, the span of the query it is about, and the message and hint as
// the engine wrote them.
type Issue struct {
	// Code identifies the failure: a [parser.Code] for a parse failure, a
	// [validate.ErrorKind] code for a validation failure, and for the
	// evaluator's compile-time call checks "unknownFunction" or "wrongArity".
	// It never changes once shipped; render wording from it, not from Message.
	Code string
	// Offset and Length are the span of the query the failure is about, in
	// bytes. Length may be zero when the engine only knows a position.
	Offset, Length int
	// Message describes the failure in English. It may be reworded between
	// versions; branch on Code.
	Message string
	// Hint says what the writer most likely meant, when the engine can tell.
	// It may be empty, and may be reworded between versions.
	Hint string
}

// The codes for the evaluator's compile-time call checks, which have no code
// of their own: the error wraps [eval.ErrUnknownFunction] or [eval.ErrArity].
const (
	codeUnknownFunction = "unknownFunction"
	codeWrongArity      = "wrongArity"
)

// Issues lists every failure inside err, in one shape for the three families
// an entry point can return: parse errors ([parser.ErrorList]), validation
// errors ([validate.ErrorList]), and the evaluator's compile-time call checks
// ([eval.ErrUnknownFunction], [eval.ErrArity]). Wrapped and joined errors are
// walked, so the error from [Parse], [ParseAndValidate], [Compile],
// [CompileValue], [Match] or [Eval] flattens directly. It returns nil for a
// nil error, and an empty list for an error from none of the families, whose
// text is then all there is to show.
func Issues(err error) []Issue {
	var out []Issue
	collectIssues(err, &out)
	return out
}

// collectIssues walks an error tree depth-first, keeping the order the
// stages reported in. The switch reads each node as it is — wrapped errors
// are not matched here but descended into below, so every entry of a joined
// or wrapped tree is seen exactly once.
func collectIssues(err error, out *[]Issue) {
	switch e := err.(type) { //nolint:errorlint // the walk descends wrappers itself
	case nil:
		return
	case parser.ErrorList:
		for _, pe := range e {
			*out = append(*out, parseIssue(pe))
		}
		return
	case validate.ErrorList:
		for _, ve := range e {
			*out = append(*out, validateIssue(ve))
		}
		return
	case *parser.Error:
		*out = append(*out, parseIssue(e))
		return
	case *validate.Error:
		*out = append(*out, validateIssue(e))
		return
	case *eval.CallError:
		*out = append(*out, callIssue(e))
		return
	}
	// A wrapper: descend. Joined errors unwrap to their parts, fmt-wrapped
	// ones to what they wrap.
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		for _, sub := range joined.Unwrap() {
			collectIssues(sub, out)
		}
		return
	}
	if sub := errors.Unwrap(err); sub != nil {
		collectIssues(sub, out)
	}
}

func parseIssue(e *parser.Error) Issue {
	return Issue{
		Code:    string(e.Code),
		Offset:  e.Position.Offset,
		Length:  e.Position.Length,
		Message: e.Message,
		Hint:    e.Hint,
	}
}

func validateIssue(e *validate.Error) Issue {
	return Issue{
		Code:    e.Kind.Code(),
		Offset:  e.Position.Offset,
		Length:  e.Position.Length,
		Message: e.Message,
		Hint:    e.Hint,
	}
}

func callIssue(e *eval.CallError) Issue {
	code := codeUnknownFunction
	if errors.Is(e, eval.ErrArity) {
		code = codeWrongArity
	}
	// Err is the failure alone; the position is carried beside it.
	return Issue{
		Code:    code,
		Offset:  e.Position.Offset,
		Length:  e.Position.Length,
		Message: e.Err.Error(),
	}
}
