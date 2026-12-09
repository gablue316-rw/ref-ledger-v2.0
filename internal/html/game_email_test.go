package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestGameEmailRecipients(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	setup := func(mt *mtest.T) {
		oldClient := database.Client
		database.Client = mt.Client
		mt.Cleanup(func() { database.Client = oldClient })
		mt.Setenv("MONGODB_NAME", mt.DB.Name())
	}
	game := model.GameDescriptor{
		Association: "MSO", Assignor: "Jane Smith",
		Officials: []model.GameOfficialDoc{
			{OfficialId: "10", Name: "Sam West"},
			{OfficialId: "10", Name: "Sam West"},
			{OfficialId: "20", Name: "Michael North"},
		},
	}
	mt.Run("group uses assigned users and resolves each ID once", func(mt *mtest.T) {
		setup(mt)
		namespace := mt.DB.Name() + ".officials"
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, namespace, mtest.FirstBatch, bson.D{{Key: "email", Value: "sam@example.com"}}),
			mtest.CreateCursorResponse(0, namespace, mtest.FirstBatch),
		)
		recipients, err := gameEmailRecipients(context.Background(), "account-a", game, "officials", "")
		if err != nil || len(recipients) != 2 || recipients[0].Address != "sam@example.com" || recipients[1].HasEmail {
			mt.Fatalf("unexpected recipients: %+v, error: %v", recipients, err)
		}
		events := mt.GetAllStartedEvents()
		if len(events) != 2 {
			mt.Fatalf("expected two lookups, got %d", len(events))
		}
		for _, event := range events {
			if got := event.Command.Lookup("filter", "tenantId").StringValue(); got != "account-a" {
				mt.Fatalf("unexpected tenant scope: %q", got)
			}
		}
		encoded, err := json.Marshal(recipients)
		if err != nil || strings.Contains(string(encoded), "sam@example.com") {
			mt.Fatalf("recipient addresses must remain server-side: %s, %v", encoded, err)
		}
	})
	mt.Run("an unassigned official ID cannot select a recipient", func(mt *mtest.T) {
		setup(mt)
		recipients, err := gameEmailRecipients(context.Background(), "account-a", game, "official", "999")
		if err != nil || len(recipients) != 0 || len(mt.GetAllStartedEvents()) != 0 {
			mt.Fatalf("unassigned official was queried: %+v, %v", recipients, err)
		}
	})
	mt.Run("assignor uses the named contact for the game's association", func(mt *mtest.T) {
		setup(mt)
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".associations", mtest.FirstBatch,
			bson.D{{Key: "assignorContacts", Value: bson.A{
				bson.M{"name": "Other Assignor", "email": "other@example.com"},
				bson.M{"name": "Jane Smith", "email": "jane@example.com"},
			}}}))
		recipients, err := gameEmailRecipients(context.Background(), "account-a", game, "assignor", "")
		if err != nil || len(recipients) != 1 || recipients[0].Address != "jane@example.com" {
			mt.Fatalf("unexpected assignor: %+v, %v", recipients, err)
		}
		filter := mt.GetStartedEvent().Command.Lookup("filter").Document()
		if filter.Lookup("tenantId").StringValue() != "account-a" || filter.Lookup("id").StringValue() != "MSO" {
			mt.Fatalf("unexpected association scope: %s", filter)
		}
	})
}

func TestAssignorEmailCompatibility(t *testing.T) {
	saved, empty := "jane@example.com", ""
	old := []database.AssignorContact{{Name: "Jane Smith", Email: &saved}}
	for _, tc := range []struct {
		name  string
		email *string
		want  string
	}{
		{name: "older client omits email", want: saved},
		{name: "updated client clears email", email: &empty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			contacts, err := database.NormalizeAssignorContacts([]database.AssignorContact{{Name: "Jane Smith", Email: tc.email}})
			if err != nil {
				t.Fatal(err)
			}
			database.PreserveAssignorEmails(contacts, old)
			if contacts[0].Email == nil || *contacts[0].Email != tc.want {
				t.Fatalf("unexpected saved email: %+v", contacts[0])
			}
		})
	}
}

func TestGameEmailSender(t *testing.T) {
	t.Setenv("RESEND_GAME_EMAIL_FROM", "")
	t.Setenv("RESEND_GAME_EMAIL_REPLY_TO", "support@example.com")
	from, replyTo, err := gameEmailSender(context.Background(), "account-a")
	if err != nil || from != defaultGameEmailFrom || replyTo != "support@example.com" {
		t.Fatalf("unexpected defaults: %q, %q, %v", from, replyTo, err)
	}

	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("verified account uses its own reply address", func(mt *mtest.T) {
		oldClient := database.Client
		database.Client = mt.Client
		mt.Cleanup(func() { database.Client = oldClient })
		mt.Setenv("MONGODB_NAME", mt.DB.Name())
		mt.Setenv("RESEND_GAME_EMAIL_FROM", "Game Notices <notices@example.com>")
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".users", mtest.FirstBatch,
			bson.D{{Key: "username", Value: "verified@example.com"}}))
		ctx := context.WithValue(context.Background(), authenticatedUsernameKey{}, "verified@example.com")
		from, replyTo, err := gameEmailSender(ctx, "account-a")
		if err != nil || from != "Game Notices <notices@example.com>" || replyTo != "verified@example.com" {
			mt.Fatalf("unexpected sender: %q, %q, %v", from, replyTo, err)
		}
		filter := mt.GetStartedEvent().Command.Lookup("filter").Document()
		if filter.Lookup("tenantId").StringValue() != "account-a" || !filter.Lookup("emailVerified").Boolean() {
			mt.Fatalf("unexpected verified-account filter: %s", filter)
		}
	})
}
