package query_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	query "github.com/heyllave/query"
	"github.com/heyllave/query/eval"
	"github.com/heyllave/query/validate"
)

var issueFields = []validate.FieldConfig{
	{Name: "state", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "total", Type: validate.TypeDecimal, AllowedOps: validate.NumericOps},
	{Name: "createdAt", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
}

func TestIssues_ParseErrors(t *testing.T) {
	_, err := query.Parse("state=")
	issues := query.Issues(err)
	if len(issues) == 0 {
		t.Fatalf("Issues(%v) is empty", err)
	}
	got := issues[0]
	if got.Code != "expectedValue" {
		t.Errorf("Code = %q, want expectedValue", got.Code)
	}
	if got.Offset != len("state=") {
		t.Errorf("Offset = %d, want %d", got.Offset, len("state="))
	}
	if got.Message == "" {
		t.Error("Message is empty")
	}
}

func TestIssues_ValidateErrors(t *testing.T) {
	// Two failures, so the flattening keeps them all and in order.
	_, err := query.ParseAndValidate("nope=1 AND stat=x", issueFields)
	issues := query.Issues(err)
	if len(issues) != 2 {
		t.Fatalf("Issues(%v) has %d entries, want 2", err, len(issues))
	}
	if issues[0].Code != "fieldNotFound" || issues[1].Code != "fieldNotFound" {
		t.Errorf("codes = %q, %q; want fieldNotFound twice", issues[0].Code, issues[1].Code)
	}
	if issues[0].Offset != 0 || issues[1].Offset != len("nope=1 AND ") {
		t.Errorf("offsets = %d, %d; want 0 and %d", issues[0].Offset, issues[1].Offset, len("nope=1 AND "))
	}
	if !strings.Contains(issues[1].Hint, `"state"`) {
		t.Errorf("Hint = %q, want the near-name correction to state", issues[1].Hint)
	}
}

func TestIssues_SignatureErrorsCarryTheirHint(t *testing.T) {
	_, err := eval.Compile("createdAt=month(12)", issueFields)
	issues := query.Issues(err)
	if len(issues) == 0 {
		t.Fatalf("Issues(%v) is empty", err)
	}
	found := false
	for _, is := range issues {
		if is.Code == "typeMismatch" && strings.Contains(is.Hint, "month(createdAt)=12") {
			found = true
		}
	}
	if !found {
		t.Errorf("no typeMismatch issue with the swap hint in %+v", issues)
	}
}

func TestIssues_EvalCallErrors(t *testing.T) {
	// One unknown function and one arity failure, joined by the compiler and
	// wrapped by its "validate:" prefix.
	_, err := eval.Compile(`uper(state)=x AND lower()=y`, issueFields)
	issues := query.Issues(err)
	if len(issues) != 2 {
		t.Fatalf("Issues(%v) has %d entries, want 2", err, len(issues))
	}
	if issues[0].Code != "unknownFunction" {
		t.Errorf("Code = %q, want unknownFunction", issues[0].Code)
	}
	if !strings.Contains(issues[0].Message, `did you mean "upper"?`) {
		t.Errorf("Message = %q, want the near-name suggestion", issues[0].Message)
	}
	if issues[0].Offset != 0 {
		t.Errorf("Offset = %d, want 0", issues[0].Offset)
	}
	if issues[1].Code != "wrongArity" {
		t.Errorf("Code = %q, want wrongArity", issues[1].Code)
	}
	if issues[1].Offset != len("uper(state)=x AND ") {
		t.Errorf("Offset = %d, want %d", issues[1].Offset, len("uper(state)=x AND "))
	}
	if !strings.Contains(issues[1].Message, "lower() requires 1 argument, got 0") {
		t.Errorf("Message = %q, want the arity failure", issues[1].Message)
	}
}

func TestIssues_WrappedAndJoined(t *testing.T) {
	_, perr := query.Parse("state=(")
	_, verr := query.ParseAndValidate("nope=1", issueFields)
	err := fmt.Errorf("outer: %w", errors.Join(perr, verr))
	issues := query.Issues(err)
	if len(issues) != 2 {
		t.Fatalf("Issues = %+v, want the parse and the validate failure", issues)
	}
	if issues[0].Code == issues[1].Code {
		t.Errorf("codes = %q, %q; want one parse and one validate code", issues[0].Code, issues[1].Code)
	}
}

func TestIssues_ForeignErrors(t *testing.T) {
	if got := query.Issues(nil); got != nil {
		t.Errorf("Issues(nil) = %v, want nil", got)
	}
	if got := query.Issues(errors.New("disk on fire")); len(got) != 0 {
		t.Errorf("Issues(foreign) = %v, want none", got)
	}
}
