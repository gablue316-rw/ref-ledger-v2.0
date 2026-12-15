package metrics

import (
	"context"
	"errors"
	"strings"
	"testing"

	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestEnsureIndexes(t *testing.T) {
	if err := EnsureIndexes(context.Background(), nil); err == nil {
		t.Fatal("expected nil collection error")
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("unique bucket identity", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateSuccessResponse())
		if err := EnsureIndexes(context.Background(), mt.Coll); err != nil {
			mt.Fatal(err)
		}
		event := mt.GetStartedEvent()
		if event == nil || event.CommandName != "createIndexes" {
			mt.Fatalf("unexpected command: %v", event)
		}
		specs, err := event.Command.Lookup("indexes").Array().Values()
		if err != nil || len(specs) != 1 {
			mt.Fatalf("unexpected index specs: %v %v", specs, err)
		}
		spec := specs[0].Document()
		if !spec.Lookup("unique").Boolean() || spec.Lookup("name").StringValue() != "unique_metrics_bucket" {
			mt.Fatalf("unexpected index options: %s", spec)
		}
		keys, err := spec.Lookup("key").Document().Elements()
		want := []string{"tenantId", "bucketStart", "category", "collection"}
		if err != nil || len(keys) != len(want) {
			mt.Fatalf("unexpected key spec: %v %v", keys, err)
		}
		for i, key := range keys {
			if key.Key() != want[i] || key.Value().AsInt64() != 1 {
				mt.Fatalf("incorrect key at %d: %v", i, key)
			}
		}
	})
	mt.Run("database rejection is wrapped", func(mt *mtest.T) {
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 85, Message: "index conflict"}))
		err := EnsureIndexes(context.Background(), mt.Coll)
		var commandErr mongo.CommandError
		if err == nil || !strings.Contains(err.Error(), "create metrics index") || !errors.As(err, &commandErr) || commandErr.Code != 85 {
			mt.Fatalf("unexpected error: %v", err)
		}
	})
}
