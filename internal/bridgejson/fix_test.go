package bridgejson

import "testing"

func TestFixPayload_PublishedOnlyForAWholeSpan(t *testing.T) {
	const query = "café"
	if got := fixPayload(query, 0, 1, "x", "x", ""); got == nil || got["text"] != "x" {
		t.Fatalf("a whole character was dropped: %v", got)
	}
	if got := fixPayload(query, 3, 1, "x", "x", ""); got != nil {
		t.Fatalf("a span that splits é was published: %v", got)
	}
	if got := fixPayload(query, 8, 1, "x", "x", ""); got != nil {
		t.Fatalf("a span past the query was published: %v", got)
	}
	if got := fixPayload("totl>5", 0, 4, "total", "total", "nope"); got != nil {
		t.Fatalf("a field correction off its field was published: %v", got)
	}
}

func TestParse_PublishesTheCheckedEqualsFix(t *testing.T) {
	env := Parse("state==draft", 0)
	errors, _ := env["errors"].([]map[string]any)
	if len(errors) == 0 {
		t.Fatalf("parse envelope has no errors: %v", env)
	}
	fix, _ := errors[0]["fix"].(map[string]any)
	if fix["text"] != "=" || fix["label"] != "=" {
		t.Fatalf("fix = %v, want text =", fix)
	}
}

func TestParseAndValidate_PublishesTheFieldFixOnTheUnknownName(t *testing.T) {
	fields := `[{"Name":"total","Type":"decimal"}]`
	env := ParseAndValidate("totl>5", fields, 0)
	list, _ := env["validationErrors"].([]map[string]any)
	if len(list) == 0 {
		t.Fatalf("validation envelope has no errors: %v", env)
	}
	fix, _ := list[0]["fix"].(map[string]any)
	if fix["text"] != "total" || fix["offset"] != 0 || fix["length"] != 4 {
		t.Fatalf("fix = %v, want total at the start of totl>5", fix)
	}
	if list[0]["field"] != "totl" {
		t.Fatalf("field = %v, want totl", list[0]["field"])
	}
}
