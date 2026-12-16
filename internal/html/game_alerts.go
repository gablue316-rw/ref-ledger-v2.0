package main

import (
	"context"
	"fmt"
	"log"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/model"
)

func runGameAlerts(ctx context.Context, db *mongo.Database, loc *time.Location, channel string, mail sendDigest, push pushSender) {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	for {
		if err := gameAlertPass(ctx, db, time.Now().In(loc), channel, mail, push); err != nil && ctx.Err() == nil {
			log.Printf("Pending game %s alert scan interrupted", channel)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func gameAlertPass(ctx context.Context, db *mongo.Database, now time.Time, channel string, mail sendDigest, push pushSender) error {
	started := time.Now()
	queue := db.Collection(database.GameAlerts)
	due := bson.M{"channel": channel, "next": bson.M{"$lte": now}}
	cur, err := queue.Find(ctx, due, options.Find().SetLimit(100))
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var job database.GameAlert
		if err := cur.Decode(&job); err != nil {
			return err
		}
		release, err := beginMaintenanceWrite(db)
		if err != nil {
			return err
		}
		err = claimGameAlert(ctx, db, now.Add(time.Since(started)), job, mail, push)
		release()
		if err != nil {
			log.Printf("Pending game %s alert not confirmed", channel)
		}
	}
	return cur.Err()
}

func claimGameAlert(parent context.Context, db *mongo.Database, now time.Time, job database.GameAlert, mail sendDigest, push pushSender) error {
	ctx, cancel := context.WithTimeout(parent, 25*time.Second)
	defer cancel()
	queue := db.Collection(database.GameAlerts)
	// Compare the original retry timestamp so only one replica sends this attempt.
	lease := now.Add(2 * time.Minute)
	res, err := queue.UpdateOne(ctx, bson.M{"_id": job.ID, "next": job.Next}, bson.M{"$set": bson.M{"next": lease}})
	if err != nil || res.MatchedCount == 0 {
		return err
	}
	err = sendGameAlert(ctx, db, now, job, mail, push)
	if err != nil && err != mongo.ErrNoDocuments {
		return err
	}
	_, err = queue.DeleteOne(ctx, bson.M{"_id": job.ID, "next": lease})
	return err
}

func sendGameAlert(ctx context.Context, db *mongo.Database, now time.Time, j database.GameAlert, mail sendDigest, push pushSender) error {
	// The next morning's digest takes over any remaining reminders.
	if !now.Before(j.Morning.In(now.Location()).AddDate(0, 0, 1)) {
		return nil
	}
	var g model.GameDoc
	filter := bson.M{"tenantId": j.Tenant, "gameId": j.GameID, "pendingAlertAt": j.Saved, "status": "Pending"}
	if j.Association != "" {
		filter["association"] = j.Association
	} else {
		filter["association"] = bson.M{"$in": bson.A{"", nil}}
	}
	if err := db.Collection("games").FindOne(ctx, filter).Decode(&g); err != nil {
		return err
	}
	if !g.GameDateTime.After(now) {
		return nil
	}
	user := bson.M{"tenantId": j.Tenant, "username": j.Username, "pendingNotifications.enabled": true, "pendingNotifications.method": bson.M{"$in": bson.A{j.Channel, "both"}}}
	if j.Channel == "email" {
		if validGameEmailAddress(j.Username) == "" {
			return nil
		}
		user["emailVerified"] = bson.M{"$ne": false}
	}
	if err := db.Collection("users").FindOne(ctx, user, options.FindOne().SetProjection(bson.M{"_id": 1})).Err(); err != nil {
		return err
	}
	body := digest([]model.GameDoc{g}, j.Morning.In(now.Location()))
	if body == "" {
		return nil
	}
	if j.Rescheduled {
		body = "Pending game rescheduled\n" + body
	} else {
		body = "Pending game added\n" + body
	}
	if j.Channel == "email" {
		if !mail(ctx, j.Username, body, "alert/"+j.ID.Hex()) {
			return fmt.Errorf("unconfirmed email")
		}
		return nil
	}
	devices := db.Collection("pendingDevices")
	owner := bson.M{"tenantId": j.Tenant, "username": j.Username, "binding": j.Binding}
	var d pushDevice
	if err := devices.FindOne(ctx, owner).Decode(&d); err != nil {
		return err
	}
	switch push(ctx, d, j.Morning.In(now.Location()).Format("2006-01-02"), body, j.ID.Hex()) {
	case pushRetry:
		return fmt.Errorf("unconfirmed push")
	case pushUnregistered:
		owner["_id"] = d.ID
		_, err := devices.DeleteOne(ctx, owner)
		return err
	}
	return nil
}
