package parser

import (
	"bufio"
	"os"
	"sync"
	"testing"
)

// benchInputs is a sample of the lexer's golden inputs: every tenth line, so
// the mix of shapes (comparisons, functions, selectors, broken queries) stays
// representative while one benchmark iteration stays affordable. Loaded once.
var benchInputs = sync.OnceValue(func() []string {
	f, err := os.Open("testdata/lexer_golden/inputs.txt")
	if err != nil {
		panic(err)
	}
	defer func() { _ = f.Close() }()
	var all []string
	s := bufio.NewScanner(f)
	for i := 0; s.Scan(); i++ {
		if i%10 == 0 && s.Text() != "" {
			all = append(all, s.Text())
		}
	}
	if err := s.Err(); err != nil {
		panic(err)
	}
	if len(all) < 400 {
		panic("the golden inputs shrank; the benchmark sample lost its coverage")
	}
	return all
})

// BenchmarkLex measures tokenizing the golden sample. Errors are part of the
// corpus on purpose: broken queries cost time too.
func BenchmarkLex(b *testing.B) {
	inputs := benchInputs()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, q := range inputs {
			_, _ = Lex(q, 0)
		}
	}
	b.ReportMetric(float64(len(inputs)), "queries/op")
}

// BenchmarkParse measures lexing and parsing the golden sample under the
// default grammar.
func BenchmarkParse(b *testing.B) {
	inputs := benchInputs()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for _, q := range inputs {
			_, _ = Parse(q, 0)
		}
	}
	b.ReportMetric(float64(len(inputs)), "queries/op")
}

// BenchmarkParseOne measures single representative queries, for a per-query
// number the corpus sweep averages away.
func BenchmarkParseOne(b *testing.B) {
	for _, bb := range []struct{ name, query string }{
		{"simple", "state=draft"},
		{"and3", "state=draft AND total>50000 AND name=John*"},
		{"grouped", "(state=draft OR state=sent) AND NOT cluster=demo"},
		{"function", "lower(name)=john* AND created_at>=now()-7d"},
		{"selector", "orders@(status=shipped AND qty>2)"},
		{"in", "state IN (draft, sent, void)"},
	} {
		b.Run(bb.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := Parse(bb.query, 0); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
