package postgres

import "testing"

func TestQuoteLiteralDoublesSingleQuotes(t *testing.T) {
	if got := quoteLiteral("a'b"); got != "'a''b'" {
		t.Fatalf("got %s", got)
	}
}
