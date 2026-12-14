// Example: Completing a query as it is typed.
//
// Shows what complete.At suggests at several cursor positions of one query —
// field names, operators, values, selectors, connectives — and how a host
// offers candidates of its own (values fetched from its data) with Offer.
//
// Run:
//
//	go run ./examples/complete
package main

import (
	"fmt"
	"strings"

	"github.com/heyllave/query/complete"
	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/validate"
)

var fields = []validate.FieldConfig{
	// Values a field is known to take are offered at its value position.
	{Name: "state", Type: validate.TypeText, AllowedOps: validate.TextOps,
		Values: []string{"draft", "sent", "paid", "void"}},
	{Name: "total", Type: validate.TypeDecimal, AllowedOps: validate.NumericOps},
	{Name: "customer", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "created_at", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
	{Name: "orders", Type: validate.TypeList, Elements: []validate.FieldConfig{
		{Name: "status", Type: validate.TypeText, AllowedOps: validate.TextOps},
		{Name: "qty", Type: validate.TypeInteger, AllowedOps: validate.NumericOps},
	}},
}

func main() {
	// A search box calls complete.At on every keystroke with the text and the
	// cursor's byte offset. Walk one query through its interesting positions.
	for _, step := range []struct{ query, caption string }{
		{"", "an empty box: every field, and NOT"},
		{"st", "a started word: fields that match"},
		{"state ", "after a field name: its operators"},
		{"state=", "after the operator: the values the schema knows"},
		{"state=dr", "a started value"},
		{"state=draft ", "after a condition: connectives and more fields"},
		{"state=draft AND orders@", "a list field: its selectors"},
		{"state=draft AND orders@(", "inside a selector: the element's fields"},
	} {
		show(step.query, len(step.query), step.caption)
	}

	// Values that live in the host's data are the host's to fetch. Offer
	// writes each candidate the way the grammar needs it at this position:
	// text with spaces is quoted, and a candidate that cannot stand here is
	// left out.
	c := complete.At("customer=", len("customer="), fields, parser.Config{})
	items := c.Offer("ACME", "Náutica del Sur", "O'Leary & Sons")
	fmt.Println("customer=␣ with host-fetched values:")
	for _, it := range items {
		fmt.Printf("  %-22s writes %s\n", it.Label, it.Text)
	}
}

// show prints what can be written at the cursor, like a completion popup.
func show(query string, cursor int, caption string) {
	c := complete.At(query, cursor, fields, parser.Config{})
	fmt.Printf("%-26q %s\n", query[:cursor]+"␣"+query[cursor:], caption)
	if len(c.Items) == 0 {
		fmt.Println("  (only the host can suggest here)")
		fmt.Println()
		return
	}
	var parts []string
	for _, it := range c.Items {
		s := it.Label
		if it.Detail != "" {
			s += " (" + it.Detail + ")"
		}
		parts = append(parts, s)
	}
	fmt.Printf("  %s: %s\n\n", c.Slot, strings.Join(parts, ", "))
}
