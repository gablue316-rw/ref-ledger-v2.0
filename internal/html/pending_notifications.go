package main

import (
	"mime"
	"net/http"
	"os"
	"ref-ledger-v2/internal/database"
	"strings"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/options"
)

type pendingPreferences struct {
	Enabled bool   `json:"enabled" bson:"enabled"`
	Method  string `json:"method" bson:"method"`
}

func (p pendingPreferences) valid() bool {
	return p.Method == "email" || p.Method == "android" || p.Method == "both"
}

func notificationSettings(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tenant, err := getTenantId(r)
	username, _ := r.Context().Value(authenticatedUsernameKey{}).(string)
	if err != nil || tenant == "" || tenant == "na" || username == "" {
		http.Error(w, "Account required", 403)
		return
	}
	filter := bson.M{"username": username, "tenantId": tenant}
	var result struct {
		Preferences pendingPreferences `bson:"pendingNotifications"`
	}
	switch r.Method {
	case http.MethodGet:
		users := database.Client.Database(database.GetMongoDbName()).Collection("users")
		err = users.FindOne(r.Context(), filter, options.FindOne().SetProjection(bson.M{"pendingNotifications": 1})).Decode(&result)
		if err != nil {
			http.Error(w, "Could not load preferences", 503)
			return
		}
		if !result.Preferences.valid() {
			result.Preferences = pendingPreferences{Method: "email"}
		}
	case http.MethodPost:
		media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if media != "application/json" {
			http.Error(w, "JSON required", 415)
			return
		}
		var input struct {
			Enabled *bool  `json:"enabled"`
			Method  string `json:"method"`
		}
		if !mobileDecode(w, r, &input) {
			return
		}
		result.Preferences.Method = input.Method
		if input.Enabled == nil || !result.Preferences.valid() {
			http.Error(w, "Invalid preferences", 400)
			return
		}
		result.Preferences.Enabled = *input.Enabled
		filter["role"] = bson.M{"$in": bson.A{"admin", "user"}}
		users := database.Client.Database(database.GetMongoDbName()).Collection("users")
		updated, err := users.UpdateOne(r.Context(), filter, bson.M{"$set": bson.M{"pendingNotifications": result.Preferences}})
		if err != nil {
			http.Error(w, "Could not save preferences", 503)
			return
		}
		if updated.MatchedCount != 1 {
			http.Error(w, "Permission denied", 403)
			return
		}
	default:
		w.Header().Set("Allow", "GET, POST")
		http.Error(w, "Method not allowed", 405)
		return
	}
	writeJSON(w, 200, struct {
		pendingPreferences
		PushAvailable  bool `json:"pushAvailable"`
		EmailAvailable bool `json:"emailAvailable"`
	}{result.Preferences, pushAvailable.Load(), os.Getenv("REF_LEDGER_PENDING_EMAIL") == "true" && strings.TrimSpace(os.Getenv("RESEND_API_KEY")) != ""})
}
