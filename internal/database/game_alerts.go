package database

import (
	"context"
	"log"
	"os"
	"time"
	_ "time/tzdata"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"ref-ledger-v2/internal/model"
)

const GameAlerts = "pendingGameAlerts"

type GameAlert struct {
	ID          primitive.ObjectID `bson:"_id,omitempty"`
	Tenant      string             `bson:"tenantId"`
	Username    string             `bson:"username"`
	Channel     string             `bson:"channel"`
	Binding     string             `bson:"binding,omitempty"`
	GameID      int64              `bson:"gameId"`
	Association string             `bson:"association"`
	Saved       time.Time          `bson:"saved"`

	Morning     time.Time `bson:"morning"`
	Rescheduled bool      `bson:"rescheduled"`
	Next        time.Time `bson:"next"`
}

func alertMorning(now time.Time, previous *model.GameDoc, game model.GameDoc) time.Time {
	at := time.Date(now.Year(), now.Month(), now.Day(), 7, 0, 0, 0, now.Location())
	end := at.Add(48 * time.Hour)
	if !now.After(at) || game.Status != "Pending" || !game.GameDateTime.After(now) || !game.GameDateTime.Before(end) {
		return time.Time{}
	}
	if previous != nil && !previous.GameDateTime.Before(at) && previous.GameDateTime.Before(end) {
		return time.Time{}
	}
	return at
}

// Mark the game in the same write so a late morning scan cannot also
// include it. Only enqueue after the insert or conditional update succeeds.
func prepareAlert(previous *model.GameDoc, g *model.GameDoc) {
	if os.Getenv("REF_LEDGER_PENDING_EMAIL") != "true" && os.Getenv("REF_LEDGER_PENDING_FCM") != "true" {
		return
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return
	}
	now := time.Now().In(loc)
	if !alertMorning(now, previous, *g).IsZero() {
		g.AlertAt = now
	}
}

func gameSaved(parent context.Context, coll *mongo.Collection, rescheduled bool, game model.GameDoc) {
	if game.AlertAt.IsZero() || coll.Name() != "games" || game.TenantId == "" || game.TenantId == "na" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 3*time.Second)
	defer cancel()
	if err := QueueGameAlerts(ctx, coll.Database(), game, rescheduled); err != nil {
		log.Print("Game saved but pending alert queue failed")
	}
}

// QueueGameAlerts records separate retries for each opted-in destination.
func QueueGameAlerts(ctx context.Context, db *mongo.Database, g model.GameDoc, rescheduled bool) error {
	mail, push := os.Getenv("REF_LEDGER_PENDING_EMAIL") == "true", os.Getenv("REF_LEDGER_PENDING_FCM") == "true"
	now := g.AlertAt
	at := alertMorning(now, nil, g)
	if at.IsZero() {
		return nil
	}
	users, err := db.Collection("users").Find(ctx, bson.M{"tenantId": g.TenantId, "pendingNotifications.enabled": true}, options.Find().SetProjection(bson.M{"username": 1, "pendingNotifications": 1, "emailVerified": 1}))
	if err != nil {
		return err
	}
	defer users.Close(ctx)
	var jobs []any
	for users.Next(ctx) {
		var u struct {
			Username    string
			Verified    *bool                   `bson:"emailVerified"`
			Preferences struct{ Method string } `bson:"pendingNotifications"`
		}
		if err := users.Decode(&u); err != nil {
			return err
		}
		if u.Username == "" {
			continue
		}
		job := GameAlert{Tenant: g.TenantId, Username: u.Username, GameID: g.GameId, Association: g.Association, Morning: at, Next: now, Saved: now, Rescheduled: rescheduled}
		method := u.Preferences.Method
		if mail && (method == "both" || method == "email") && (u.Verified == nil || *u.Verified) {
			job.Channel = "email"
			jobs = append(jobs, job)
		}
		if push && (method == "both" || method == "android") {
			bindings, err := db.Collection("pendingDevices").Distinct(ctx, "binding", bson.M{"tenantId": g.TenantId, "username": u.Username})
			if err != nil {
				return err
			}
			job.Channel = "android"
			for _, b := range bindings {
				if binding, ok := b.(string); ok && binding != "" {
					job.Binding = binding
					jobs = append(jobs, job)
				}
			}
		}
	}
	if err := users.Err(); err != nil {
		return err
	}
	if len(jobs) == 0 {
		return nil
	}
	_, err = db.Collection(GameAlerts).InsertMany(ctx, jobs)
	return err
}
