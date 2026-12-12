package main

import (
	"bytes"
	"encoding/csv"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
)

func TestOfficialsAssociationCSVRoundTrip(t *testing.T) {
	mso := primitive.NewObjectID()
	gollc := primitive.NewObjectID()
	quoted := primitive.NewObjectID()
	codes := map[primitive.ObjectID]string{mso: "MSO", gollc: "GOLLC", quoted: `South, "Metro"`}
	for _, tc := range []struct {
		ids   []primitive.ObjectID
		codes []string
	}{
		{},
		{[]primitive.ObjectID{mso}, []string{"MSO"}},
		{[]primitive.ObjectID{mso, gollc}, []string{"MSO", "GOLLC"}},
		{[]primitive.ObjectID{mso, quoted}, []string{"MSO", `South, "Metro"`}},
	} {
		doc := bson.M{"firstName": "Jane", "lastName": "Doe", "address": "123 Main, Apt 4", "associationIds": tc.ids}
		associationList, err := officialExportAssociations(doc, codes)
		if err != nil {
			t.Fatal(err)
		}
		doc["associations"] = associationList
		row, err := dataExportRow("officials", doc)
		if err != nil {
			t.Fatal(err)
		}
		var buffer bytes.Buffer
		writer := csv.NewWriter(&buffer)
		if err := writer.WriteAll([][]string{dataExportHeader("officials"), row}); err != nil {
			t.Fatal(err)
		}
		output, err := csv.NewReader(&buffer).ReadAll()
		if err != nil {
			t.Fatal(err)
		}
		if err := validateOfficialsCSVHeader(output[0]); err != nil {
			t.Fatal(err)
		}
		preview := buildOfficialPreviewRow(2, output[1])
		if !preview.Valid || preview.Data.Address != "123 Main, Apt 4" {
			t.Fatalf("invalid preview: %#v", preview)
		}
		if len(tc.codes) == 0 && preview.Data.Associations == "" {
			continue
		}
		got, err := csv.NewReader(strings.NewReader(preview.Data.Associations)).Read()
		if err != nil || !reflect.DeepEqual(got, tc.codes) {
			t.Fatalf("association codes: got %v (%v), want %v", got, err, tc.codes)
		}
	}
	if err := validateOfficialsCSVHeader([]string{"firstname", "lastname", "phone", "email", "address"}); err != nil {
		t.Fatalf("legacy header: %v", err)
	}
}

func TestOfficialsTemplateIncludesImportableExample(t *testing.T) {
	response := httptest.NewRecorder()
	DownloadOfficialsTemplateHandler(response, httptest.NewRequest("GET", "/api/import/officials/template", nil))
	rows, err := csv.NewReader(response.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected a header and one example row, got %d rows", len(rows))
	}
	if err := validateOfficialsCSVHeader(rows[0]); err != nil {
		t.Fatal(err)
	}
	example := buildOfficialPreviewRow(2, rows[1])
	if !example.Valid || example.Data.Associations != "MSO,GOLLC" {
		t.Fatalf("invalid example row: %#v", example)
	}
}
