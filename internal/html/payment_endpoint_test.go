package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/model"

	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo/integration/mtest"
)

func TestMobilePaymentEndpointValidation(t *testing.T) {
	cases := []struct{ name, method, query, body, want string }{
		{"invalid year", "GET", "?taxYear=abc", "", "Tax Year"},
		{"invalid date", "GET", "?date=2026-02-30", "", "valid date"},
		{"empty game ID", "GET", "?gameIdFilter=41,,43", "", "empty values"},
		{"descending range", "GET", "?gameIdFilter=43-41", "", "ascending order"},
		{"invalid amount", "GET", "?amount=dollars", "", "valid dollar amount"},
		{"negative amount", "GET", "?amount=-1", "", "cannot be negative"},
		{"invalid create JSON", "POST", "", "{", "invalid JSON"},
		{"invalid update tax year", "PUT", "", "{}", "Tax Year"},
		{"missing payment ID", "DELETE", "", "", "paymentId is required"},
		{"missing association", "DELETE", "?paymentId=one", "", "association is required"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			MobilePayments(res, expenseTestRequest(tc.method, "/api/mobile/payments"+tc.query, tc.body))
			if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), tc.want) {
				t.Fatalf("status %d response %q, want 400 containing %q", res.Code, res.Body.String(), tc.want)
			}
			if got := res.Header().Get("Cache-Control"); got != "no-store" {
				t.Errorf("Cache-Control = %q", got)
			}
		})
	}
}

func TestMobilePaymentEndpointRegistrySuccess(t *testing.T) {
	mt := mtest.New(t, mtest.NewOptions().ClientType(mtest.Mock))
	mt.Run("authenticated context determines tenant", func(mt *mtest.T) {
		oldClient, oldDB := database.Client, database.Database
		database.Client, database.Database = mt.Client, mt.DB.Name()
		defer func() { database.Client, database.Database = oldClient, oldDB }()
		mt.AddMockResponses(mtest.CreateCursorResponse(0, database.Database+".payments", mtest.FirstBatch,
			bson.D{{Key: "paymentId", Value: "one"}, {Key: "paymentAmt", Value: int64(124550)}, {Key: "association", Value: "GOLLC"}, {Key: "taxYear", Value: 2026}}))
		res := httptest.NewRecorder()
		req := expenseTestRequest("GET", "/api/mobile/payments?tenantId=other&association=GOLLC&date=2026-12-11&taxYear=2026&amount=1245.50&gameIdFilter=42,41-43", "")
		MobilePayments(res, req)
		if res.Code != http.StatusOK {
			mt.Fatalf("status %d: %s", res.Code, res.Body.String())
		}
		var rows []model.PaymentDescriptor
		if err := json.Unmarshal(res.Body.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].PaymentAmt != "1245.50" {
			mt.Fatalf("rows=%+v err=%v", rows, err)
		}
		stages, err := mt.GetStartedEvent().Command.Lookup("pipeline").Array().Values()
		if err != nil || len(stages) == 0 {
			mt.Fatalf("no aggregation stages: %v", err)
		}
		filter := stages[0].Document().Lookup("$match").Document()
		if filter.Lookup("tenantId").StringValue() != "account-a" || filter.Lookup("paymentDate").StringValue() != "12/11/2026" || filter.Lookup("paymentAmt").Int64() != 124550 {
			mt.Fatalf("unexpected query: %s", filter)
		}
		ids, err := filter.Lookup("gameIds").Document().Lookup("$in").Array().Values()
		if err != nil || len(ids) != 3 || ids[0].Int64() != 42 || ids[1].Int64() != 41 || ids[2].Int64() != 43 {
			mt.Fatalf("unexpected game IDs: %v (%v)", ids, err)
		}
	})
}
