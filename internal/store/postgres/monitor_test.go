package postgres

import (
	"testing"
	"time"
)

func TestReportValidation(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name  string
		hits  []Hit
		valid bool
	}{
		{"missing", nil, false}, {"empty", []Hit{}, true}, {"anonymous", []Hit{{SeenAt: now}}, true}, {"outside", []Hit{{SeenAt: now.Add(-2 * time.Hour)}}, false}, {"text", []Hit{{SeenAt: now, QueryID: "SELECT * FROM users"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Report{Asset: "pg://db/table.col", Start: now.Add(-time.Hour), End: now, Hits: tc.hits}
			if (r.validate(now) == nil) != tc.valid {
				t.Fatal("unexpected validation result")
			}
		})
	}
}
