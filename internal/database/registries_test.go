package database

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"ref-ledger-v2/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestPaymentRegistryFiltersAndResponse(t *testing.T) {
	if _, err := GetPaymentRegistry(model.PaymentRegistryFilter{TaxYear: "999"}); err == nil {
		t.Fatal("accepted a three-digit tax year")
	}
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("tenant-scoped aggregation", func(mt *mtest.T) {
		oldClient, oldDB := Client, Database
		Client, Database = mt.Client, mt.DB.Name()
		defer func() { Client, Database = oldClient, oldDB }()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, Database+".payments", mtest.FirstBatch,
			bson.D{{Key: "paymentId", Value: "receipt-1"}, {Key: "paymentAmt", Value: int64(124550)}, {Key: "paymentDate", Value: "12/11/2026"}, {Key: "taxYear", Value: 2026}},
			bson.D{{Key: "paymentId", Value: "legacy"}, {Key: "paymentAmt", Value: int64(100)}}))
		rows, err := GetPaymentRegistry(model.PaymentRegistryFilter{TenantId: "tenant-a", PaymentId: "receipt-1", Association: "GOLLC", Date: "12/11/2026", Amount: 124550, TaxYear: " 2026 ", GameIds: []int64{41, 42}})
		if err != nil || len(rows) != 2 {
			mt.Fatalf("rows=%+v err=%v", rows, err)
		}
		if rows[0].PaymentAmt != "1245.50" || rows[0].TaxYear != "2026" || rows[1].TaxYear != "" {
			mt.Fatalf("unexpected payment formatting: %+v", rows)
		}
		event := mt.GetStartedEvent()
		if event == nil || event.CommandName != "aggregate" {
			mt.Fatalf("expected aggregate, got %v", event)
		}
		stages, err := event.Command.Lookup("pipeline").Array().Values()
		if err != nil || len(stages) != 4 {
			mt.Fatalf("unexpected pipeline: %s", event.Command)
		}
		var filter bson.M
		if err = bson.Unmarshal(stages[0].Document().Lookup("$match").Document(), &filter); err != nil {
			mt.Fatal(err)
		}
		want := bson.M{"tenantId": "tenant-a", "paymentId": "receipt-1", "association": "GOLLC", "paymentDate": "12/11/2026", "paymentAmt": int64(124550), "taxYear": int32(2026), "gameIds": bson.M{"$in": bson.A{int64(41), int64(42)}}}
		if !reflect.DeepEqual(filter, want) {
			mt.Fatalf("match = %#v, want %#v", filter, want)
		}
		sort := stages[2].Document().Lookup("$sort").Document()
		if sort.Lookup("sortDate").Int32() != 1 || sort.Lookup("paymentId").Int32() != 1 {
			mt.Fatalf("unexpected sort: %s", sort)
		}
	})
}

func TestExpenseRegistryFiltersAndNewestFirst(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("filters and conversion", func(mt *mtest.T) {
		oldClient, oldDB := Client, Database
		Client, Database = mt.Client, mt.DB.Name()
		defer func() { Client, Database = oldClient, oldDB }()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, Database+".expenses", mtest.FirstBatch,
			bson.D{{Key: "expenseId", Value: "older"}, {Key: "date", Value: "2/01/2026"}, {Key: "type", Value: "Mileage"}, {Key: "mileage", Value: int64(3800)}},
			bson.D{{Key: "expenseId", Value: "newer"}, {Key: "date", Value: "12/01/2026"}, {Key: "type", Value: "Equipment"}, {Key: "amount", Value: int64(725)}}))
		rows, err := GetExpenseRegistry(model.ExpenseRegistryFilter{TenantId: "tenant-a", Association: "GOLLC", TaxYear: "2026"})
		if err != nil || len(rows) != 2 {
			mt.Fatalf("rows=%+v err=%v", rows, err)
		}
		if rows[0].ExpenseId != "newer" || rows[0].Amount != "7.25" || rows[1].ExpenseId != "older" || rows[1].Mileage != "38" {
			mt.Fatalf("unexpected expense order or units: %+v", rows)
		}
		query := mt.GetStartedEvent().Command.Lookup("filter").Document()
		for key, want := range map[string]string{"tenantId": "tenant-a", "association": "GOLLC", "taxYear": "2026"} {
			if got := query.Lookup(key).StringValue(); got != want {
				mt.Errorf("%s = %q, want %q", key, got, want)
			}
		}
	})
	mt.Run("find failure is returned", func(mt *mtest.T) {
		oldClient, oldDB := Client, Database
		Client, Database = mt.Client, mt.DB.Name()
		defer func() { Client, Database = oldClient, oldDB }()
		mt.AddMockResponses(mtest.CreateCommandErrorResponse(mtest.CommandError{Code: 13, Message: "denied"}))
		_, err := GetExpenseRegistry(model.ExpenseRegistryFilter{TenantId: "tenant-a"})
		var commandErr mongo.CommandError
		if err == nil || !strings.Contains(err.Error(), "failed to find expenses") || !errors.As(err, &commandErr) || commandErr.Code != 13 {
			mt.Fatalf("unexpected error: %v", err)
		}
	})
}
