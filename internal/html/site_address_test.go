package main

import (
	"bytes"
	"encoding/csv"
	"io"
	"reflect"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
)

func TestSiteCSVImportSupportsStructuredAndLegacyRows(t *testing.T) {
	currentHeader := []string{"sitename", "street", "city", "state", "zip", "contactname", "contactnumber", "contactemail"}
	if err := validateSitesCSVHeader(currentHeader); err != nil {
		t.Fatalf("structured header rejected: %v", err)
	}
	current := buildSitePreviewRow(2, []string{
		"Central Gwinnett HS", "564 W Crogan St NW, Suite 200", "Lawrenceville", "GA", "00501-6789",
		"Jane Doe", "555-0100", "jane@example.com",
	})
	if !current.Valid || current.Data.Street != "564 W Crogan St NW, Suite 200" ||
		current.Data.City != "Lawrenceville" || current.Data.State != "GA" || current.Data.Zip != "00501-6789" ||
		current.Data.SiteId != current.Data.SiteName {
		t.Fatalf("structured row not imported: %+v", current)
	}
	mismatched := buildSitePreviewRow(2, []string{"Site", "Legacy address", "Contact", "Phone", "Email"}, 8)
	if mismatched.Valid || !reflect.DeepEqual(mismatched.Errors, []string{"Expected 8 columns but found 5"}) {
		t.Fatalf("mismatched row was treated as legacy: %+v", mismatched)
	}

	fiveColumnHeader := []string{"siteName", "address", "contactName", "contactNumber", "contactEmail"}
	if err := validateSitesCSVHeader(fiveColumnHeader); err != nil {
		t.Fatalf("five-column legacy header rejected: %v", err)
	}
	legacyAddress := buildSitePreviewRow(2, []string{"Old Site", "1 Main St, Suite 2, Atlanta, GA", "Jane Doe", "555-0100", "jane@example.com"})
	if !legacyAddress.Valid || legacyAddress.Data.Address != "1 Main St, Suite 2, Atlanta, GA" || legacyAddress.Data.Street != "" {
		t.Fatalf("legacy address was not kept intact: %+v", legacyAddress)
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

func TestSiteCSVExportIncludesStructuredAddressAndPreservesLegacy(t *testing.T) {
	wantHeader := []string{"sitename", "street", "city", "state", "zip", "contactname", "contactnumber", "contactemail"}
	if got := dataExportHeader("sites"); !reflect.DeepEqual(got, wantHeader) {
		t.Fatalf("site export header = %v, want %v", got, wantHeader)
	}
	got, err := dataExportRow("sites", bson.M{
		"name":    "Central Gwinnett HS",
		"street":  "564 W Crogan St NW, Suite 200",
		"city":    "Lawrenceville",
		"state":   "GA",
		"zip":     "00501-6789",
		"contact": "Jane Doe",
		"phone":   "555-0100",
		"email":   "jane@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Central Gwinnett HS", "564 W Crogan St NW, Suite 200", "Lawrenceville", "GA", "00501-6789", "Jane Doe", "555-0100", "jane@example.com"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("site export row = %v, want %v", got, want)
	}
	legacy, err := dataExportRow("sites", bson.M{"name": "Old Site", "address": "1 Main St, Suite 2, Atlanta, GA"})
	if err != nil {
		t.Fatal(err)
	}
	if legacy[1] != "1 Main St, Suite 2, Atlanta, GA" {
		t.Fatalf("legacy address export = %q", legacy[1])
	}

	var buffer bytes.Buffer
	writer := csv.NewWriter(&buffer)
	if err := writer.Write(wantHeader); err != nil {
		t.Fatal(err)
	}
	if err := writer.Write(got); err != nil {
		t.Fatal(err)
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		t.Fatal(err)
	}
	reader := csv.NewReader(&buffer)
	if _, err := reader.Read(); err != nil {
		t.Fatal(err)
	}
	roundTrip, err := reader.Read()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roundTrip, got) {
		t.Fatalf("CSV round trip = %v, want %v", roundTrip, got)
	}
	if _, err := reader.Read(); err != io.EOF {
		t.Fatalf("expected end of CSV, got %v", err)
	}
}

func TestSiteMapQueryUsesStructuredAddressOrLegacyFallback(t *testing.T) {
	if got := siteMapQuery(" 123 Main St ", "Atlanta", "GA", "00501", "old address"); got != "123 Main St, Atlanta, GA, 00501" {
		t.Fatalf("structured map query = %q", got)
	}
	if got := siteMapQuery("", "Atlanta", "GA", "00501", " old address "); got != "old address" {
		t.Fatalf("legacy map query = %q", got)
	}
	if got := siteMapQuery("", "Atlanta", "GA", "00501", ""); got != "" {
		t.Fatalf("addressless map query = %q", got)
	}
}
