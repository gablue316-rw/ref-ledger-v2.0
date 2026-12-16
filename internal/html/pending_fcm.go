package main

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"golang.org/x/oauth2/google"
	"golang.org/x/oauth2/jwt"
	"ref-ledger-v2/internal/database"
)

var pushAvailable atomic.Bool

type pushDevice struct {
	ID       string `bson:"_id"`
	Tenant   string `bson:"tenantId"`
	Username string `bson:"username"`
	Binding  string `bson:"binding"`
	Token    string `bson:"token"`
}

func pendingDevice(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		http.Error(w, "Method not allowed", 405)
		return
	}
	tenant, err := getTenantId(r)
	username, _ := r.Context().Value(authenticatedUsernameKey{}).(string)
	if err != nil || tenant == "" || tenant == "na" || username == "" {
		http.Error(w, "Account required", 403)
		return
	}
	var input struct {
		Binding string `json:"binding"`
		Token   string `json:"token"`
		Remove  bool   `json:"remove"`
	}
	if !mobileDecode(w, r, &input) {
		return
	}
	if _, err := uuid.Parse(input.Binding); err != nil || len(input.Binding) != 36 {
		http.Error(w, "Invalid device", 400)
		return
	}
	owner := bson.M{"tenantId": tenant, "username": username, "binding": input.Binding}
	devices := database.Client.Database(database.GetMongoDbName()).Collection("pendingDevices")
	if input.Remove {
		_, err = devices.DeleteMany(r.Context(), owner)
	} else {
		if len(input.Token) < 16 || len(input.Token) > 4096 || strings.ContainsAny(input.Token, " \t\r\n") {
			http.Error(w, "Invalid token", 400)
			return
		}
		// A token belongs to one account at a time. A binding changes on explicit sign-out.
		id := fmt.Sprintf("%x", sha256.Sum256([]byte(input.Token)))
		fields := bson.M{"tenantId": tenant, "username": username, "binding": input.Binding, "token": input.Token, "updatedAt": time.Now()}
		_, err = devices.UpdateOne(r.Context(), bson.M{"_id": id}, bson.M{"$set": fields}, options.Update().SetUpsert(true))
		if err == nil {
			owner["_id"] = bson.M{"$ne": id}
			_, err = devices.DeleteMany(r.Context(), owner)
		}
	}
	if err != nil {
		http.Error(w, "Device update failed", 503)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

type pushResult int

const (
	pushRetry pushResult = iota
	pushAccepted
	pushUnregistered
)

type pushSender func(context.Context, pushDevice, string, string, string) pushResult

func fcmSender(client *http.Client, project string) pushSender {
	endpoint := "https://fcm.googleapis.com/v1/projects/" + url.PathEscape(project) + "/messages:send"
	return func(ctx context.Context, d pushDevice, day, body, event string) pushResult {
		if len(body) > 3000 {
			body = strings.ToValidUTF8(body[:3000], "") + "… Open Ref Ledger for all games."
		}
		data := bson.M{"day": day, "binding": d.Binding, "body": body}
		android := bson.M{"priority": "high", "ttl": "3600s"}
		if event == "" {
			android["collapse_key"] = "pending_games"
		} else {
			data["event"] = event
		}
		message := bson.M{"token": d.Token, "data": data, "android": android}
		payload, err := json.Marshal(bson.M{"message": message})
		if err != nil {
			return pushRetry
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return pushRetry
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := client.Do(req)
		if err != nil {
			return pushRetry
		}
		defer resp.Body.Close()
		var result struct {
			Name  string
			Error struct{ Details []struct{ ErrorCode string } }
		}
		if json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&result) != nil {
			return pushRetry
		}
		if resp.StatusCode == 200 && result.Name != "" {
			return pushAccepted
		}
		for _, detail := range result.Error.Details {
			if detail.ErrorCode == "UNREGISTERED" {
				return pushUnregistered
			}
		}
		return pushRetry
	}
}

const firebasePartPrefix = "FIREBASE_SA_B64_"

// Back4App limits each name plus value to 1023 characters. The helper
// splits one unpadded base64url string into four sequential parts.
func firebaseParts() ([]byte, error) {
	var parts [4]string
	configured := false
	for i := range parts {
		parts[i] = strings.TrimSpace(os.Getenv(fmt.Sprintf("%s%d", firebasePartPrefix, i+1)))
		configured = configured || parts[i] != ""
	}
	if !configured {
		return nil, nil
	}
	for i, part := range parts {
		if part == "" {
			return nil, fmt.Errorf("missing %s%d", firebasePartPrefix, i+1)
		}
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(strings.Join(parts[:], ""))
	if err != nil {
		return nil, fmt.Errorf("invalid encoding in FIREBASE_SA_B64_1 through 4")
	}
	return raw, nil
}

// Prefer the hosted secret. Never silently switch Firebase projects when
// an explicitly supplied secret is malformed. Keep errors free of key material.
func firebaseCredentials() (*jwt.Config, string, error) {
	source := "FIREBASE_SERVICE_ACCOUNT_JSON"
	raw := []byte(strings.TrimSpace(os.Getenv(source)))
	parts, err := firebaseParts()
	if err != nil {
		return nil, "", err
	}
	if parts != nil {
		if len(raw) > 0 {
			return nil, "", fmt.Errorf("remove FIREBASE_SERVICE_ACCOUNT_JSON when using FIREBASE_SA_B64_1 through 4")
		}
		source = "FIREBASE_SA_B64_1 through 4"
		raw = parts
	} else if len(raw) == 0 {
		source = "GOOGLE_APPLICATION_CREDENTIALS"
		path := strings.TrimSpace(os.Getenv(source))
		if path == "" {
			return nil, "", fmt.Errorf("set FIREBASE_SERVICE_ACCOUNT_JSON, FIREBASE_SA_B64_1 through 4, or GOOGLE_APPLICATION_CREDENTIALS")
		}
		var err error
		raw, err = os.ReadFile(path)
		if err != nil {
			return nil, "", fmt.Errorf("cannot read file specified by %s", source)
		}
	}
	var account struct {
		Project string `json:"project_id"`
	}
	if json.Unmarshal(raw, &account) != nil || strings.TrimSpace(account.Project) == "" {
		return nil, "", fmt.Errorf("invalid JSON or missing project_id in %s", source)
	}
	cfg, err := google.JWTConfigFromJSON(raw, "https://www.googleapis.com/auth/firebase.messaging")
	if err != nil || strings.TrimSpace(cfg.Email) == "" {
		return nil, "", fmt.Errorf("expected service account with client_email in %s", source)
	}
	if !validFirebaseKey(cfg.PrivateKey) {
		return nil, "", fmt.Errorf("invalid service account private_key in %s", source)
	}
	cfg.TokenURL = "https://oauth2.googleapis.com/token"
	return cfg, account.Project, nil
}

// The OAuth client otherwise defers parsing until the first delivery.
func validFirebaseKey(raw []byte) bool {
	if block, _ := pem.Decode(raw); block != nil {
		raw = block.Bytes
	}
	if key, err := x509.ParsePKCS8PrivateKey(raw); err == nil {
		_, ok := key.(*rsa.PrivateKey)
		return ok
	}
	_, err := x509.ParsePKCS1PrivateKey(raw)
	return err == nil
}

func runPendingPush(ctx context.Context) {
	if os.Getenv("REF_LEDGER_PENDING_FCM") != "true" {
		return
	}
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		return
	}
	cfg, project, err := firebaseCredentials()
	if err != nil {
		log.Printf("Pending push disabled: %v", err)
		return
	}
	client := cfg.Client(ctx)
	client.Timeout = 15 * time.Second
	send := fcmSender(client, project)
	db := database.Client.Database(database.GetMongoDbName())
	go runGameAlerts(ctx, db, loc, "android", nil, send)
	pushAvailable.Store(true)
	defer pushAvailable.Store(false)
	runMorning(ctx, loc, func(now time.Time) error { return pushPass(ctx, db, now, send) })
}

func pushPass(ctx context.Context, db *mongo.Database, now time.Time, send pushSender) error {
	day := now.Format("2006-01-02")
	devices := db.Collection("pendingDevices")
	due := bson.M{"sentDay": bson.M{"$ne": day}, "$or": bson.A{bson.M{"lease": bson.M{"$exists": false}}, bson.M{"lease": bson.M{"$lte": now}}}}
	cur, err := devices.Find(ctx, due)
	if err != nil {
		return err
	}
	defer cur.Close(ctx)
	for cur.Next(ctx) {
		var device pushDevice
		if err := cur.Decode(&device); err != nil {
			return err
		}
		if device.Tenant == "" || device.Username == "" || device.Binding == "" || device.Token == "" {
			continue
		}
		filter := bson.M{"tenantId": device.Tenant, "username": device.Username, "pendingNotifications.enabled": true, "pendingNotifications.method": bson.M{"$in": bson.A{"android", "both"}}}
		err := db.Collection("users").FindOne(ctx, filter, options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
		if err == mongo.ErrNoDocuments {
			continue
		}
		if err != nil {
			return err
		}
		at := morning(now)
		games, err := pendingGames(ctx, db, device.Tenant, at, at.Add(48*time.Hour))
		if err != nil {
			return err
		}
		release, err := beginMaintenanceWrite(db)
		if err != nil {
			return err
		}
		claim := bson.M{"_id": device.ID, "binding": device.Binding, "tenantId": device.Tenant, "username": device.Username}
		for k, v := range due {
			claim[k] = v
		}
		err = deliverPush(ctx, devices, claim, device, day, digest(games, at), send)
		release()
		if err != nil {
			log.Print("Pending push not confirmed")
		}
	}
	return cur.Err()
}

func deliverPush(ctx context.Context, devices *mongo.Collection, claim bson.M, d pushDevice, day, body string, send pushSender) error {
	lease := time.Now().Add(2 * time.Minute)
	res, err := devices.UpdateOne(ctx, claim, bson.M{"$set": bson.M{"lease": lease}})
	if err != nil || res.MatchedCount != 1 {
		return err
	}
	key := bson.M{"_id": d.ID, "binding": d.Binding, "lease": lease}
	if body != "" {
		switch send(ctx, d, day, body, "") {
		case pushRetry:
			return fmt.Errorf("unconfirmed push")
		case pushUnregistered:
			_, err = devices.DeleteOne(ctx, key)
			return err
		}
	}
	_, err = devices.UpdateOne(ctx, key, bson.M{"$set": bson.M{"sentDay": day}, "$unset": bson.M{"lease": ""}})
	return err
}
