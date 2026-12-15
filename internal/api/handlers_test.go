package api

import (
	"context"
	"strings"
	"testing"

	"ref-ledger-v2/internal/model"
	"ref-ledger-v2/internal/utils"
)

func TestValidateGameDescriptorRejectsInvalidInput(t *testing.T) {
	// Money and ID validation only need the initialization flags. Each case stops before querying MongoDB.
	oldGames, oldOfficials, oldAssociations := GcInitialized, OcInitialized, AcInitialized
	GcInitialized, OcInitialized, AcInitialized = true, true, true
	t.Cleanup(func() { GcInitialized, OcInitialized, AcInitialized = oldGames, oldOfficials, oldAssociations })
	valid := model.GameDescriptor{Date: "12/15/2026", TaxYear: "2026", GameId: "41", GameFee: "$95.00", TravelPay: "0", AssignorFee: "2.50"}
	for _, tc := range []struct {
		name   string
		change func(*model.GameDescriptor)
		want   string
	}{
		{"missing date", func(g *model.GameDescriptor) { g.Date = " " }, "game date is required"},
		{"invalid calendar date", func(g *model.GameDescriptor) { g.Date = "2/30/2026" }, "expected M/D/YYYY"},
		{"out of range game date", func(g *model.GameDescriptor) { g.Date = "12/15/1900" }, "expected a date between"},
		{"invalid tax year", func(g *model.GameDescriptor) { g.TaxYear = "26" }, utils.ErrInvalidTaxYear.Error()},
		{"negative fee", func(g *model.GameDescriptor) { g.GameFee = "-1" }, "invalid Game Fee"},
		{"excess fractional travel pay", func(g *model.GameDescriptor) { g.TravelPay = "1.005" }, "invalid Travel Pay"},
		{"malformed assignor fee", func(g *model.GameDescriptor) { g.AssignorFee = "free" }, "invalid Assignor Fee"},
		{"invalid game ID with default tax year", func(g *model.GameDescriptor) { g.TaxYear = ""; g.GameId = "x" }, "invalid game ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			game := valid
			tc.change(&game)
			err := ValidateGameDescriptor(context.Background(), game, true, "tenant-a")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want error containing %q", err, tc.want)
			}
		})
	}
}
