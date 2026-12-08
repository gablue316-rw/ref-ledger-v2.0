package database

import (
	"context"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestSessionIdleTimeoutSettings(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	for _, tc := range []struct {
		name  string
		env   string
		docs  []bson.D
		want  time.Duration
		error bool
	}{
		{name: "missing collection or document", want: 15 * time.Minute},
		{name: "missing field", env: "25", docs: []bson.D{{}}, want: 25 * time.Minute},
		{name: "null field", env: " 20 ", docs: []bson.D{{{Key: "sessionIdleTimeoutMinutes", Value: nil}}}, want: 20 * time.Minute},
		{name: "blank environment", env: "  ", want: 15 * time.Minute},
		{name: "invalid environment", env: "0", error: true},
		{name: "invalid override", env: "20", docs: []bson.D{{{Key: "sessionIdleTimeoutMinutes", Value: -1}}}, error: true},
	} {
		mt.Run(tc.name, func(mt *mtest.T) {
			oldClient := Client
			Client = mt.Client
			defer func() { Client = oldClient }()
			mt.Setenv("MONGODB_NAME", mt.DB.Name())
			mt.Setenv("SESSION_IDLE_TIMEOUT_MINUTES", tc.env)
			mt.AddMockResponses(mtest.CreateCursorResponse(0, mt.DB.Name()+".systemSettings", mtest.FirstBatch, tc.docs...))
			got, err := SessionIdleTimeout(context.Background())
			if (err != nil) != tc.error || got != tc.want {
				mt.Fatalf("timeout = %s, error = %v, want %s, error expected: %t", got, err, tc.want, tc.error)
			}
		})
	}
}
