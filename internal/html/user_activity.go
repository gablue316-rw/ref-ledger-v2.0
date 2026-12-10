package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"ref-ledger-v2/internal/database"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const userActivityInterval = 5 * time.Minute

func recordUserAction(r *http.Request, tenantID string) {
	username, _ := r.Context().Value(authenticatedUsernameKey{}).(string)
	recordUserActivity(r.Context(), tenantID, username, time.Now(), false)
}

// Activity is independent of the session lifetime and of Monitor's user
// edit version. A failed telemetry write must not fail the user's operation.
func recordUserActivity(parent context.Context, tenantID, username string, now time.Time, signIn bool) {
	if database.Client == nil || tenantID == "" || username == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(parent), 2*time.Second)
	defer cancel()

	db := database.Client.Database(database.GetMongoDbName())
	var user struct {
		ID primitive.ObjectID `bson:"_id"`
	}
	err := db.Collection("users").FindOne(ctx, bson.M{"tenantId": tenantID, "username": username},
		options.FindOne().SetProjection(bson.M{"_id": 1})).Decode(&user)
	if errors.Is(err, mongo.ErrNoDocuments) {
		return
	}
	if err != nil {
		log.Printf("Unable to resolve user activity account: category=%s", database.SafeErrorCategory(err))
		return
	}
	if user.ID.IsZero() {
		return
	}

	fields := bson.M{"tenantId": bson.M{"$literal": tenantID}}
	if signIn {
		fields["lastSignInAt"] = bson.M{"$max": bson.A{"$lastSignInAt", now}}
		fields["lastActiveAt"] = bson.M{"$max": bson.A{"$lastActiveAt", now}}
	} else {
		cutoff := now.Add(-userActivityInterval)
		fields["lastActiveAt"] = bson.M{"$cond": bson.A{
			bson.M{"$lte": bson.A{bson.M{"$ifNull": bson.A{"$lastActiveAt", cutoff}}, cutoff}},
			now,
			"$lastActiveAt",
		}}
	}
	collection := db.Collection("userActivity")
	filter := bson.M{"_id": user.ID}
	update := mongo.Pipeline{{{Key: "$set", Value: fields}}}
	_, err = collection.UpdateOne(ctx, filter, update, options.Update().SetUpsert(true))
	if mongo.IsDuplicateKeyError(err) {
		_, err = collection.UpdateOne(ctx, filter, update)
	}
	if err != nil {
		log.Printf("Unable to record user activity: category=%s", database.SafeErrorCategory(err))
	}
}
