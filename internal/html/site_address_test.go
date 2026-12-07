package main

import (
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
)

func TestSiteCSVImportSupportsAddressesAndLegacyRows(t *testing.T) {
	currentHeader := []string{"siteName", "address", "contactName", "contactNumber", "contactEmail"}
	if err := validateSitesCSVHeader(currentHeader); err != nil {
		t.Fatalf("address header rejected: %v", err)
	}
	current := buildSitePreviewRow(2, []string{
		"Central Gwinnett HS", "564 W Crogan St NW, Lawrenceville, GA 30046",
		"Jane Doe", "555-0100", "jane@example.com",
	})
	if !current.Valid || current.Data.Address != "564 W Crogan St NW, Lawrenceville, GA 30046" ||
		current.Data.SiteId != current.Data.SiteName {
		t.Fatalf("address row not imported: %+v", current)
	}

	legacyHeader := []string{"siteName", "contactName", "contactNumber", "contactEmail"}
	if err := validateSitesCSVHeader(legacyHeader); err != nil {
		t.Fatalf("legacy header rejected: %v", err)
	}
	legacy := buildSitePreviewRow(2, []string{"Old Site", "Jane Doe", "555-0100", "jane@example.com"})
	if !legacy.Valid || legacy.Data.Address != "" || legacy.Data.ContactName != "Jane Doe" {
		t.Fatalf("legacy row not preserved: %+v", legacy)
	}
}

func TestSiteCSVExportIncludesAddress(t *testing.T) {
	wantHeader := []string{"sitename", "address", "contactname", "contactnumber", "contactemail"}
	if got := dataExportHeader("sites"); !reflect.DeepEqual(got, wantHeader) {
		t.Fatalf("site export header = %v, want %v", got, wantHeader)
	}
	got, err := dataExportRow("sites", bson.M{
		"name":    "Central Gwinnett HS",
		"address": "564 W Crogan St NW, Lawrenceville, GA 30046",
		"contact": "Jane Doe",
		"phone":   "555-0100",
		"email":   "jane@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Central Gwinnett HS", "564 W Crogan St NW, Lawrenceville, GA 30046", "Jane Doe", "555-0100", "jane@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("site export row = %v, want %v", got, want)
	}
}
