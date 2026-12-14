package eval

import (
	"errors"
	"fmt"

	"github.com/heyllave/query/ast"
	"github.com/heyllave/query/internal/nearest"
	"github.com/heyllave/query/token"
)

// ErrUnknownFunction is wrapped by the error [Compile] and [CompileValue]
// return when the query calls a function the registry does not hold.
var ErrUnknownFunction = errors.New("unknown function")

// ErrArity is wrapped by the error [Compile] and [CompileValue] return when a
// call has an argument count outside the function's declared [Arity].
var ErrArity = errors.New("wrong number of arguments")

// CallError is one function call [Compile] or [CompileValue] refused: an
// unknown name or a wrong argument count, at the position of the call. Err
// wraps [ErrUnknownFunction] or [ErrArity], so errors.Is keeps telling the
// two apart.
type CallError struct {
	Position token.Position
	Err      error
}

// Error implements the error interface.
func (e *CallError) Error() string {
	return fmt.Sprintf("position %d: %v", e.Position.Offset, e.Err)
}

// Unwrap returns the wrapped failure.
func (e *CallError) Unwrap() error { return e.Err }

// checkCalls verifies every function call in the expression, wherever it
// appears, names a registered function and satisfies its arity. A call that
// fails either check used to compile into a predicate that was silently false
// for every record; it is a compile error instead.
func checkCalls(expr ast.Expression, funcs FuncRegistry) error {
	var errs []error
	for _, fc := range ast.Calls(expr) {
		fn, ok := funcs.Get(fc.Name)
		if !ok {
			errs = append(errs, &CallError{Position: fc.Position,
				Err: fmt.Errorf("%w %q%s", ErrUnknownFunction, fc.Name, didYouMean(fc.Name, funcs))})
			continue
		}
		if err := fn.Arity.Check(fc.Name, len(fc.Args)); err != nil {
			errs = append(errs, &CallError{Position: fc.Position,
				Err: fmt.Errorf("%w: %w", ErrArity, err)})
		}
	}
	return errors.Join(errs...)
}

// didYouMean is " (did you mean "upper"?)" when a registered function is
// close to name, or "" when none is.
func didYouMean(name string, funcs FuncRegistry) string {
	names := make([]string, 0, len(funcs))
	for registered := range funcs {
		names = append(names, registered)
	}
	if near := nearest.Match(name, names); near != "" {
		return fmt.Sprintf(" (did you mean %q?)", near)
	}
	return ""
}
