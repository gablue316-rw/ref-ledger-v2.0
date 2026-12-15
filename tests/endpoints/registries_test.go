package integration_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"
)

// Use only the explicitly configured development origin and authenticated account.
// These requests are read-only and tolerate accounts with no recorded payments.
func TestLivePaymentRegistry(t *testing.T) {
	if os.Getenv("REF_LEDGER_RUN_ENDPOINT_TESTS") != "1" {
		t.Skip("set REF_LEDGER_RUN_ENDPOINT_TESTS=1 to run live endpoint checks")
	}
	cfg := endpointConfig{BaseURL: os.Getenv("REF_LEDGER_TEST_BASE_URL"), Session: os.Getenv("REF_LEDGER_TEST_SESSION"), AuthMode: os.Getenv("REF_LEDGER_TEST_AUTH_MODE"), Username: os.Getenv("REF_LEDGER_TEST_USERNAME"), Password: os.Getenv("REF_LEDGER_TEST_PASSWORD")}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	client, err := endpointClient(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	base, err := url.Parse(cfg.BaseURL)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, query string
		status      int
	}{
		{"registry", "", http.StatusOK},
		{"invalid tax year", "taxYear=invalid", http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := base.ResolveReference(&url.URL{Path: "/api/payment-registry", RawQuery: tc.query})
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
			if err != nil {
				t.Fatal(err)
			}
			res, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer res.Body.Close()
			if res.StatusCode != tc.status {
				t.Fatalf("HTTP %d, want %d (live check requires an account with registry access)", res.StatusCode, tc.status)
			}
			if res.StatusCode == http.StatusOK {
				var rows []json.RawMessage
				if err := json.NewDecoder(io.LimitReader(res.Body, 16<<20)).Decode(&rows); err != nil || rows == nil {
					t.Fatalf("expected a JSON array: %v", err)
				}
			}
		})
	}
}
