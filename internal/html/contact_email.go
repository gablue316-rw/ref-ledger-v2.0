package main

import (
	"context"
	"encoding/json"
	"log"
	"mime"
	"net/http"
	"net/mail"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/resend/resend-go/v4"
)

const contactInbox = "refledger316@gmail.com"

func contactEmail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || contentType != "application/json" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "Expected a JSON contact message.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	var request struct {
		Email   string `json:"email"`
		Message string `json:"message"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid contact message.")
		return
	}
	replyTo := strings.TrimSpace(request.Email)
	address, err := mail.ParseAddress(replyTo)
	if len(replyTo) > 254 || err != nil || address.Address != replyTo {
		writeJSONError(w, http.StatusBadRequest, "Enter a valid reply email address.")
		return
	}
	message := strings.TrimSpace(request.Message)
	if message == "" || utf8.RuneCountInString(message) > 4000 {
		writeJSONError(w, http.StatusBadRequest, "Enter a message of 1 to 4,000 characters.")
		return
	}

	apiKey := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	from := strings.TrimSpace(os.Getenv("RESEND_CONTACT_EMAIL_FROM"))
	if from == "" {
		from = "Ref Ledger Contact <contact@ref-ledger.com>"
	}
	if _, err := mail.ParseAddress(from); apiKey == "" || err != nil {
		writeJSONError(w, http.StatusServiceUnavailable, "The contact form is temporarily unavailable.")
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	sent, err := resend.NewClient(apiKey).Emails.SendWithContext(ctx, &resend.SendEmailRequest{
		From:    from,
		To:      []string{contactInbox},
		ReplyTo: replyTo,
		Subject: "Ref Ledger contact form",
		Text:    message,
	})
	if err != nil || sent == nil || sent.Id == "" {
		log.Print("Contact email: Resend did not confirm submission")
		writeJSONError(w, http.StatusBadGateway, "Unable to confirm submission. Your message is still in the form.")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"message": "Your message was submitted. Thank you."})
}
