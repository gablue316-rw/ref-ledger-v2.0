package database

import (
	"context"
	"encoding/json"
	"testing"

	"ref-ledger-v2/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/bsontype"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestOfficialAssociationJSONAndBSON(t *testing.T) {
	id := primitive.NewObjectID()
	for _, tc := range []struct {
		name, input string
		included    bool
		bsonType    bsontype.Type
	}{
		{"omitted", `{}`, false, bsontype.Null},
		{"none", `{"associationIds":null}`, true, bsontype.Null},
		{"empty", `{"associationIds":[]}`, true, bsontype.Null},
		{"linked", `{"associationIds":["` + id.Hex() + `"]}`, true, bsontype.Array},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var input OfficialJson
			if err := json.Unmarshal([]byte(tc.input), &input); err != nil {
				t.Fatal(err)
			}
			if (input.AssociationIDs != nil) != tc.included {
				t.Fatal("could not distinguish an omitted membership from an explicit selection")
			}
			doc := OfficialDoc{}
			if len(input.AssociationIDs) > 0 {
				doc.AssociationIDs = input.AssociationIDs
			}
			raw, err := bson.Marshal(doc)
			if err != nil {
				t.Fatal(err)
			}
			value := bson.Raw(raw).Lookup("associationIds")
			if value.Type != tc.bsonType {
				t.Fatalf("stored %v, expected %v", value.Type, tc.bsonType)
			}
			if value.Type == bsontype.Array && value.Array().Index(0).Value().ObjectID() != id {
				t.Fatal("stored the wrong Association ObjectId")
			}
		})
	}
}

func TestResolveGameOfficialAssociation(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	id := primitive.NewObjectID()
	for _, tc := range []struct {
		name     string
		linked   bool
		matches  bool
		override bool
		wantErr  bool
	}{
		{name: "unrestricted"},
		{name: "linked to game association", linked: true, matches: true},
		{name: "linked elsewhere", linked: true, wantErr: true},
		{name: "explicit override", linked: true, override: true},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			official := bson.D{{Key: "id", Value: int64(7)}, {Key: "firstName", Value: "Jane"}, {Key: "lastName", Value: "Doe"}}
			if tc.linked {
				official = append(official, bson.E{Key: "associationIds", Value: []primitive.ObjectID{id}})
			}
			mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".officials", mtest.FirstBatch, official))
			if tc.linked && !tc.override {
				count := int64(0)
				if tc.matches {
					count = 1
				}
				mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".associations", mtest.FirstBatch, bson.D{{Key: "n", Value: count}}))
			}
			assignment := model.GameOfficialDoc{Title: "Umpire", OfficialId: "7", AssociationOverride: tc.override}
			err := resolveGameOfficial(context.Background(), mt.DB, "account-a", "MSO", &assignment)
			if (err != nil) != tc.wantErr {
				mt.Fatalf("resolveGameOfficial() error = %v, want error %v", err, tc.wantErr)
			}
			if err == nil && assignment.Name != "Jane Doe" {
				mt.Fatalf("resolved name = %q", assignment.Name)
			}
		})
	}
}
