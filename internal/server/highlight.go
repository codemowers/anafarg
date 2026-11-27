package server

import (
	"github.com/codemowers/anafarg/internal/api/v1alpha1"
	"github.com/prometheus/prometheus/promql/parser"
)

type queryToken struct {
	Text  string `json:"text"`
	Class string `json:"class,omitempty"`
}

// Use the official PromQL lexer already linked by the compiler. Tokens are
// plain JSON text, rendered as text nodes rather than HTML in the browser.
func highlightQueries(queries []string) [][]queryToken {
	out := make([][]queryToken, 0, len(queries))
	for _, expr := range queries {
		var tokens []queryToken
		lex := parser.Lex(expr)
		last := 0
		for {
			var item parser.Item
			lex.NextItem(&item)
			if item.Typ == parser.EOF || item.Typ == parser.ERROR {
				break
			}
			start, end := int(item.Pos), int(item.Pos)+len(item.Val)
			if start < last || end > len(expr) {
				break
			}
			if start > last {
				tokens = append(tokens, queryToken{Text: expr[last:start]})
			}
			class := "punct"
			switch {
			case item.Typ == parser.STRING:
				class = "string"
			case item.Typ == parser.NUMBER || item.Typ == parser.DURATION:
				class = "number"
			case item.Typ == parser.COMMENT:
				class = "comment"
			case item.Typ.IsAggregator() || item.Typ.IsKeyword():
				class = "keyword"
			case item.Typ.IsOperator():
				class = "operator"
			case item.Typ == parser.IDENTIFIER || item.Typ == parser.METRIC_IDENTIFIER:
				class = "identifier"
				if _, ok := parser.Functions[item.Val]; ok {
					class = "function"
				}
			}
			tokens = append(tokens, queryToken{Text: expr[start:end], Class: class})
			last = end
		}
		if last < len(expr) {
			tokens = append(tokens, queryToken{Text: expr[last:]})
		}
		out = append(out, tokens)
	}
	return out
}

func (s *Server) externalPrometheus(ref v1alpha1.ObjectRef) string {
	if s.DefaultPrometheus != nil && *s.DefaultPrometheus != ref {
		return ""
	}
	return s.PrometheusExternalURL
}
