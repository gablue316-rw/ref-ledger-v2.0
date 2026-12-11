package main

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/mobileauth"
	"ref-ledger-v2/internal/model"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
	jose "gopkg.in/go-jose/go-jose.v2"
	"gopkg.in/go-jose/go-jose.v2/jwt"
)

func TestMobileDashboardRejectsCookieOnly(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/mobile/dashboard?tenantId=other", nil)
	r.AddCookie(&http.Cookie{Name: "rl_session", Value: "website-session"})
	w := httptest.NewRecorder()
	MobileDashboard(w, r)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("cookie-only request: status %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing cache protection")
	}
}

func TestMobileDashboardAuthenticatedActivity(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "test-key", Algorithm: "RS256", Use: "sig"}}})
	}))
	defer server.Close()
	oldTransport := http.DefaultTransport
	http.DefaultTransport = server.Client().Transport
	defer func() { http.DefaultTransport = oldTransport }()
	mobileValidatorOnce, mobileValidator, mobileValidatorError = sync.Once{}, nil, nil
	defer func() { mobileValidatorOnce, mobileValidator, mobileValidatorError = sync.Once{}, nil, nil }()
	t.Setenv("MOBILE_OIDC_ISSUER", server.URL+"/")
	t.Setenv("MOBILE_API_AUDIENCE", "mobile-api")
	t.Setenv("MOBILE_OIDC_CLIENT_ID", "mobile-client")
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithHeader("kid", "test-key"))
	if err != nil {
		t.Fatal(err)
	}
	token, err := jwt.Signed(signer).Claims(map[string]interface{}{
		"iss": server.URL + "/", "sub": "linked-subject", "aud": "mobile-api", "azp": "mobile-client",
		"scope": "dashboard:read", "exp": time.Now().Add(time.Minute).Unix(),
	}).CompactSerialize()
	if err != nil {
		t.Fatal(err)
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("games uses linked account", func(mt *mtest.T) {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		defer func() { database.Client, database.Database = oldClient, oldDB }()
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, mt.DB.Name()+".users", mtest.FirstBatch, bson.D{
				{Key: "username", Value: "mobile-user"}, {Key: "tenantId", Value: "account-a"}, {Key: "role", Value: "user"},
			}),
			mtest.CreateSuccessResponse(bson.E{Key: "value", Value: bson.D{{Key: "_id", Value: 1}}}),
			mtest.CreateCursorResponse(0, mt.DB.Name()+".games", mtest.FirstBatch),
		)
		req := httptest.NewRequest(http.MethodGet, "/api/mobile/dashboard?tenantId=account-b", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(mobileSessionHeader, "secret-a")
		w := httptest.NewRecorder()
		MobileDashboard(w, req)
		if w.Code != http.StatusNotFound {
			mt.Fatalf("status=%d body=%s", w.Code, w.Body)
		}
		events := mt.GetAllStartedEvents()
		if len(events) != 3 || events[1].CommandName != "findAndModify" || events[2].CommandName != "find" {
			mt.Fatalf("unexpected commands: %+v", events)
		}
		activity := events[1].Command.Lookup("query").Document()
		gameFilter := events[2].Command.Lookup("filter").Document()
		if activity.Lookup("tenantId").StringValue() != "account-a" || activity.Lookup("username").StringValue() != "mobile-user" || activity.Lookup("mobileTokenHash").StringValue() != hashMobileSessionToken("secret-a") || activity.Lookup("subject").StringValue() != "linked-subject" || gameFilter.Lookup("tenantId").StringValue() != "account-a" {
			mt.Fatalf("wrong account: activity=%s games=%s", activity, gameFilter)
		}
		if len(w.Result().Cookies()) != 0 {
			mt.Fatal("mobile activity created a web session cookie")
		}
	})
	mt.Run("other mobile requests record activity", func(mt *mtest.T) {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		defer func() { database.Client, database.Database = oldClient, oldDB }()
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, mt.DB.Name()+".users", mtest.FirstBatch, bson.D{
				{Key: "username", Value: "mobile-user"}, {Key: "tenantId", Value: "account-a"}, {Key: "role", Value: "readonly"},
			}),
			mtest.CreateSuccessResponse(bson.E{Key: "value", Value: bson.D{{Key: "_id", Value: 1}}}),
		)
		req := httptest.NewRequest(http.MethodGet, "/api/mobile/game?tenantId=account-b", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set(mobileSessionHeader, "secret-a")
		w := httptest.NewRecorder()
		called := false
		mobileAccountHandler(func(w http.ResponseWriter, r *http.Request) {
			called = true
			tenant, err := getTenantId(r)
			if err != nil || tenant != "account-a" {
				mt.Fatalf("tenant=%q err=%v", tenant, err)
			}
		})(w, req)
		events := mt.GetAllStartedEvents()
		if !called || len(events) != 2 || events[1].CommandName != "findAndModify" {
			mt.Fatalf("called=%v commands=%+v", called, events)
		}
	})
	mt.Run("invalid token records no activity", func(mt *mtest.T) {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		defer func() { database.Client, database.Database = oldClient, oldDB }()
		req := httptest.NewRequest(http.MethodGet, "/api/mobile/dashboard", nil)
		req.Header.Set("Authorization", "******")
		w := httptest.NewRecorder()
		MobileDashboard(w, req)
		if w.Code != http.StatusUnauthorized || len(mt.GetAllStartedEvents()) != 0 {
			mt.Fatalf("status=%d commands=%+v", w.Code, mt.GetAllStartedEvents())
		}
	})
}
func TestMobileDashboardReadOnly(t *testing.T) {
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		r := httptest.NewRequest(method, "/api/mobile/dashboard", nil)
		w := httptest.NewRecorder()
		MobileDashboard(w, r)
		if w.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status %d", method, w.Code)
		}
	}
}

func TestMobileAccountActivity(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("linked account is found without recording activity", func(mt *mtest.T) {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		defer func() { database.Client, database.Database = oldClient, oldDB }()
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, mt.DB.Name()+".users", mtest.FirstBatch, bson.D{
				{Key: "username", Value: "user@example.test"}, {Key: "tenantId", Value: "account-a"}, {Key: "role", Value: "user"},
			}),
		)
		user, err := findMobileAccount(context.Background(), mobileauth.Identity{Issuer: "https://issuer.example/", Subject: "subject"})
		if err != nil || user.TenantID != "account-a" {
			mt.Fatalf("user=%+v err=%v", user, err)
		}
		events := mt.GetAllStartedEvents()
		if len(events) != 1 || events[0].CommandName != "find" {
			mt.Fatalf("unexpected commands: %+v", events)
		}
	})
	for _, tc := range []struct {
		name string
		docs []bson.D
		want error
	}{
		{"unlinked", nil, mongo.ErrNoDocuments},
		{"denied", []bson.D{{{Key: "username", Value: "user"}, {Key: "tenantId", Value: "account-a"}, {Key: "role", Value: "disabled"}}}, errAuth0AccountDenied},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			oldClient, oldDB := database.Client, database.Database
			database.Client, database.Database = mt.Client, mt.DB.Name()
			defer func() { database.Client, database.Database = oldClient, oldDB }()
			mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".users", mtest.FirstBatch, tc.docs...))
			_, err := findMobileAccount(context.Background(), mobileauth.Identity{Issuer: "https://issuer.example/", Subject: "subject"})
			if !errors.Is(err, tc.want) || len(mt.GetAllStartedEvents()) != 1 {
				mt.Fatalf("err=%v commands=%d", err, len(mt.GetAllStartedEvents()))
			}
		})
	}
}

func TestWebSessionStillUsesCookieAndExpiry(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("web sign-in", func(mt *mtest.T) {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		defer func() { database.Client, database.Database = oldClient, oldDB }()
		mt.Setenv("SESSION_IDLE_TIMEOUT_MINUTES", "20")
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".systemSettings", mtest.FirstBatch,
			bson.D{{Key: "sessionIdleTimeoutMinutes", Value: 30}}), mtest.CreateSuccessResponse())
		userID := primitive.NewObjectID()
		mt.AddMockResponses(
			mtest.CreateCursorResponse(0, mt.DB.Name()+".users", mtest.FirstBatch, bson.D{{Key: "_id", Value: userID}}),
			mtest.CreateSuccessResponse(),
		)
		w := httptest.NewRecorder()
		before := time.Now().Add(30 * time.Minute)
		err := createWebSession(w, httptest.NewRequest(http.MethodPost, "/login", nil), model.User{Username: "web-user", TenantID: "web-account", Role: "user"}, true)
		after := time.Now().Add(30 * time.Minute)
		if err != nil {
			mt.Fatal(err)
		}
		cookies := w.Result().Cookies()
		doc := mt.GetAllStartedEvents()[1].Command.Lookup("documents").Array().Index(0).Value().Document()
		expiry := doc.Lookup("expiresAt").Time()
		if len(cookies) != 1 || cookies[0].Name != "rl_session" || cookies[0].MaxAge != 0 || doc.Lookup("sessionId").StringValue() != cookies[0].Value ||
			doc.Lookup("client").StringValue() != "web" || doc.Lookup("tenantId").StringValue() != "web-account" || expiry.Before(before.Add(-time.Millisecond)) || expiry.After(after.Add(time.Millisecond)) {
			mt.Fatalf("unexpected web session: %s cookies=%v", doc, cookies)
		}
		command := mt.GetAllStartedEvents()[3].Command
		update := command.Lookup("updates").Array().Index(0).Value().Document()
		fields := update.Lookup("u").Array().Index(0).Value().Document().Lookup("$set").Document()
		signIn := fields.Lookup("lastSignInAt").Document().Lookup("$max").Array().Index(1).Value().Time()
		active := fields.Lookup("lastActiveAt").Document().Lookup("$max").Array().Index(1).Value().Time()
		if command.Lookup("update").StringValue() != "userActivity" ||
			update.Lookup("q").Document().Lookup("_id").ObjectID() != userID ||
			!signIn.Equal(doc.Lookup("createdAt").Time()) || !active.Equal(signIn) {
			mt.Fatalf("unexpected user activity update: %s", command)
		}
	})
}

func TestMobileSessions(t *testing.T) {
	identity := mobileauth.Identity{Issuer: "https://issuer.example/", Subject: "subject"}
	user := model.User{Username: "user@example.test", TenantID: "account-a", Role: "user"}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	use := func(mt *mtest.T) func() {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		return func() { database.Client, database.Database = oldClient, oldDB }
	}
	mt.Run("create stores hashed secret bound to user and tenant", func(mt *mtest.T) {
		defer use(mt)()
		mt.Setenv("SESSION_IDLE_TIMEOUT_MINUTES", "20")
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".systemSettings", mtest.FirstBatch),
			mtest.CreateSuccessResponse(), mtest.CreateSuccessResponse(bson.E{Key: "n", Value: 0}))
		res, err := createMobileSession(context.Background(), identity, user)
		if err != nil || res.SessionToken == "" || res.SessionID == "" || res.SessionToken == res.SessionID {
			mt.Fatalf("res=%+v err=%v", res, err)
		}
		doc := mt.GetAllStartedEvents()[1].Command.Lookup("documents").Array().Index(0).Value().Document()
		if doc.Lookup("sessionId").StringValue() != res.SessionID || doc.Lookup("tenantId").StringValue() != "account-a" ||
			doc.Lookup("username").StringValue() != user.Username || doc.Lookup("mobileTokenHash").StringValue() != hashMobileSessionToken(res.SessionToken) ||
			doc.Lookup("platform").StringValue() != "android" || doc.Lookup("expiresAt").Time().Sub(doc.Lookup("createdAt").Time()) != 20*time.Minute {
			mt.Fatalf("unexpected session: %s", doc)
		}
		if _, err := doc.LookupErr("sessionToken"); err == nil {
			mt.Fatal("secret stored in clear")
		}
	})
	mt.Run("active session is accepted and scoped", func(mt *mtest.T) {
		defer use(mt)()
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "value", Value: bson.D{{Key: "_id", Value: 1}}}))
		req := httptest.NewRequest(http.MethodGet, "/api/mobile/game", nil)
		req.Header.Set(mobileSessionHeader, "secret-a")
		if err := requireMobileSession(context.Background(), req, identity, user); err != nil {
			mt.Fatal(err)
		}
		command := mt.GetStartedEvent().Command
		q := command.Lookup("query").Document()
		if _, err := q.LookupErr("expiresAt", "$gt"); err != nil {
			mt.Fatalf("missing active deadline check: %s", q)
		}
		update := command.Lookup("update").Array()
		if _, err := update.Index(0).Value().Document().LookupErr("$set", "lastActivityAt", "$max"); err != nil {
			mt.Fatal("session activity must advance monotonically")
		}
		if _, err := update.Index(1).Value().Document().LookupErr("$set", "expiresAt", "$add"); err != nil {
			mt.Fatal("session activity must extend expiration")
		}
		if q.Lookup("tenantId").StringValue() != "account-a" || q.Lookup("subject").StringValue() != "subject" || q.Lookup("type").StringValue() != "mobile" {
			mt.Fatalf("unscoped query: %s", q)
		}
	})
	mt.Run("announcement polling does not extend the session", func(mt *mtest.T) {
		defer use(mt)()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".sessions", mtest.FirstBatch,
			bson.D{{Key: "_id", Value: 1}}))
		req := httptest.NewRequest(http.MethodGet, "/api/mobile/announcements/current", nil)
		req.Header.Set(mobileSessionHeader, "secret-a")
		if err := requireMobileSession(req.Context(), req, identity, user); err != nil {
			mt.Fatal(err)
		}
		events := mt.GetAllStartedEvents()
		if len(events) != 1 || events[0].CommandName != "find" {
			mt.Fatalf("expected a read-only session check, got %v", events)
		}
	})
	mt.Run("revoked or missing session is rejected", func(mt *mtest.T) {
		defer use(mt)()
		mt.AddMockResponses(mtest.CreateSuccessResponse(bson.E{Key: "value", Value: nil}))
		req := httptest.NewRequest(http.MethodGet, "/api/mobile/game", nil)
		req.Header.Set(mobileSessionHeader, "revoked")
		if err := requireMobileSession(context.Background(), req, identity, user); !errors.Is(err, errMobileSessionRequired) {
			mt.Fatalf("err=%v", err)
		}
		w := httptest.NewRecorder()
		writeMobileSessionError(w, errMobileSessionRequired)
		if w.Code != http.StatusUnauthorized || w.Header().Get("X-Ref-Ledger-Session") != "invalid" || !strings.Contains(w.Body.String(), "mobile_session_invalid") {
			mt.Fatalf("status=%d", w.Code)
		}
		noHeader := httptest.NewRequest(http.MethodGet, "/api/mobile/game", nil)
		before := len(mt.GetAllStartedEvents())
		if err := requireMobileSession(context.Background(), noHeader, identity, user); !errors.Is(err, errMobileSessionRequired) || len(mt.GetAllStartedEvents()) != before {
			mt.Fatalf("err=%v", err)
		}
	})
}

func TestWebSessionLookupsExcludeTypedRecords(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("web cookie lookups", func(mt *mtest.T) {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		defer func() { database.Client, database.Database = oldClient, oldDB }()

		const sessionID = "web-session"
		namespace := mt.DB.Name() + ".sessions"
		doc := bson.D{{Key: "sessionId", Value: sessionID}, {Key: "tenantId", Value: "account"}, {Key: "expiresAt", Value: time.Now().Add(time.Minute)}}
		for range 3 {
			mt.AddMockResponses(mtest.CreateCursorResponse(0, namespace, mtest.FirstBatch, doc))
		}
		req := httptest.NewRequest(http.MethodGet, "/api/example", nil)
		req.AddCookie(&http.Cookie{Name: "rl_session", Value: sessionID})
		if _, ok := authenticatedSession(req); !ok {
			mt.Fatal("existing web session was rejected")
		}
		if _, err := database.GetSession(req); err != nil {
			mt.Fatal(err)
		}
		collection := database.SessionsCollection{Coll: mt.DB.Collection("sessions")}
		if _, err := collection.GetTenantID(sessionID); err != nil {
			mt.Fatal(err)
		}
		for _, event := range mt.GetAllStartedEvents() {
			filter := event.Command.Lookup("filter").Document()
			if filter.Lookup("sessionId").StringValue() != sessionID || filter.Lookup("type").Document().Lookup("$exists").Boolean() {
				mt.Fatalf("unexpected web session filter: %s", filter)
			}
		}
	})
}

func TestLegacyMobileRollout(t *testing.T) {
	t.Setenv("REF_LEDGER_MOBILE_SESSION_MODE", "legacy")
	w := httptest.NewRecorder()
	MobileSession(w, httptest.NewRequest(http.MethodPost, "/api/mobile/session", nil))
	if w.Code != http.StatusNotFound {
		t.Fatalf("session endpoint status = %d, want 404", w.Code)
	}

	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("existing client retains access", func(mt *mtest.T) {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		defer func() { database.Client, database.Database = oldClient, oldDB }()
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		req := httptest.NewRequest(http.MethodGet, "/api/mobile/games", nil)
		if err := requireMobileSession(req.Context(), req, mobileauth.Identity{}, model.User{TenantID: "account", Username: "user"}); err != nil {
			mt.Fatal(err)
		}
		if event := mt.GetStartedEvent(); event == nil || event.CommandName != "update" {
			mt.Fatalf("expected legacy activity update, got %v", event)
		}
	})
}
