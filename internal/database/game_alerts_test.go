package database

import (
	"ref-ledger-v2/internal/model"
	"testing"
	"time"
)

func TestAlertMorning(t *testing.T) {
	loc, _ := time.LoadLocation("America/New_York")
	for _, at := range []time.Time{time.Date(2026, 12, 16, 7, 0, 0, 0, loc), time.Date(2026, 3, 7, 7, 0, 0, 0, loc), time.Date(2026, 10, 31, 7, 0, 0, 0, loc)} {
		now := at.Add(8 * time.Hour)
		end := at.Add(48 * time.Hour)
		inside := end.Add(-time.Minute)
		old := func(d time.Time) *model.GameDoc { return &model.GameDoc{GameDateTime: d} }
		for _, tc := range []struct {
			name        string
			when, start time.Time
			before      *model.GameDoc
			status      string
			want        bool
		}{
			{"added", now, inside, nil, "Pending", true},
			{"before digest", at.Add(-time.Minute), inside, nil, "Pending", false},
			{"cutoff", now, end, nil, "Pending", false},
			{"not rolling", now, end.Add(time.Hour), nil, "Pending", false},
			{"started", now, now, nil, "Pending", false},
			{"cancelled", now, inside, nil, "Cancelled", false},
			{"moved earlier", now, inside, old(end), "Pending", true},
			{"moved later", now, inside, old(at.Add(-time.Hour)), "Pending", true},
			{"inside edit", now, inside, old(at.Add(10 * time.Hour)), "Pending", false},
			{"same time", now, inside, old(inside), "Pending", false},
		} {
			got := alertMorning(tc.when, tc.before, model.GameDoc{GameDateTime: tc.start.UTC(), Status: tc.status})
			if (!got.IsZero()) != tc.want || tc.want && !got.Equal(at) {
				t.Errorf("%s %v: %v", tc.name, at, got)
			}
		}
	}
}
