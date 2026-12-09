package database

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"ref-ledger-v2/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

const defaultSessionIdleTimeout = 15 * time.Minute

// SessionIdleTimeout resolves the timeout for a new session. A missing settings
// document (including a missing collection), field, or null leaves the override unset.
func SessionIdleTimeout(ctx context.Context) (time.Duration, error) {
	var settings struct {
		Minutes *int64 `bson:"sessionIdleTimeoutMinutes"`
	}
	err := Client.Database(GetMongoDbName()).Collection("systemSettings").
		FindOne(ctx, bson.M{"_id": "global"}).Decode(&settings)
	if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
		return 0, fmt.Errorf("read session idle timeout: %w", err)
	}
	if settings.Minutes != nil {
		return idleTimeoutFromMinutes(*settings.Minutes)
	}

	value := strings.TrimSpace(os.Getenv("SESSION_IDLE_TIMEOUT_MINUTES"))
	if value == "" {
		return defaultSessionIdleTimeout, nil
	}
	minutes, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, errors.New("SESSION_IDLE_TIMEOUT_MINUTES must be a positive whole number of minutes")
	}
	return idleTimeoutFromMinutes(minutes)
}

func idleTimeoutFromMinutes(minutes int64) (time.Duration, error) {
	const maxMinutes = int64((1<<63 - 1) / time.Minute)
	if minutes < 1 || minutes > maxMinutes {
		return 0, fmt.Errorf("session idle timeout must be between 1 and %d minutes", maxMinutes)
	}
	return time.Duration(minutes) * time.Minute, nil
}

// ActiveSessionFilter also protects operations during the interval before MongoDB
// removes an expired record via the TTL index.
func ActiveSessionFilter(filter bson.M, now time.Time) bson.M {
	filter["expiresAt"] = bson.M{"$gt": now}
	return filter
}

// SessionActivityUpdate updates the activity and its deadline together. Use the
// latest timestamp so concurrent requests cannot move the deadline backward.
func SessionActivityUpdate(now time.Time) mongo.Pipeline {
	defaultMillis := defaultSessionIdleTimeout.Milliseconds()
	return mongo.Pipeline{
		{{Key: "$set", Value: bson.M{
			"createdAt":         bson.M{"$ifNull": bson.A{"$createdAt", bson.M{"$subtract": bson.A{"$expiresAt", defaultMillis}}}},
			"lastActivityAt":    bson.M{"$max": bson.A{"$lastActivityAt", now}},
			"idleTimeoutMillis": bson.M{"$ifNull": bson.A{"$idleTimeoutMillis", defaultMillis}},
		}}},
		{{Key: "$set", Value: bson.M{
			"expiresAt": bson.M{"$add": bson.A{"$lastActivityAt", "$idleTimeoutMillis"}},
		}}},
	}
}

// TouchWebSession authenticates the cookie and records a qualifying request.
func TouchWebSession(r *http.Request) (*model.Session, error) {
	cookie, err := r.Cookie("rl_session")
	if err != nil || cookie.Value == "" {
		return nil, http.ErrNoCookie
	}
	now := time.Now()
	filter := ActiveSessionFilter(WebSessionFilter(cookie.Value), now)
	var session model.Session
	err = Client.Database(GetMongoDbName()).Collection("sessions").
		FindOneAndUpdate(r.Context(), filter, SessionActivityUpdate(now),
			options.FindOneAndUpdate().SetReturnDocument(options.After)).Decode(&session)
	if err != nil {
		return nil, err
	}
	return &session, nil
}
