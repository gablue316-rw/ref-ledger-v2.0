package main

import (
	"context"
	"crypto/sha256"
	"fmt"
	"log"
	"os"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/resend/resend-go/v4"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/model"
)

func morning(now time.Time) time.Time {
	return time.Date(now.Year(), now.Month(), now.Day(), 7, 0, 0, 0, now.Location())
}

func pendingGames(ctx context.Context, db *mongo.Database, tenant string, start, end time.Time) ([]model.GameDoc, error) {
	filter := bson.M{"pendingAlertAt": bson.M{"$not": bson.M{"$gt": start, "$lt": start.AddDate(0, 0, 1)}}, "tenantId": tenant, "status": "Pending", "gameDateTime": bson.M{"$gte": start, "$lt": end}}
	fields := bson.M{"gameDateTime": 1, "sport": 1, "site": 1, "field": 1, "level": 1}
	cur, err := db.Collection("games").Find(ctx, filter, options.Find().SetProjection(fields).SetSort(bson.D{{Key: "gameDateTime", Value: 1}, {Key: "gameId", Value: 1}}))
	if err != nil {
		return nil, err
	}
	defer cur.Close(ctx)
	var games []model.GameDoc
	err = cur.All(ctx, &games)
	return games, err
}

func digest(games []model.GameDoc, at time.Time) string {
	var lines []string
	end := at.Add(48 * time.Hour)
	for _, g := range games {
		if g.GameDateTime.Before(at) || !g.GameDateTime.Before(end) {
			continue
		}
		details := strings.Join(strings.Fields(strings.Join([]string{g.Sport, g.Level, g.Site, g.Field}, " ")), " ")
		lines = append(lines, strings.TrimSpace(g.GameDateTime.In(at.Location()).Format("Mon Jan 2, 3:04 PM MST")+"  "+details))
	}
	return strings.Join(lines, "\n")
}

// Poll during the 7 AM Eastern hour to tolerate restarts. A per-user lease
// coordinates replicas. Resend also receives the same key on ambiguous retries.
func runPendingMail(ctx context.Context) {
	if os.Getenv("REF_LEDGER_PENDING_EMAIL") != "true" {
		return
	}
	loc, err := time.LoadLocation("America/New_York")
	key := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	if err != nil || key == "" {
		log.Print("Pending reminders unavailable: check time zone and Resend configuration")
		return
	}
	client := resend.NewClient(key)
	from := strings.TrimSpace(os.Getenv("RESEND_GAME_EMAIL_FROM"))
	if from == "" {
		from = defaultGameEmailFrom
	}
	send := func(ctx context.Context, to, body, id string) bool {
		msg := &resend.SendEmailRequest{From: from, To: []string{to}, Subject: "Ref Ledger | Pending games in the next 48 hours", Text: body}
		if strings.HasPrefix(id, "alert/") {
			msg.Subject = "Ref Ledger | Pending game update"
		}
		resp, err := client.Emails.SendWithOptions(ctx, msg, &resend.SendEmailOptions{IdempotencyKey: id})
		return err == nil && resp != nil && resp.Id != ""
	}
	db := database.Client.Database(database.GetMongoDbName())
	go runGameAlerts(ctx, db, loc, "email", send, nil)
	runMorning(ctx, loc, func(now time.Time) error { return mailPass(ctx, db, now, send) })
}
func runMorning(ctx context.Context, loc *time.Location, pass func(time.Time) error) {
	for {
		now := time.Now().In(loc)
		if now.Hour() == 7 {
			if err := pass(now); err != nil && ctx.Err() == nil {
				log.Print("Pending reminder scan interrupted")
			}
		}
		next := morning(now)
		if now.Hour() == 7 {
			next = time.Now().Add(time.Minute)
		} else if now.Hour() > 7 {
			next = next.AddDate(0, 0, 1)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
	}
}

type sendDigest func(context.Context, string, string, string) bool

func mailPass(ctx context.Context, db *mongo.Database, now time.Time, send sendDigest) error {
	at := morning(now)
	day := at.Format("2006-01-02")
	users := db.Collection("users")
	filter := bson.M{"pendingNotifications.enabled": true, "pendingNotifications.method": bson.M{"$in": bson.A{"email", "both"}}, "pendingMailDay": bson.M{"$ne": day}, "emailVerified": bson.M{"$ne": false},
		"$or": bson.A{bson.M{"pendingMailLease": bson.M{"$exists": false}}, bson.M{"pendingMailLease": bson.M{"$lte": now}}}}
	cur, err := users.Find(ctx, filter, options.Find().SetProjection(bson.M{"tenantId": 1, "username": 1}))
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var user model.User
		if err := cur.Decode(&user); err != nil {
			return err
		}
		if user.TenantID == "" || user.TenantID == "na" || validGameEmailAddress(user.Username) == "" {
			continue
		}
		games, err := pendingGames(ctx, db, user.TenantID, at, at.Add(48*time.Hour))
		if err != nil {
			log.Print("Pending games query failed")
			continue
		}
		release, err := beginMaintenanceWrite(db)
		if err != nil {
			return err
		}
		claim := bson.M{"tenantId": user.TenantID, "username": user.Username}
		for k, v := range filter {
			claim[k] = v
		}
		err = deliverPending(ctx, users, claim, user, day, digest(games, at), send)
		release()
		if err != nil {
			log.Print("Pending reminder delivery not confirmed")
		}
	}
	return cur.Err()
}

func deliverPending(parent context.Context, users *mongo.Collection, claim bson.M, user model.User, day, body string, send sendDigest) error {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	lease := time.Now().Add(2 * time.Minute)
	res, err := users.UpdateOne(ctx, claim, bson.M{"$set": bson.M{"pendingMailLease": lease}})
	if err != nil || res.MatchedCount == 0 {
		return err
	}
	if body != "" {
		id := fmt.Sprintf("pending/%x", sha256.Sum256([]byte(user.TenantID+"\x00"+user.Username+"\x00"+day)))
		if !send(ctx, user.Username, body, id) {
			return fmt.Errorf("unconfirmed send")
		}
	}
	_, err = users.UpdateOne(ctx, bson.M{"tenantId": user.TenantID, "username": user.Username, "pendingMailLease": lease}, bson.M{"$set": bson.M{"pendingMailDay": day}, "$unset": bson.M{"pendingMailLease": ""}})
	return err
}
