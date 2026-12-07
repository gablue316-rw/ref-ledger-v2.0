package main

import (
	"reflect"
	"testing"

	"ref-ledger-v2/internal/database"

	"go.mongodb.org/mongo-driver/bson"
)

func TestAssociationAssignorCSVCompatibility(t *testing.T) {
	header := dataExportHeader("associations")
	if err := validateAssociationsCSVHeader(header[:6]); err != nil {
		t.Fatal(err)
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
		"assignors": "Kevin Self, Randall West, Other Assignor", "assignorContacts": entries}
	row, err := dataExportRow("associations", doc)
	if err != nil {
		t.Fatal(err)
	}
	preview := buildAssociationPreviewRow(2, row)
	if !preview.Valid || !reflect.DeepEqual(preview.Data.AssignorContacts, entries) {
		t.Fatalf("assignor contacts did not round-trip: %+v", preview)
	}
	if preview := buildAssociationPreviewRow(2, row[:6]); !preview.Valid || preview.Data.AssignorContacts != nil {
		t.Fatalf("legacy CSV rejected: %+v", preview)
	}
	row[6] = `[{"name":"Kevin Self"},{"name":"kevin self"}]`
	if preview := buildAssociationPreviewRow(2, row); preview.Valid {
		t.Fatal("accepted duplicate assignor identities")
	}
}

func TestDashboardUsesIndividualAssignorPhone(t *testing.T) {
	contact := dashboardAssignorContact{database.AssociationDoc{
		Contact: "Kevin Self", Phone: "770-555-0199", Assignors: "Kevin Self, Randall West",
	}}
	if got := contact.phoneFor("Kevin Self"); got != "770-555-0199" {
		t.Fatalf("legacy contact phone = %q", got)
	}
	if got := contact.phoneFor("Randall West"); got != "" {
		t.Fatalf("legacy contact phone incorrectly shared with Randall: %q", got)
	}
	contact.AssignorContacts = []database.AssignorContact{
		{Name: "Kevin Self"},
		{Name: "Randall West", Phone: "770-555-0102"},
	}
	if got := contact.phoneFor("Kevin Self"); got != "" {
		t.Fatalf("an explicitly blank phone should clear the legacy number, got %q", got)
	}
	if got := contact.phoneFor(" randall west "); got != "770-555-0102" {
		t.Fatalf("Randall's phone = %q", got)
	}
}
