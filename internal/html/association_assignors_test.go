package main

import (
	"reflect"
	"testing"

	"ref-ledger-v2/internal/database"

	"go.mongodb.org/mongo-driver/bson"
)

func TestAssociationAssignorCSVRoundTrip(t *testing.T) {
	header := dataExportHeader("associations")
	legacyHeader := append(append([]string{}, header[:5]...), "assignors(comma-separated)")
	if err := validateAssociationsCSVHeader(legacyHeader); err == nil {
		t.Fatal("accepted retired CSV header")
	}
	if err := validateAssociationsCSVHeader(header); err != nil {
		t.Fatal(err)
	}

	entries := []database.AssignorContact{
		{Name: "Kevin Self", Phone: "770-555-0101"},
		{Name: "Randall West", Phone: "770-555-0102"},
		{Name: "Other Assignor"},
	}
	doc := bson.M{"id": "MCBOA", "name": "MCBOA", "contact": "Kevin Self", "phone": "770-555-0199",
		"assignorContacts": entries}
	row, err := dataExportRow("associations", doc)
	if err != nil {
		t.Fatal(err)
	}
	preview := buildAssociationPreviewRow(2, row)
	if !preview.Valid || !reflect.DeepEqual(preview.Data.AssignorContacts, entries) {
		t.Fatalf("assignor contacts did not round-trip: %+v", preview)
	}
	row[5] = `[{"name":"Kevin Self"},{"name":"kevin self"}]`
	if preview := buildAssociationPreviewRow(2, row); preview.Valid {
		t.Fatal("accepted duplicate assignor identities")
	}
}

func TestDashboardUsesIndividualAssignorPhone(t *testing.T) {
	contact := dashboardAssignorContact{AssignorContacts: []database.AssignorContact{
		{Name: "Kevin Self"},
		{Name: "Randall West", Phone: "770-555-0102"},
	}}
	if got := contact.phoneFor("Kevin Self"); got != "" {
		t.Fatalf("a blank phone should not resolve a number, got %q", got)
	}
	if got := contact.phoneFor(" randall west "); got != "770-555-0102" {
		t.Fatalf("Randall's phone = %q", got)
	}
}
