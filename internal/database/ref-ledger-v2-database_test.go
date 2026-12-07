package database

import (
	"context"
	"net/url"
	"testing"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestSiteAddressSurvivesDocumentConversions(t *testing.T) {
	const address = "564 W Crogan St NW, Lawrenceville, GA 30046"
	collection := &SiteCollection{}
	street, city, state, zip := "564 W Crogan St NW", "Lawrenceville", "GA", "00501-6789"
	site := collection.ConvJsonToSite(SiteJson{
		Name: "Central Gwinnett HS", Address: address,
		Street: &street, City: &city, State: &state, Zip: &zip,
	})
	encoded, err := bson.Marshal(collection.convSiteToDoc(site))
	if err != nil {
		t.Fatal(err)
	}
	var doc SiteDoc
	if err := bson.Unmarshal(encoded, &doc); err != nil {
		t.Fatal(err)
	}
	converted := collection.convDocToSite(doc)
	if converted.Address != address || converted.Street != "564 W Crogan St NW" ||
		converted.City != "Lawrenceville" || converted.State != "GA" || converted.Zip != "00501-6789" {
		t.Fatalf("site address fields = %+v", converted)
	}
}

func TestSiteUpdatePreservesLegacyAddress(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("direct structured update", func(mt *mtest.T) {
		oldClient, oldDatabase := Client, Database
		Client, Database = mt.Client, mt.DB.Name()
		defer func() { Client, Database = oldClient, oldDatabase }()

		document := bson.D{
			{Key: "_id", Value: "site-id"},
			{Key: "tenantId", Value: "tenant-a"},
			{Key: "name", Value: "Legacy Site"},
			{Key: "address", Value: "1 Main St, Suite 2, Atlanta, GA"},
			{Key: "contact", Value: "Old Contact"},
			{Key: "street", Value: "10 Main St"},
			{Key: "city", Value: "Atlanta"},
			{Key: "state", Value: "GA"},
			{Key: "zip", Value: "00501"},
		}
		raw, err := bson.Marshal(document)
		if err != nil {
			mt.Fatal(err)
		}
		namespace := mt.DB.Name() + ".sites"
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, namespace, mtest.FirstBatch, document),
			mtest.CreateCursorResponse(0, namespace, mtest.FirstBatch, document),
			mtest.CreateSuccessResponse(bson.E{Key: "n", Value: int32(1)}, bson.E{Key: "nModified", Value: int32(1)}),
		)
		collection := &SiteCollection{Coll: mt.DB.Collection("sites")}
		err = collection.UpdateWithContext(context.Background(), Site{
			Version: RecordVersion(raw), Name: "Legacy Site", Contact: "New Contact", Street: "11 Main St",
		}, "tenant-a")
		if err != nil {
			mt.Fatalf("update failed: %v", err)
		}
		events := mt.GetAllStartedEvents()
		updateIndex := -1
		for i, event := range events {
			if event.CommandName == "update" {
				updateIndex = i
				break
			}
		}
		if updateIndex < 0 {
			mt.Fatalf("update command not found in events")
		}
		updates, err := events[updateIndex].Command.Lookup("updates").Array().Values()
		if err != nil || len(updates) != 1 {
			mt.Fatalf("update payload missing: %v %v", updates, err)
		}
		replacement := updates[0].Document().Lookup("u").Document()
		if got := replacement.Lookup("address").StringValue(); got != "1 Main St, Suite 2, Atlanta, GA" {
			mt.Fatalf("legacy address changed to %q", got)
		}
		if replacement.Lookup("street").StringValue() != "11 Main St" ||
			replacement.Lookup("city").StringValue() != "Atlanta" ||
			replacement.Lookup("state").StringValue() != "GA" ||
			replacement.Lookup("zip").StringValue() != "00501" {
			mt.Fatalf("unrelated update did not preserve structured address: %s", replacement)
		}
	})
}

func TestBuildAtlasURIUsesAdminAuthenticationAndTLS(t *testing.T) {
	t.Setenv("MONGODB_USERNAME", "monitor-test@example.test")
	t.Setenv("MONGODB_PASSWORD", "password-with-special-characters")
	t.Setenv("MONGODB_HOST", "cluster.example.test")
	t.Setenv("MONGODB_APP_NAME", "ref-ledger-test")
	t.Setenv("MONGODB_NAME", "refLedger_test")

	uri, isAtlas, err := BuildAtlasURI()
	if err != nil {
		t.Fatal(err)
	}
	if !isAtlas {
		t.Fatal("BuildAtlasURI did not identify an Atlas connection")
	}
	parsed, err := url.Parse(uri)
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Query().Get("authSource") != "admin" || parsed.Query().Get("tls") != "true" {
		t.Fatalf("Atlas URI missing explicit authentication or TLS settings")
	}
	if parsed.Host != "cluster.example.test" || parsed.Path != "/refLedger_test" {
		t.Fatalf("Atlas URI selected the wrong host or database")
	}
	if parsed.User == nil {
		t.Fatal("Atlas URI did not include credentials")
	}
	if got, _ := parsed.User.Password(); got != "password-with-special-characters" {
		t.Fatal("Atlas URI did not preserve the configured password")
	}
}
