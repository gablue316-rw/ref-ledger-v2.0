package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/model"
)

func TestPendingWindow(t *testing.T) {
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []time.Time{time.Date(2026, 3, 7, 19, 30, 0, 0, loc), time.Date(2026, 10, 31, 19, 30, 0, 0, loc)} {
		at := morning(day)
		if at.Hour() != 7 || at.AddDate(0, 0, 1).Hour() != 7 || at.AddDate(0, 0, 1).Sub(at) == 24*time.Hour {
			t.Fatal(at)
		}
		games := []model.GameDoc{{GameDateTime: at.Add(-time.Second), Site: "outside"}, {GameDateTime: at, Site: "first"}, {GameDateTime: at.Add(48*time.Hour - time.Second), Site: "last"}, {GameDateTime: at.Add(48 * time.Hour), Site: "outside"}}
		text := digest(games, at)
		if strings.Contains(text, "outside") || !strings.Contains(text, "first") || !strings.Contains(text, "last") || digest(nil, at) != "" {
			t.Fatal(text)
		}
	}
}

func pendingRequest(method, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/settings/notifications", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	ctx := context.WithValue(r.Context(), authenticatedTenantContextKey{}, "tenant1")
	ctx = context.WithValue(ctx, authenticatedUsernameKey{}, "ref@example.org")
	w := httptest.NewRecorder()
	notificationSettings(w, r.WithContext(ctx))
	return w
}
func TestRejectPendingInput(t *testing.T) {
	for _, s := range []string{`{"enabled":true,"method":"sms"}`, `{"method":"email"}`, `{"enabled":true,"method":"both","tenantId":"other"}`, `{}{}`} {
		if w := pendingRequest("POST", s); w.Code != 400 {
			t.Fatal(s, w.Code)
		}
	}
}

func TestPendingMongo(t *testing.T) {
	uri := os.Getenv("PENDING_TEST_MONGODB_URI")
	if uri == "" {
		t.Skip("set PENDING_TEST_MONGODB_URI for isolated test")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := mongo.Connect(ctx, options.Client().ApplyURI(uri))
	if err != nil {
		t.Fatal(err)
	}
	defer client.Disconnect(context.Background())
	old := database.Client
	database.Client = client
	defer func() { database.Client = old }()
	t.Setenv("MONGODB_NAME", "pending_test_"+uuid.NewString())
	db := client.Database(database.GetMongoDbName())
	defer db.Drop(context.Background())
	users := db.Collection("users")
	_, err = users.InsertMany(ctx, []any{bson.M{"tenantId": "tenant1", "username": "ref@example.org", "role": "user", "emailVerified": true}, bson.M{"tenantId": "tenant1", "username": "other@example.org", "role": "user"}})
	if err != nil {
		t.Fatal(err)
	}
	if w := pendingRequest("GET", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal(w.Body)
	}
	if w := pendingRequest("POST", `{"enabled":true,"method":"both"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	if w := pendingRequest("GET", ""); !strings.Contains(w.Body.String(), `"method":"both"`) {
		t.Fatal(w.Body)
	}
	loc, _ := time.LoadLocation("America/New_York")
	at := morning(time.Now().In(loc)).AddDate(0, 0, 1)
	for _, item := range [][3]string{{"tenant1", "Pending", "Gym"}, {"tenant1", "Paid", "Paid"}, {"tenant2", "Pending", "Other"}} {
		_, err = db.Collection("games").InsertOne(ctx, bson.M{"tenantId": item[0], "status": item[1], "site": item[2], "gameDateTime": at})
		if err != nil {
			t.Fatal(err)
		}
	}
	binding := uuid.NewString()
	register := func(token string) {
		r := httptest.NewRequest("POST", "/api/mobile/settings/device", strings.NewReader(`{"token":"`+token+`","binding":"`+binding+`"}`))
		rc := context.WithValue(ctx, mobileAccountContextKey{}, "tenant1")
		rc = context.WithValue(rc, authenticatedUsernameKey{}, "ref@example.org")
		w := httptest.NewRecorder()
		pendingDevice(w, r.WithContext(rc))
		if w.Code != 204 {
			t.Fatal(w.Body)
		}
	}
	register("initial-test-registration")
	register("rotated-test-registration")
	devices := db.Collection("pendingDevices")
	if n, err := devices.CountDocuments(ctx, bson.M{}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	pushCalls := 0
	push := func(_ context.Context, d pushDevice, day, body, event string) pushResult {
		pushCalls++
		if d.Token != "rotated-test-registration" || d.Binding != binding || !strings.Contains(body, "Gym") || strings.Contains(body, "Other") || strings.Contains(body, "Paid") {
			t.Error(body)
		}
		return pushAccepted
	}
	for range 2 {
		if err := pushPass(ctx, db, at, push); err != nil {
			t.Fatal(err)
		}
	}
	if pushCalls != 1 {
		t.Fatal(pushCalls)
	}
	calls := 0
	send := func(_ context.Context, to, body, key string) bool {
		calls++
		if to != "ref@example.org" || !strings.Contains(body, "Gym") || strings.Contains(body, "Paid") || strings.Contains(body, "Other") || key == "" {
			t.Error(to, body)
		}
		return true
	}
	for _, when := range []time.Time{at, at, at.AddDate(0, 0, 1)} {
		if err := mailPass(ctx, db, when, send); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatal(calls)
	}
	// A late game bypasses daily suppression and has independent retries.
	t.Setenv("REF_LEDGER_PENDING_EMAIL", "true")
	t.Setenv("REF_LEDGER_PENDING_FCM", "true")
	now := at.Add(8 * time.Hour)
	game := model.GameDoc{GameId: 42, Association: "A", TenantId: "tenant1", AlertAt: now, Status: "Pending", Site: "Arena", GameDateTime: at.Add(30 * time.Hour)}
	if _, err = db.Collection("games").InsertOne(ctx, game); err != nil {
		t.Fatal(err)
	}
	for i, want := range []string{"Gym", "Arena"} {
		start := at.AddDate(0, 0, i)
		rows, err := pendingGames(ctx, db, "tenant1", start, start.Add(48*time.Hour))
		if err != nil || len(rows) != 1 || rows[0].Site != want {
			t.Fatal(rows, err)
		}
	}
	enqueue := func(moved bool) {
		if err := database.QueueGameAlerts(ctx, db, game, moved); err != nil {
			t.Fatal(err)
		}
	}
	enqueue(false)
	var keys, events []string
	alertMail := func(_ context.Context, to, body, key string) bool {
		if to != "ref@example.org" || !strings.Contains(body, "added") || !strings.Contains(body, "Arena") || strings.Contains(body, "Gym") {
			t.Error(to, body)
		}
		keys = append(keys, key)
		return len(keys) > 1
	}
	alertPush := func(_ context.Context, d pushDevice, day, body, event string) pushResult {
		if event == "" || d.Binding != binding || !strings.Contains(body, "Arena") || strings.Contains(body, "Gym") {
			t.Error(d.Binding, body)
		}
		if len(events) == 1 && !strings.Contains(body, "rescheduled") {
			t.Error(body)
		}
		events = append(events, event)
		return pushAccepted
	}
	scan := func() {
		for _, channel := range []string{"email", "android"} {
			if err := gameAlertPass(ctx, db, now, channel, alertMail, alertPush); err != nil {
				t.Fatal(err)
			}
		}
	}
	scan()
	scan()
	if len(keys) != 1 || len(events) != 1 {
		t.Fatal(keys, events)
	}
	now = now.Add(3 * time.Minute)
	scan()
	if len(keys) != 2 || keys[0] != keys[1] || len(events) != 1 {
		t.Fatal(keys, events)
	}
	if pendingRequest("POST", `{"enabled":true,"method":"android"}`).Code != 200 {
		t.Fatal("android only")
	}
	enqueue(true)
	scan()
	if len(events) != 2 || events[0] == events[1] || len(keys) != 2 {
		t.Fatal(events, keys)
	}
	enqueue(true)
	if w := pendingRequest("POST", `{"enabled":false,"method":"android"}`); w.Code != 200 {
		t.Fatal(w.Body)
	}
	scan()
	enqueue(false)
	if n, err := db.Collection(database.GameAlerts).CountDocuments(ctx, bson.M{}); err != nil || n != 0 || len(events) != 2 || len(keys) != 2 {
		t.Fatal(n, err, events, keys)
	}
	if _, err := devices.UpdateMany(ctx, bson.M{}, bson.M{"$unset": bson.M{"sentDay": ""}}); err != nil {
		t.Fatal(err)
	}
	if err := pushPass(ctx, db, at, push); err != nil || pushCalls != 1 {
		t.Fatal(err, pushCalls)
	}
	if pendingRequest("POST", `{"enabled":true,"method":"android"}`).Code != 200 {
		t.Fatal("enable Android")
	}
	if _, err := db.Collection("games").UpdateOne(ctx, bson.M{"site": "Gym"}, bson.M{"$set": bson.M{"site": "New field"}}); err != nil {
		t.Fatal(err)
	}
	if err := pushPass(ctx, db, at, func(_ context.Context, d pushDevice, day, body, event string) pushResult {
		if !strings.Contains(body, "New field") {
			t.Error(body)
		}
		return pushUnregistered
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := devices.CountDocuments(ctx, bson.M{}); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	_, err = users.UpdateMany(ctx, bson.M{}, bson.M{"$set": bson.M{"role": "readonly"}})
	if err != nil {
		t.Fatal(err)
	}
	if w := pendingRequest("POST", `{"enabled":true,"method":"email"}`); w.Code != 403 {
		t.Fatal(w.Code)
	}
}

type mockPushTransport func(*http.Request) (*http.Response, error)

func (f mockPushTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestFCMTransport(t *testing.T) {
	for _, tc := range []struct {
		code int
		body string
		want pushResult
	}{
		{200, `{"name":"projects/demo/messages/test"}`, pushAccepted},
		{404, `{"error":{"details":[{"errorCode":"UNREGISTERED"}]}}`, pushUnregistered},
		{503, `{}`, pushRetry}, {401, `{}`, pushRetry},
	} {
		for _, event := range []string{"", "new-game-id"} {
			client := &http.Client{Transport: mockPushTransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://fcm.googleapis.com/v1/projects/demo/messages:send" || r.Method != "POST" {
					t.Error(r.URL)
				}
				var payload struct {
					Message struct {
						Token        string
						Data         map[string]string
						Notification any
						Android      map[string]any
					}
				}
				if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
					t.Fatal(err)
				}
				m := payload.Message
				_, collapse := m.Android["collapse_key"]
				if m.Data["event"] != event || collapse != (event == "") {
					t.Error("incorrect event or collapse key", m.Android, event)
				}
				if m.Token != "test" || m.Data["binding"] != "phone" || m.Data["day"] != "2026-12-15" || len(m.Data["body"]) > 3100 || m.Notification != nil {
					t.Error("bad envelope")
				}
				return &http.Response{StatusCode: tc.code, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			if got := fcmSender(client, "demo")(context.Background(), pushDevice{Token: "test", Binding: "phone"}, "2026-12-15", strings.Repeat("Gym", 2000), event); got != tc.want {
				t.Error(got)
			}
		}
	}
}
