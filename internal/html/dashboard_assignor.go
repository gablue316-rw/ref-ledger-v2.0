package main

import (
	"context"
	"log"
	"strings"

	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type dashboardAssignorContact struct {
	ID               string                     `bson:"id"`
	AssignorContacts []database.AssignorContact `bson:"assignorContacts"`
}

func dashboardAssignorName(name string) string {
	name = strings.TrimSpace(name)
	if strings.EqualFold(name, "Unassigned") {
		return ""
	}
	return name
}

func (contact dashboardAssignorContact) assignorFor(assignor string) database.AssignorContact {
	name := dashboardAssignorName(assignor)
	if name != "" {
		for _, entry := range contact.AssignorContacts {
			if strings.EqualFold(name, strings.TrimSpace(entry.Name)) {
				return entry
			}
		}
	}
	return database.AssignorContact{}
}

func (contact dashboardAssignorContact) phoneFor(assignor string) string {
	return contact.assignorFor(assignor).Phone
}

func loadDashboardAssignorContacts(ctx context.Context, tenantID string, games []model.HtmlResponse) map[string]dashboardAssignorContact {
	contacts := make(map[string]dashboardAssignorContact)
	var associationIDs []string
	for _, game := range games {
		if game.Association == "" || dashboardAssignorName(game.Assignor) == "" {
			continue
		}
		if _, seen := contacts[game.Association]; !seen {
			associationIDs = append(associationIDs, game.Association)
			contacts[game.Association] = dashboardAssignorContact{}
		}
	}
	if len(associationIDs) == 0 {
		return contacts
	}

	cursor, err := database.Client.Database(database.Database).Collection("associations").Find(
		ctx,
		bson.M{"tenantId": tenantID, "id": bson.M{"$in": associationIDs}},
		options.Find().SetProjection(bson.M{"_id": 0, "id": 1, "assignorContacts": 1}),
	)
	if err != nil {
		log.Printf("GetGames: unable to load association contacts: %v", err)
		return contacts
	}
	defer cursor.Close(ctx)
	for cursor.Next(ctx) {
		var contact dashboardAssignorContact
		if err := cursor.Decode(&contact); err != nil {
			log.Printf("GetGames: unable to read an association contact: %v", err)
			continue
		}
		contacts[contact.ID] = contact
	}
	if err := cursor.Err(); err != nil {
		log.Printf("GetGames: error reading association contacts: %v", err)
	}
	return contacts
}
