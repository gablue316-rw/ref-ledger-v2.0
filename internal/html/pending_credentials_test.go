package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFirebaseCredentials(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	private := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	account := func(project, key string) string {
		raw, err := json.Marshal(map[string]string{"type": "service_account", "client_email": "test@example.org", "project_id": project, "private_key": key, "token_uri": "https://example.invalid/token"})
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	file := filepath.Join(t.TempDir(), "account.json")
	if err := os.WriteFile(file, []byte(account("local", private)), 0600); err != nil {
		t.Fatal(err)
	}
	hosted := account("hosted", private)
	for _, tc := range []struct{ name, inline, path, want, problem string }{
		{"inline", hosted, "", "hosted", ""},
		{"precedence", " \n" + hosted + "\n", file, "hosted", ""},
		{"file", "", file, "local", ""},
		{"blank", "  ", file, "local", ""},
		{"no fallback", "secret-marker", file, "", "FIREBASE_SERVICE_ACCOUNT_JSON"},
		{"bad key", account("hosted", "secret-marker"), file, "", "private_key"},
		{"missing project", account("", private), file, "", "project_id"},
		{"wrong kind", `{"type":"authorized_user","project_id":"secret-marker"}`, file, "", "service account"},
		{"missing file", "", file + "secret-marker", "", "GOOGLE_APPLICATION_CREDENTIALS"},
		{"neither", "", "", "", "FIREBASE_SERVICE_ACCOUNT_JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FIREBASE_SERVICE_ACCOUNT_JSON", tc.inline)
			t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", tc.path)
			cfg, project, err := firebaseCredentials()
			if tc.problem != "" {
				if err == nil || !strings.Contains(err.Error(), tc.problem) || strings.Contains(err.Error(), "secret-marker") || strings.Contains(err.Error(), "PRIVATE KEY") || cfg != nil || project != "" {
					t.Fatal("expected sanitized configuration failure")
				}
				return
			}
			if err != nil || project != tc.want || cfg.TokenURL != "https://oauth2.googleapis.com/token" || string(cfg.PrivateKey) != private {
				t.Fatal("incorrect credential selection or token endpoint")
			}
		})
	}
}
