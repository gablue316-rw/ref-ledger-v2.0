package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log"
	"mime"
	"net/http"
	"net/mail"
	"os"
	"strconv"
	"strings"
	"time"

	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/model"

	"github.com/google/uuid"
	"github.com/resend/resend-go/v4"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/mongo"
)

const maxGameEmailRecipients = 50

const defaultGameEmailFrom = "Ref Ledger Games <games@ref-ledger.com>"

type authenticatedUsernameKey struct{}

func gameEmailSender(ctx context.Context, tenant string) (from, replyTo string, err error) {
	from = strings.TrimSpace(os.Getenv("RESEND_GAME_EMAIL_FROM"))
	if from == "" {
		from = defaultGameEmailFrom
	}
	if _, err := mail.ParseAddress(from); err != nil {
		return "", "", errors.New("invalid game email sender")
	}

	username, _ := ctx.Value(authenticatedUsernameKey{}).(string)
	if address, err := mail.ParseAddress(username); err == nil && address.Address == username {
		var user model.User
		err := auth0Users().FindOne(ctx, bson.M{
			"username": username, "tenantId": tenant, "emailVerified": true,
		}).Decode(&user)
		if err == nil {
			return from, username, nil
		}
		if !errors.Is(err, mongo.ErrNoDocuments) {
			return "", "", fmt.Errorf("check verified reply address: %w", err)
		}
	}

	replyTo = strings.TrimSpace(os.Getenv("RESEND_GAME_EMAIL_REPLY_TO"))
	if replyTo != "" {
		address, err := mail.ParseAddress(replyTo)
		if err != nil || address.Address != replyTo {
			return "", "", errors.New("invalid game email reply address")
		}
	}
	return from, replyTo, nil
}

type gameEmailRecipient struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Address  string `json:"-"`
	HasEmail bool   `json:"hasEmail"`
}

func gameEmailRecipientFor(id, name, email string) gameEmailRecipient {
	email = strings.TrimSpace(email)
	address, err := mail.ParseAddress(email)
	if err != nil || address.Address != email {
		email = ""
	}
	return gameEmailRecipient{ID: id, Name: name, Address: email, HasEmail: email != ""}
}

func gameEmailRecipients(ctx context.Context, tenant string, game model.GameDescriptor, kind, officialID string) ([]gameEmailRecipient, error) {
	db := database.Client.Database(database.GetMongoDbName())
	recipients := []gameEmailRecipient{}
	if kind == "assignor" {
		name := strings.TrimSpace(game.Assignor)
		if name == "" || strings.EqualFold(name, "Unassigned") {
			return recipients, nil
		}
		var association database.AssociationDoc
		err := db.Collection("associations").FindOne(ctx, bson.M{"tenantId": tenant, "id": game.Association}).Decode(&association)
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, err
		}
		for _, assignor := range association.AssignorContacts {
			if strings.EqualFold(strings.TrimSpace(assignor.Name), name) {
				email := ""
				if assignor.Email != nil {
					email = *assignor.Email
				}
				return append(recipients, gameEmailRecipientFor("assignor:"+strings.ToLower(name), name, email)), nil
			}
		}
		return append(recipients, gameEmailRecipientFor("assignor:"+strings.ToLower(name), name, "")), nil
	}

	seen := map[string]bool{}
	for _, official := range game.Officials {
		id := official.OfficialId
		if id == "" || seen[id] || (kind == "official" && id != officialID) {
			continue
		}
		number, err := strconv.ParseInt(id, 10, 64)
		if err != nil || number <= 0 {
			continue
		}
		seen[id] = true
		var contact database.OfficialDoc
		err = db.Collection("officials").FindOne(ctx, bson.M{
			"tenantId": tenant,
			"$or":      bson.A{bson.M{"id": number}, bson.M{"officialId": number}},
		}).Decode(&contact)
		if err != nil && !errors.Is(err, mongo.ErrNoDocuments) {
			return nil, err
		}
		name := strings.TrimSpace(contact.FirstName + " " + contact.LastName)
		if name == "" {
			name = official.Name
		}
		recipients = append(recipients, gameEmailRecipientFor(id, name, contact.Email))
	}
	return recipients, nil
}

func gameEmail(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		w.Header().Set("Allow", "GET, POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	var request struct {
		Recipients []string `json:"recipients"`
		Subject    string   `json:"subject"`
		Message    string   `json:"message"`
		RequestID  string   `json:"requestId"`
	}
	if r.Method == http.MethodPost {
		if site := r.Header.Get("Sec-Fetch-Site"); r.URL.Path == "/api/game-email" && site != "" && site != "same-origin" && site != "none" {
			writeJSONError(w, 403, "Cross-site email requests are forbidden.")
			return
		}
		mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if mediaType != "application/json" {
			writeJSONError(w, 415, "JSON is required.")
			return
		}
		if !mobileDecode(w, r, &request) {
			return
		}
		request.Subject = strings.TrimSpace(request.Subject)
		request.Message = strings.TrimSpace(request.Message)
		if len(request.Recipients) < 1 || len(request.Recipients) > maxGameEmailRecipients ||
			request.Subject == "" || len(request.Subject) > 200 || strings.ContainsAny(request.Subject, "\r\n") ||
			request.Message == "" || len(request.Message) > 10000 || uuid.Validate(request.RequestID) != nil {
			writeJSONError(w, 400, "Choose recipients and enter a subject and message within the allowed limits.")
			return
		}
	}
	q := r.URL.Query()
	kind, officialID := q.Get("kind"), q.Get("officialId")
	if kind != "officials" && kind != "assignor" && (kind != "official" || officialID == "") {
		writeJSONError(w, 400, "Choose an official, the officials group, or the assignor.")
		return
	}
	tenant, err := getTenantId(r)
	if err != nil || tenant == "" || tenant == "na" {
		writeJSONError(w, 401, "Sign in again.")
		return
	}
	gameID, err := strconv.ParseInt(q.Get("gameId"), 10, 64)
	if err != nil || gameID <= 0 || strings.TrimSpace(q.Get("association")) == "" {
		writeJSONError(w, 400, "Choose a valid game.")
		return
	}
	game, err := database.GetSingleGame(r.Context(), q.Get("gameId"), q.Get("association"), tenant)
	if errors.Is(err, mongo.ErrNoDocuments) {
		writeJSONError(w, 404, "Game not found.")
		return
	}
	if err != nil {
		writeJSONError(w, 500, "Unable to load the game.")
		return
	}
	recipients, err := gameEmailRecipients(r.Context(), tenant, game, kind, officialID)
	if err != nil {
		writeJSONError(w, 500, "Unable to load game contacts.")
		return
	}
	if r.Method == http.MethodGet {
		writeJSON(w, 200, recipients)
		return
	}

	selected := make(map[string]string, len(recipients))
	for _, recipient := range recipients {
		selected[recipient.ID] = recipient.Address
	}
	emails := make([]*resend.SendEmailRequest, 0, len(request.Recipients))
	seen := map[string]bool{}
	for _, id := range request.Recipients {
		address := selected[id]
		if address == "" {
			writeJSONError(w, 400, "A selected contact is no longer assigned or has no valid email. Reopen the email form.")
			return
		}
		key := strings.ToLower(address)
		if seen[key] {
			continue
		}
		seen[key] = true
		emails = append(emails, &resend.SendEmailRequest{
			To:      []string{address},
			Subject: request.Subject, Text: request.Message,
		})
	}
	apiKey := strings.TrimSpace(os.Getenv("RESEND_API_KEY"))
	if apiKey == "" {
		writeJSONError(w, 503, "Email sending is unavailable.")
		return
	}
	from, replyTo, err := gameEmailSender(r.Context(), tenant)
	if err != nil {
		log.Printf("Game email: unable to resolve sender or reply address")
		writeJSONError(w, 503, "Email sender configuration is unavailable.")
		return
	}
	for _, email := range emails {
		email.From = from
		email.ReplyTo = replyTo
	}
	key := sha256.Sum256([]byte(tenant + "\x00" + request.RequestID))
	sendCtx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	response, err := resend.NewClient(apiKey).Batch.SendWithOptions(sendCtx, emails, &resend.BatchSendEmailOptions{
		IdempotencyKey: fmt.Sprintf("game-email/%x", key), BatchValidation: resend.BatchValidationStrict,
	})
	if err != nil || response == nil || len(response.Data) != len(emails) {
		// Provider errors may include destination addresses or message content.
		log.Printf("Game email: Resend did not confirm the batch")
		writeJSONError(w, 502, "Unable to confirm email submission. Retry from this form.")
		return
	}
	writeJSON(w, 200, map[string]int{"accepted": len(response.Data)})
}
