package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestVerificationConfiguration(t *testing.T) {
	t.Setenv("EMAIL_USERNAME", "sender@example.com")
	t.Setenv("EMAIL_APP_PASSWORD", "test-only")
	for _, tc := range []struct {
		origin string
		valid  bool
	}{
		{" https://example.com/ ", true}, {"http://localhost:8080", true}, {"http://127.0.0.1", true},
		{"", false}, {"http://example.com", false}, {"https://example.com/extra", false}, {"https://example.com?x=1", false},
	} {
		t.Run(tc.origin, func(t *testing.T) {
			t.Setenv("APP_PUBLIC_URL", tc.origin)
			if err := VerificationConfigured(); (err == nil) != tc.valid {
				t.Fatalf("valid=%t, got %v", tc.valid, err)
			}
		})
	}
	t.Setenv("APP_PUBLIC_URL", "https://example.com")
	t.Setenv("EMAIL_APP_PASSWORD", " ")
	if err := VerificationConfigured(); err == nil || !strings.Contains(err.Error(), "credentials") {
		t.Fatalf("got %v, want missing credentials error", err)
	}
}

func TestAccountRequestsRejectInvalidInput(t *testing.T) {
	for _, tc := range []struct {
		name, method, body string
		handler            http.HandlerFunc
		status             int
		allow              string
	}{
		{"confirm requires POST", "GET", "", ConfirmEmailHandler, 405, "POST"},
		{"confirm malformed JSON", "POST", "{", ConfirmEmailHandler, 400, ""},
		{"confirm malformed token", "POST", `{"token":"` + strings.Repeat("z", 64) + `"}`, ConfirmEmailHandler, 400, ""},
		{"resend requires POST", "GET", "", ResendVerificationHandler, 405, "POST"},
		{"resend malformed JSON", "POST", "{", ResendVerificationHandler, 400, ""},
		{"forgot malformed JSON", "POST", "{", ForgotPasswordHandler, 400, ""},
		{"reset missing token", "POST", `{"password":"example password"}`, ResetPasswordHandler, 400, ""},
		{"reset short password", "POST", `{"token":"sample","password":"short"}`, ResetPasswordHandler, 400, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := httptest.NewRecorder()
			tc.handler(res, httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body)))
			if res.Code != tc.status || res.Header().Get("Allow") != tc.allow {
				t.Fatalf("status=%d allow=%q response=%q", res.Code, res.Header().Get("Allow"), res.Body.String())
			}
		})
	}
}

func TestForgotPasswordEmptyEmailUsesGenericResponse(t *testing.T) {
	res := httptest.NewRecorder()
	ForgotPasswordHandler(res, httptest.NewRequest("POST", "/", strings.NewReader(`{"email":""}`)))
	var body map[string]string
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil || res.Code != 200 || !strings.HasPrefix(body["message"], "If an account exists") {
		t.Fatalf("status=%d body=%q err=%v", res.Code, res.Body.String(), err)
	}
}
