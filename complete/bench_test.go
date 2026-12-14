package complete

import (
	"strings"
	"testing"

	"github.com/heyllave/query/parser"
	"github.com/heyllave/query/validate"
)

var benchFields = []validate.FieldConfig{
	{Name: "state", Type: validate.TypeText, AllowedOps: validate.TextOps,
		Values: []string{"draft", "sent", "paid", "void"}},
	{Name: "name", Type: validate.TypeText, AllowedOps: validate.TextOps},
	{Name: "total", Type: validate.TypeDecimal, AllowedOps: validate.NumericOps},
	{Name: "created_at", Type: validate.TypeDatetime, AllowedOps: validate.DateOps},
	{Name: "labels", Type: validate.TypeText, AllowedOps: validate.TextOps, Nested: true},
	{Name: "orders", Type: validate.TypeList, Elements: []validate.FieldConfig{
		{Name: "status", Type: validate.TypeText, AllowedOps: validate.TextOps},
	}},
}

// BenchmarkAt measures one completion call — what a search box pays per
// keystroke — at the cursor positions a person actually types through.
func BenchmarkAt(b *testing.B) {
	const q = "state=draft AND total>500"
	for _, bb := range []struct {
		name   string
		query  string
		cursor int
	}{
		{"start", "", 0},
		{"midField", q, len("sta")},
		{"afterOperator", q, len("state=")},
		{"midValue", q, len("state=dra")},
		{"afterConnective", q, len("state=draft AND ")},
		{"selectorInner", "orders@(sta", len("orders@(sta")},
	} {
		b.Run(bb.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				At(bb.query, bb.cursor, benchFields, parser.Config{})
			}
		})
	}
}

// BenchmarkOffer measures turning host-supplied candidates into items at a
// value position, quoting included.
func BenchmarkOffer(b *testing.B) {
	c := At("state=", len("state="), benchFields, parser.Config{})
	candidates := []string{"draft", "needs review", "pending/2", strings.Repeat("x", 40)}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c.Offer(candidates...)
	}
}
