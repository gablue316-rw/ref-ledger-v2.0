package main

import (
	"archive/zip"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httputil"
	"net/mail"
	"net/url"
	"os/signal"

	"crypto/rand"
	"encoding/hex"
	"unicode/utf8"

	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/crypto/bcrypt"

	"regexp"
	"unicode"

	"ref-ledger-v2/internal/api"
	"ref-ledger-v2/internal/database"
	"ref-ledger-v2/internal/handlers"
	"ref-ledger-v2/internal/metrics"
	"ref-ledger-v2/internal/model"
	"ref-ledger-v2/internal/reports"
	"ref-ledger-v2/internal/utils"

	"encoding/json"

	"github.com/google/uuid"
	"go.mongodb.org/mongo-driver/bson"
	"go.mongodb.org/mongo-driver/bson/primitive"
	"go.mongodb.org/mongo-driver/mongo"
	"go.mongodb.org/mongo-driver/mongo/options"
)

/* Check environment_variables.txt for the environment variables that must be set for Ref Ledger to run properly. */

var Client *mongo.Client

const MaxNotesLength = 150

type Game struct {
	Version     string                  `json:"version"`
	Association string                  `json:"association"`
	GameId      int                     `json:"gameId"`
	Date        string                  `json:"date"`
	Time        string                  `json:"time"`
	Site        string                  `json:"site"`
	Field       string                  `json:"field"`
	Sport       string                  `json:"sport"`
	Level       string                  `json:"level"`
	Home        string                  `json:"home"`
	Visitor     string                  `json:"visitor"`
	NumOfGames  int                     `json:"numOfGames"`
	GameFee     float64                 `json:"gameFee"`
	TravelPay   float64                 `json:"travelPay"`
	AssignorFee float64                 `json:"assignorFee"`
	Status      string                  `json:"status"`
	Assignor    string                  `json:"assignor"`
	Officials   []model.GameOfficialDoc `json:"officials"`
	TaxYear     string                  `json:"taxYear"`
	Notes       string                  `json:"notes"`
}

type Expense struct {
	Date        string  `json:"date"`
	ExpenseType string  `json:"expenseType"`
	Amount      float64 `json:"amount"`
	Mileage     float64 `json:"mileage"`
	Description string  `json:"description"`
	Association string  `json:"association"`
	GameID      int     `json:"gameId"`
}

type Payment struct {
	Version         string      `json:"version"`
	PaymentDate     string      `json:"date"`
	PaymentId       string      `json:"paymentid"`
	PaymentAmt      json.Number `json:"amount"`
	DeductionAmount json.Number `json:"deductionAmount"`
	DeductionType   string      `json:"deductionType"`
	Association     string      `json:"association"`
	GameID          []int64     `json:"gameids"`
	TaxYear         int         `json:"taxYear"`
}

type GameStatusTarget struct {
	Version     string `json:"version"`
	GameId      int64  `json:"gameId"`
	Association string `json:"association"`
}

type GameStatusUpdate struct {
	Games  []GameStatusTarget `json:"games"`
	Status string             `json:"status"`
}

var ac database.AssociationCollection
var sc database.SiteCollection
var gc database.GameCollection
var oc database.OfficialCollection
var ec database.ExpensesCollection
var se database.SessionsCollection
var uc database.UsersCollection
var lc database.LevelsCollection
var spc database.SportsCollection

var AuditLog *log.Logger = nil

type authenticatedTenantContextKey struct{}

func getTenantId(r *http.Request) (string, error) {
	if account, ok := r.Context().Value(mobileAccountContextKey{}).(string); ok && account != "" {
		return account, nil
	}
	if tenantID, ok := r.Context().Value(authenticatedTenantContextKey{}).(string); ok && tenantID != "" {
		return tenantID, nil
	}

	cookie, err := r.Cookie("rl_session")
	if err != nil {
		return "", fmt.Errorf("retrieving session cookie: %w", err)
	}

	sessionID := strings.TrimSpace(cookie.Value)
	if sessionID == "" {
		return "", fmt.Errorf("session ID is empty")
	}

	tenantID, err := se.GetTenantID(sessionID)
	if err != nil {
		return "", fmt.Errorf("retrieving tenant ID from session: %w", err)
	}

	if strings.TrimSpace(tenantID) == "" || tenantID == "na" {
		return "", fmt.Errorf("invalid tenant ID in session")
	}

	return tenantID, nil
}

func PodInfoHandler(w http.ResponseWriter, r *http.Request) {
	podName := os.Getenv("POD_NAME")
	if podName == "" {
		podName = "local-dev"
	}

	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"podName":"%s"}`, podName)
}

func LogRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		podName := os.Getenv("POD_NAME")
		if podName == "" {
			podName = "local-dev"
		}

		logPrint := fmt.Sprintf("Pod=%s Method=%s Path=%s RemoteAddr=%s", podName, r.Method, r.URL.Path, r.RemoteAddr)
		log.Println(logPrint)
		fmt.Println(logPrint)

		next.ServeHTTP(w, r)
	})
}

// Catalog reads remain available to authenticated users of other pages.
// The enclosing route must use authRequired.
func catalogReadOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			w.Header().Set("Allow", "GET")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		next(w, r)
	}
}

func readOnlyForbidden(next http.HandlerFunc) http.HandlerFunc {

	return func(w http.ResponseWriter, r *http.Request) {

		session, err := database.GetSession(r)
		if err != nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if session.Role == "readonly" {
			http.Error(w, "Permission denied", http.StatusForbidden)
			return
		}

		next(w, r)
	}
}

func GameDocToGameDescr(g Game) model.GameDescriptor {
	t, err := time.Parse("2006-01-02", g.Date)
	if err != nil {
		log.Println("Error parsing date:", err)
	}
	formattedDate := t.Format("1/2/2006")

	t, err = time.Parse("15:04", g.Time)
	if err != nil {
		log.Println("Error parsing time:", err)
	}
	formattedTime := t.Format("3:04 PM")

	var officials []model.GameOfficialDoc
	if g.Officials != nil {
		officials = make([]model.GameOfficialDoc, len(g.Officials))
		copy(officials, g.Officials)
	}

	return model.GameDescriptor{
		Version:     g.Version,
		Association: g.Association,
		GameId:      strconv.Itoa(g.GameId),
		Date:        formattedDate,
		Time:        formattedTime,
		Site:        g.Site,
		Field:       g.Field,
		Sport:       g.Sport,
		Level:       g.Level,
		Home:        g.Home,
		Visitor:     g.Visitor,
		NumOfGames:  strconv.Itoa(g.NumOfGames),
		GameFee:     strconv.FormatFloat(g.GameFee, 'f', 2, 64),
		TravelPay:   strconv.FormatFloat(g.TravelPay, 'f', 2, 64),
		AssignorFee: strconv.FormatFloat(g.AssignorFee, 'f', 2, 64),
		Status:      g.Status,
		Assignor:    g.Assignor,
		Officials:   officials,
		TaxYear:     g.TaxYear,
		Notes:       g.Notes,
	}
}

func PaymentDocToPaymentDescr(p Payment) model.PaymentDescriptor {
	t, err := time.Parse("2006-01-02", p.PaymentDate)
	if err != nil {
		fmt.Println("Invalid payment date:", err)
		return model.PaymentDescriptor{}
	}

	taxYear := p.TaxYear
	if taxYear == 0 {
		taxYear = t.Year()
	}

	gameIds := make([]string, 0, len(p.GameID))
	for _, id := range p.GameID {
		gameIds = append(gameIds, strconv.FormatInt(int64(id), 10))
	}

	return model.PaymentDescriptor{
		Version:         p.Version,
		PaymentDate:     t.Format("1/2/2006"),
		PaymentId:       p.PaymentId,
		PaymentAmt:      p.PaymentAmt.String(),
		DeductionAmount: p.DeductionAmount.String(),
		DeductionType:   p.DeductionType,
		Association:     p.Association,
		TaxYear:         strconv.Itoa(taxYear),
		GameIds:         strings.Join(gameIds, ";"),
	}
}

type UserSessionResponse struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Name     string `json:"name"`
}

func getCurrentSession(w http.ResponseWriter, r *http.Request) {

	LogVisitor(r)

	fmt.Println("getCurrentSession")

	session, err := database.GetSession(r)

	if err != nil {
		http.Error(w, "Session not found", http.StatusUnauthorized)
		return
	}

	name, err := uc.GetName(session.TenantID, session.Username)

	if err != nil {
		http.Error(w, "User  not found", http.StatusUnauthorized)
		return
	}

	response := UserSessionResponse{
		Username: session.Username,
		Role:     session.Role,
		Name:     name,
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)

}

type AboutInfo struct {
	Application string `json:"application"`
	Release     string `json:"release"`
}

func AboutHandler(w http.ResponseWriter, r *http.Request) {
	release := os.Getenv("APP_RELEASE")

	if release == "" {
		release = "development"
	}

	info := AboutInfo{
		Application: "Ref Ledger",
		Release:     release,
	}

	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(info); err != nil {
		http.Error(
			w,
			"Unable to create about response",
			http.StatusInternalServerError,
		)
	}
}

func SettingsPage(w http.ResponseWriter, r *http.Request) {
	fmt.Println("SettingsPage called:", r.URL.Path)
	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	http.ServeFile(
		w,
		r,
		"./internal/html/settings.html",
	)
}

func GetEnvironmentHandler(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	environmentInfo := database.GetEnvironment()

	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(environmentInfo); err != nil {
		http.Error(
			w,
			"Unable to return environment information",
			http.StatusInternalServerError,
		)
	}
}

func GetAssignorsHandler(w http.ResponseWriter, r *http.Request) {
	LogVisitor(r)

	tId, err := getTenantId(r)

	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	association := strings.TrimSpace(r.URL.Query().Get("association"))

	assignors, err := ac.GetAssignorNames(tId, association)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(assignors)
}

func GetSitesDirectoryHandler(
	w http.ResponseWriter,
	r *http.Request,
) {
	w.Header().Set("Cache-Control", "no-store")
	LogVisitor(r)

	tId, err := getTenantId(r)

	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}
	siteName := strings.TrimSpace(r.URL.Query().Get("siteName"))

	sites, err := sc.GetSitesDirectory(tId, siteName)
	if err != nil {
		fmt.Println("GetSitesDirectory error:", err)
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(sites); err != nil {
		fmt.Println("Failed to encode sites:", err)
		http.Error(w, "Unable to encode sites", http.StatusInternalServerError)
	}
}

func siteMapQuery(street, city, state, zip, legacyAddress string) string {
	street = strings.TrimSpace(street)
	if street == "" {
		return strings.TrimSpace(legacyAddress)
	}
	parts := []string{street}
	for _, part := range []string{city, state, zip} {
		if part = strings.TrimSpace(part); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", ")
}

func GetAssociationsDirectoryHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	LogVisitor(r)

	tId, err := getTenantId(r)

	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}
	associations, err := ac.GetAssociationsDirectory(tId)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(associations)
}

func GetOfficialsDirectoryHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	LogVisitor(r)

	tId, err := getTenantId(r)

	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}
	firstName := strings.TrimSpace(r.URL.Query().Get("firstname"))
	lastName := strings.TrimSpace(r.URL.Query().Get("lastname"))

	officials, err := oc.GetOfficialsDirectory(firstName, lastName, tId)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	type officialDirectoryEntry struct {
		database.Official
		HasEmail bool
	}
	var directory []officialDirectoryEntry
	if officials != nil {
		directory = make([]officialDirectoryEntry, 0, len(officials))
	}
	for _, official := range officials {
		directory = append(directory, officialDirectoryEntry{
			Official: official,
			HasEmail: validGameEmailAddress(official.Email) != "",
		})
	}
	json.NewEncoder(w).Encode(directory)
}

func GetAssociationsHandler(w http.ResponseWriter, r *http.Request) {

	LogVisitor(r)

	tId, err := getTenantId(r)

	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	associations, err := ac.GetAssociationIds(tId)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(associations)
}

func GetLevelsHandler(w http.ResponseWriter, r *http.Request) {
	LogVisitor(r)

	tId, err := getTenantId(r)

	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("Request path:", r.URL.Path)
	fmt.Println("TenantId:", tId)

	for _, c := range r.Cookies() {
		fmt.Println("Cookie:", c.Name, c.Value)
	}

	/*
		/api/levels returns every level.
		/api/levels?active=true returns only active levels.
	*/
	activeOnly := r.URL.Query().Get("active") == "true"

	levels, err := lc.GetLevels(tId, activeOnly, strings.TrimSpace(r.URL.Query().Get("sport")))
	if err != nil {
		http.Error(
			w,
			err.Error(),
			http.StatusInternalServerError,
		)
		return
	}

	fmt.Println(
		"Number of levels returned",
		len(levels),
		"for tenantId",
		tId,
		"activeOnly",
		activeOnly,
	)

	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(levels); err != nil {
		fmt.Println("Unable to encode levels:", err)
	}
}

func GetSportsHandler(w http.ResponseWriter, r *http.Request) {
	LogVisitor(r)

	tId, err := getTenantId(r)

	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("Request path:", r.URL.Path)
	fmt.Println("TenantId:", tId)

	for _, c := range r.Cookies() {
		fmt.Println("Cookie:", c.Name, c.Value)
	}

	/*
		/api/sports returns every sports.
		/api/sports?active=true returns only active sports.
	*/
	activeOnly := r.URL.Query().Get("active") == "true"

	sports, err := spc.GetSports(activeOnly)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	fmt.Println(
		"Number of sports returned",
		len(sports),
		"for tenantId",
		tId,
		"activeOnly",
		activeOnly,
	)

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sports)
}

func GetSitesHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)

	fmt.Println("Request path:", r.URL.Path)
	fmt.Println("TenantId:", tId)

	for _, c := range r.Cookies() {
		fmt.Println("Cookie:", c.Name, c.Value)
	}

	sites, err := sc.GetSiteNames(tId)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(sites)
}

func ImportOfficialsPageHandler(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	http.ServeFile(
		w,
		r,
		"./internal/html/importOfficials.html",
	)
}

func ImportAssociationsPageHandler(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	http.ServeFile(
		w,
		r,
		"./internal/html/importAssociations.html",
	)
}

func ImportSitesPageHandler(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	http.ServeFile(
		w,
		r,
		"./internal/html/importSites.html",
	)
}

func ImportGamesPageHandler(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	http.ServeFile(
		w,
		r,
		"./internal/html/importGames.html",
	)
}

func DownloadOfficialsTemplateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Tell the browser this response is a CSV file download.
	w.Header().Set(
		"Content-Type",
		"text/csv; charset=utf-8",
	)

	w.Header().Set(
		"Content-Disposition",
		`attachment; filename="officials-import-template.csv"`,
	)

	// Prevent the browser from caching an old template.
	w.Header().Set(
		"Cache-Control",
		"no-store",
	)

	csvWriter := csv.NewWriter(w)

	// Flush writes any buffered CSV data to the HTTP response.
	defer csvWriter.Flush()

	headers := []string{
		"firstName",
		"lastName",
		"phone",
		"email",
		"address",
		"associations",
	}

	if err := csvWriter.Write(headers); err != nil {
		log.Printf(
			"DownloadOfficialsTemplateHandler: unable to write CSV headers: %v",
			err,
		)

		return
	}

	exampleRow := []string{
		"John",
		"Smith",
		"404-555-1212",
		"john.smith@example.com",
		"123 Main Street, Suite 200",
		"MSO,GOLLC",
	}

	if err := csvWriter.Write(exampleRow); err != nil {
		log.Printf(
			"DownloadOfficialsTemplateHandler: unable to write example row: %v",
			err,
		)

		return
	}
}

func DownloadAssociationsTemplateHandler(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Tell the browser this response is a CSV file download.
	w.Header().Set(
		"Content-Type",
		"text/csv; charset=utf-8",
	)

	w.Header().Set(
		"Content-Disposition",
		`attachment; filename="associations-import-template.csv"`,
	)

	// Prevent the browser from caching an old template.
	w.Header().Set(
		"Cache-Control",
		"no-store",
	)

	csvWriter := csv.NewWriter(w)

	// Flush writes any buffered CSV data to the HTTP response.
	defer csvWriter.Flush()

	headers := []string{
		"associationId",
		"associationName",
		"contactName",
		"contactNumber",
		"contactEmail",
		"assignorContacts",
	}

	if err := csvWriter.Write(headers); err != nil {
		log.Printf(
			"DownloadAssociationsTemplateHandler: unable to write CSV headers: %v",
			err,
		)

		return
	}

	/*
		Optional example row.

		This also demonstrates how encoding/csv automatically handles
		an address containing a comma by surrounding the field with quotes.

		Remove this section if you want the downloaded template to contain
		only the header row.
	*/
	exampleRow := []string{
		"MCBOA",
		"Multi County Basketball Officials Association",
		"John Smith",
		"404-555-1212",
		"john.smith@example.com",
		"John Smith, Jane Doe",
	}

	if err := csvWriter.Write(exampleRow); err != nil {
		log.Printf(
			"DownloadAssociationsTemplateHandler: unable to write example row: %v",
			err,
		)

		return
	}
}

func DownloadGamesTemplateHandler(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Tell the browser this response is a CSV file download.
	w.Header().Set(
		"Content-Type",
		"text/csv; charset=utf-8",
	)

	w.Header().Set(
		"Content-Disposition",
		`attachment; filename="games-import-template.csv"`,
	)

	// Prevent the browser from caching an old template.
	w.Header().Set(
		"Cache-Control",
		"no-store",
	)

	csvWriter := csv.NewWriter(w)

	// Flush writes any buffered CSV data to the HTTP response.
	defer csvWriter.Flush()

	headers := []string{
		"gameId",
		"date",
		"taxyear",
		"time",
		"sport",
		"site",
		"field",
		"numOfGames",
		"level",
		"gameFee",
		"travelPay",
		"assignorFee",
		"association",
		"status",
		"official1",
		"official2",
		"official3",
		"official4",
		"official5",
		"official6",
		"official7",
		"official8",
		"official9",
		"official10",
		"assignor",
		"home",
		"visitor",
		"notes",
	}

	if err := csvWriter.Write(headers); err != nil {
		log.Printf(
			"DownloadGamesTemplateHandler: unable to write CSV headers: %v",
			err,
		)

		return
	}

	/*
		Optional example row.

		This also demonstrates how encoding/csv automatically handles
		an address containing a comma by surrounding the field with quotes.

		Remove this section if you want the downloaded template to contain
		only the header row.
	*/

	exampleRow := []string{
		"777",
		"10/1/2026",
		"2026",
		"7:00 PM",
		"Softball",
		"Mill Creek High School",
		"Softball Field",
		"1",
		"Varsity",
		"$50.00",
		"$25.00",
		"$10.00",
		"MSO",
		"Pending",
		"John Doe",
		"Jane Smith",
		"Bob Johnson",
		"",
		"",
		"",
		"",
		"",
		"",
		"",
		"Charlie Davis",
		"Mill Creek",
		"Buford",
		"Game Suspended due to Rain",
	}

	if err := csvWriter.Write(exampleRow); err != nil {
		log.Printf(
			"DownloadGamesTemplateHandler: unable to write example row: %v",
			err,
		)

		return
	}

}

func DownloadSitesTemplateHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Tell the browser this response is a CSV file download.
	w.Header().Set(
		"Content-Type",
		"text/csv; charset=utf-8",
	)

	w.Header().Set(
		"Content-Disposition",
		`attachment; filename="sites-import-template.csv"`,
	)

	// Prevent the browser from caching an old template.
	w.Header().Set(
		"Cache-Control",
		"no-store",
	)

	csvWriter := csv.NewWriter(w)

	// Flush writes any buffered CSV data to the HTTP response.
	defer csvWriter.Flush()

	headers := []string{
		"sitename",
		"street",
		"city",
		"state",
		"zip",
		"contactname",
		"contactnumber",
		"contactemail",
	}

	if err := csvWriter.Write(headers); err != nil {
		log.Printf(
			"DownloadSitesTemplateHandler: unable to write CSV headers: %v",
			err,
		)

		return
	}

	/*
		Optional example row.

		This also demonstrates how encoding/csv automatically handles
		an address containing a comma by surrounding the field with quotes.

		Remove this section if you want the downloaded template to contain
		only the header row.
	*/
	exampleRow := []string{
		"Al Bishop Softball Complex",
		"123 Example St, Suite 200",
		"Atlanta",
		"GA",
		"00501-6789",
		"John Smith",
		"404-555-1212",
		"john.smith@example.com",
	}

	if err := csvWriter.Write(exampleRow); err != nil {
		log.Printf(
			"DownloadSitesTemplateHandler: unable to write example row: %v",
			err,
		)

		return
	}
}

const oneMB = 1048576
const fiveMB = 5 * oneMB
const maxCSVSize = fiveMB
const maxCSVRows = 1000
const previewExpiration = 15 * time.Minute

type GameImportData struct {
	GameId      int64                   `json:"gameId"`
	Date        string                  `json:"date"`
	TaxYear     string                  `json:"taxYear"`
	Time        string                  `json:"time"`
	Sport       string                  `json:"sport"`
	Site        string                  `json:"site"`
	Field       string                  `json:"field"`
	NumOfGames  int64                   `json:"numOfGames"`
	Level       string                  `json:"level"`
	Home        string                  `json:"home"`
	Visitor     string                  `json:"visitor"`
	GameFee     string                  `json:"gameFee"`
	TravelPay   string                  `json:"travelPay"`
	AssignorFee string                  `json:"assignorFee"`
	Association string                  `json:"association"`
	Status      string                  `json:"status"`
	Officials   []model.GameOfficialDoc `json:"officials"`
	Assignor    string                  `json:"assignor"`
	Notes       string                  `json:"notes"`
}

type GamePreviewRow struct {
	RowNumber int            `json:"rowNumber"`
	Valid     bool           `json:"valid"`
	Data      GameImportData `json:"data"`
	Errors    []string       `json:"errors"`
}

type GamesImportPreview struct {
	Token     string
	TenantID  string
	Rows      []GamePreviewRow
	CreatedAt time.Time
	ExpiresAt time.Time
}

type GamesPreviewResponse struct {
	PreviewToken string           `json:"previewToken"`
	TotalRows    int              `json:"totalRows"`
	ValidRows    int              `json:"validRows"`
	InvalidRows  int              `json:"invalidRows"`
	Rows         []GamePreviewRow `json:"rows"`
}

type GamesCommitRowResult struct {
	RowNumber int    `json:"rowNumber"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

type GamesCommitResponse struct {
	Added   int                    `json:"added"`
	Skipped int                    `json:"skipped"`
	Failed  int                    `json:"failed"`
	Message string                 `json:"message"`
	Rows    []GamesCommitRowResult `json:"rows,omitempty"`
}

type OfficialImportData struct {
	Associations   string               `json:"associations" bson:"associations"`
	AssociationIDs []primitive.ObjectID `json:"-" bson:"associationIds"`
	FirstName      string               `json:"firstName" bson:"firstName"`
	LastName       string               `json:"lastName" bson:"lastName"`
	Phone          string               `json:"phone" bson:"phone"`
	Email          string               `json:"email" bson:"email"`
	Address        string               `json:"address" bson:"address"`
}

type OfficialPreviewRow struct {
	RowNumber int                `json:"rowNumber"`
	Valid     bool               `json:"valid"`
	Data      OfficialImportData `json:"data"`
	Errors    []string           `json:"errors"`
}

type OfficialsImportPreview struct {
	Token     string
	TenantID  string
	Rows      []OfficialPreviewRow
	CreatedAt time.Time
	ExpiresAt time.Time
}

type OfficialsPreviewResponse struct {
	PreviewToken string               `json:"previewToken"`
	TotalRows    int                  `json:"totalRows"`
	ValidRows    int                  `json:"validRows"`
	InvalidRows  int                  `json:"invalidRows"`
	Rows         []OfficialPreviewRow `json:"rows"`
}

type OfficialsCommitRowResult struct {
	RowNumber int    `json:"rowNumber"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

type OfficialsCommitResponse struct {
	Added   int                        `json:"added"`
	Skipped int                        `json:"skipped"`
	Failed  int                        `json:"failed"`
	Message string                     `json:"message"`
	Rows    []OfficialsCommitRowResult `json:"rows,omitempty"`
}

type AssociationImportData struct {
	AssociationId    string                     `json:"associationId" bson:"associationId"`
	AssociationName  string                     `json:"associationName" bson:"associationName"`
	ContactName      string                     `json:"contactName" bson:"contactName"`
	ContactNumber    string                     `json:"contactNumber" bson:"contactNumber"`
	ContactEmail     string                     `json:"contactEmail" bson:"contactEmail"`
	AssignorContacts []database.AssignorContact `json:"assignorContacts" bson:"assignorContacts,omitempty"`
}

type AssociationPreviewRow struct {
	RowNumber int                   `json:"rowNumber"`
	Valid     bool                  `json:"valid"`
	Data      AssociationImportData `json:"data"`
	Errors    []string              `json:"errors"`
}

type AssociationsImportPreview struct {
	Token     string
	TenantID  string
	Rows      []AssociationPreviewRow
	CreatedAt time.Time
	ExpiresAt time.Time
}

type AssociationsPreviewResponse struct {
	PreviewToken string                  `json:"previewToken"`
	TotalRows    int                     `json:"totalRows"`
	ValidRows    int                     `json:"validRows"`
	InvalidRows  int                     `json:"invalidRows"`
	Rows         []AssociationPreviewRow `json:"rows"`
}

type AssociationsCommitRowResult struct {
	RowNumber int    `json:"rowNumber"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

type AssociationsCommitResponse struct {
	Added   int                           `json:"added"`
	Skipped int                           `json:"skipped"`
	Failed  int                           `json:"failed"`
	Message string                        `json:"message"`
	Rows    []AssociationsCommitRowResult `json:"rows,omitempty"`
}

type SiteImportData struct {
	SiteId        string `json:"siteId" bson:"siteId"`
	SiteName      string `json:"siteName" bson:"siteName"`
	Address       string `json:"address" bson:"address"`
	Street        string `json:"street" bson:"street"`
	City          string `json:"city" bson:"city"`
	State         string `json:"state" bson:"state"`
	Zip           string `json:"zip" bson:"zip"`
	ContactName   string `json:"contactName" bson:"contactName"`
	ContactNumber string `json:"contactNumber" bson:"contactNumber"`
	ContactEmail  string `json:"contactEmail" bson:"contactEmail"`
}

type SitePreviewRow struct {
	RowNumber int            `json:"rowNumber"`
	Valid     bool           `json:"valid"`
	Data      SiteImportData `json:"data"`
	Errors    []string       `json:"errors"`
}

type SitesImportPreview struct {
	Token     string
	TenantID  string
	Rows      []SitePreviewRow
	CreatedAt time.Time
	ExpiresAt time.Time
}

type SitesPreviewResponse struct {
	PreviewToken string           `json:"previewToken"`
	TotalRows    int              `json:"totalRows"`
	ValidRows    int              `json:"validRows"`
	InvalidRows  int              `json:"invalidRows"`
	Rows         []SitePreviewRow `json:"rows"`
}

type SitesCommitRowResult struct {
	RowNumber int    `json:"rowNumber"`
	Status    string `json:"status"`
	Message   string `json:"message"`
}

type SitesCommitResponse struct {
	Added   int                    `json:"added"`
	Skipped int                    `json:"skipped"`
	Failed  int                    `json:"failed"`
	Message string                 `json:"message"`
	Rows    []SitesCommitRowResult `json:"rows,omitempty"`
}

/* This temporary in-memory store is sufficient while Ref Ledger is running as one pod. Important:
If Kubernetes runs multiple Ref Ledger pods, the preview request and commit request might reach different pods.
In that case, store previews in MongoDB instead of memory. */

var officialsPreviewStore = struct {
	sync.RWMutex
	items map[string]OfficialsImportPreview
}{
	items: make(map[string]OfficialsImportPreview),
}

var associationsPreviewStore = struct {
	sync.RWMutex
	items map[string]AssociationsImportPreview
}{
	items: make(map[string]AssociationsImportPreview),
}

var sitesPreviewStore = struct {
	sync.RWMutex
	items map[string]SitesImportPreview
}{
	items: make(map[string]SitesImportPreview),
}

var gamesPreviewStore = struct {
	sync.RWMutex
	items map[string]GamesImportPreview
}{
	items: make(map[string]GamesImportPreview),
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		log.Printf("writeJSON: unable to encode response: %v", err)
	}
}

func writeJSONError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func validateCSVFile(fileHeader *multipart.FileHeader) error {

	if fileHeader == nil {
		return errors.New("CSV file information is missing")
	}

	if fileHeader.Size <= 0 {
		return errors.New("the selected CSV file is empty")
	}

	if fileHeader.Size > maxCSVSize {
		return errors.New("the selected CSV file exceeds the 5 MB limit")
	}

	fileName := strings.ToLower(strings.TrimSpace(fileHeader.Filename))

	if !strings.HasSuffix(fileName, ".csv") {
		return errors.New("the selected file must have a .csv extension")
	}

	return nil
}

func normalizeHeaderName(value string) string {

	value = strings.TrimSpace(value)

	/* Remove the UTF-8 byte order mark that Excel may add to the first column heading. */

	value = strings.TrimPrefix(value, "\uFEFF")
	value = strings.ToLower(value)
	value = strings.ReplaceAll(value, "_", "")
	value = strings.ReplaceAll(value, " ", "")

	return value
}

func validateAssociationsCSVHeader(header []string) error {

	expected := []string{
		"associationId",
		"associationName",
		"contactName",
		"contactNumber",
		"contactEmail",
		"assignorContacts",
	}

	if len(header) != len(expected) {
		return fmt.Errorf("invalid CSV header: expected %d columns but found %d",
			len(expected),
			len(header))
	}

	for i := range header {
		actualName := normalizeHeaderName(header[i])
		expectedName := normalizeHeaderName(expected[i])
		if actualName != expectedName {
			return fmt.Errorf(
				"invalid CSV header in column %d: expected %q but found %q",
				i+1,
				expectedName,
				actualName,
			)
		}
	}

	return nil
}

func validateSitesCSVHeader(header []string) error {
	expected := [][]string{{
		"sitename",
		"contactname",
		"contactnumber",
		"contactemail",
	}, {
		"sitename",
		"address",
		"contactname",
		"contactnumber",
		"contactemail",
	}, {
		"sitename",
		"street",
		"city",
		"state",
		"zip",
		"contactname",
		"contactnumber",
		"contactemail",
	}}

	var expectedHeader []string
	for _, candidate := range expected {
		if len(header) == len(candidate) {
			expectedHeader = candidate
			break
		}
	}
	if expectedHeader == nil {
		return fmt.Errorf("invalid CSV header: expected 4, 5, or 8 columns but found %d", len(header))
	}

	for i := range header {
		actualName := normalizeHeaderName(header[i])
		expectedName := normalizeHeaderName(expectedHeader[i])
		if actualName != expectedName {
			return fmt.Errorf(
				"invalid CSV header in column %d: expected %q but found %q",
				i+1,
				expectedName,
				actualName,
			)
		}
	}

	return nil

}

func validateGamesCSVHeader(header []string) error {
	expected := []string{
		"gameid",
		"date",
		"taxyear",
		"time",
		"sport",
		"site",
		"field",
		"numofgames",
		"level",
		"gamefee",
		"travelpay",
		"assignorfee",
		"association",
		"status",
		"official1",
		"official2",
		"official3",
		"official4",
		"official5",
		"official6",
		"official7",
		"official8",
		"official9",
		"official10",
		"assignor",
		"home",
		"visitor",
		"notes",
	}
	legacy := append([]string(nil), expected[:12]...)
	legacy = append(legacy, "deductions")
	legacy = append(legacy, expected[12:]...)
	matches := func(columns []string) bool {
		if len(header) != len(columns) {
			return false
		}
		for i, name := range columns {
			if normalizeHeaderName(header[i]) != name {
				return false
			}
		}
		return true
	}
	if !matches(expected) && !matches(legacy) {
		return fmt.Errorf("invalid CSV header: use the current game format without deductions or the supported legacy format with deductions")
	}
	return nil
}

func validateOfficialsCSVHeader(header []string) error {

	expected := []string{
		"firstname",
		"lastname",
		"phone",
		"email",
		"address",
	}

	if len(header) == len(expected)+1 {
		expected = append(expected, "associations")
	}
	if len(header) != len(expected) {
		return fmt.Errorf("invalid CSV header: expected %d columns but found %d",
			len(expected),
			len(header))
	}

	for i := range header {
		actualName := normalizeHeaderName(header[i])
		if actualName != expected[i] {
			return fmt.Errorf(
				"invalid CSV header in column %d: expected %q but found %q",
				i+1,
				expected[i],
				strings.TrimSpace(header[i]),
			)
		}
	}

	return nil
}

func csvColumn(record []string, index int) string {

	if index < 0 || index >= len(record) {
		return ""
	}

	return strings.TrimSpace(record[index])

}

func isBlankCSVRecord(record []string) bool {

	for _, value := range record {
		if strings.TrimSpace(value) != "" {
			return false
		}
	}

	return true
}

func normalizeAssociationId(associationId string) string {
	return strings.ToLower(strings.TrimSpace(associationId))
}

func normalizeOfficialName(firstName string, lastName string) string {

	return strings.ToLower(strings.TrimSpace(firstName)) + "|" + strings.ToLower(strings.TrimSpace(lastName))
}

func normalizeGameCSVRecord(record []string) []string {
	if len(record) == 29 {
		return append(append([]string(nil), record[:12]...), record[13:]...)
	}
	return record
}

func buildGamePreviewRow(
	rowNumber int,
	record []string,
	tId string,
	seenDateTimes map[string]bool,
) GamePreviewRow {

	record = normalizeGameCSVRecord(record)
	const expectedColumns = 28
	const firstOfficialColumn = 14
	const maxOfficialColumns = 10
	const assignorColumn = 24
	const homeColumn = 25
	const visitorColumn = 26
	const notesColumn = 27

	var dateValid bool
	var timeValid bool

	row := GamePreviewRow{
		RowNumber: rowNumber,
		Valid:     false,
		Errors:    make([]string, 0),
	}

	gameId, _ := strconv.ParseInt(
		csvColumn(record, 0),
		10,
		64,
	)

	numOfGames, _ := strconv.ParseInt(
		csvColumn(record, 7),
		10,
		64,
	)

	row.Data = GameImportData{
		GameId:      gameId,
		Date:        csvColumn(record, 1),
		TaxYear:     csvColumn(record, 2),
		Time:        csvColumn(record, 3),
		Sport:       csvColumn(record, 4),
		Site:        csvColumn(record, 5),
		Field:       csvColumn(record, 6),
		NumOfGames:  numOfGames,
		Level:       csvColumn(record, 8),
		GameFee:     csvColumn(record, 9),
		TravelPay:   csvColumn(record, 10),
		AssignorFee: csvColumn(record, 11),
		Association: csvColumn(record, 12),
		Status:      csvColumn(record, 13),
		Officials:   make([]model.GameOfficialDoc, 0),
		Assignor:    csvColumn(record, assignorColumn),
		Home:        csvColumn(record, homeColumn),
		Visitor:     csvColumn(record, visitorColumn),
		Notes:       csvColumn(record, notesColumn),
	}

	sportSupported, err := uc.IsSportSupported(tId, row.Data.Sport)
	if err != nil {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Failed to check if sport %q is supported%v",
				row.Data.Sport,
				err,
			),
		)
	}

	if !sportSupported {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Sport %q is not supported",
				row.Data.Sport,
			),
		)
	}

	if len(record) != expectedColumns {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Expected %d columns but found %d",
				expectedColumns,
				len(record),
			),
		)
		return row
	}

	row.Data.Date = strings.TrimSpace(row.Data.Date)
	row.Data.TaxYear = strings.TrimSpace(row.Data.TaxYear)

	var gameDate time.Time
	dateValid = false
	timeValid = false

	if database.ValidStatus(row.Data.Status) == false {
		row.Errors = append(row.Errors, fmt.Sprintf("Invalid game status: %q", row.Data.Status))
	}

	if row.Data.Date == "" {
		row.Errors = append(row.Errors, "Game date is required")
	} else {
		var err error
		gameDate, err = time.Parse("1/2/2006", row.Data.Date)
		if err != nil {
			row.Errors = append(
				row.Errors,
				"Invalid game date; expected a valid date in M/D/YYYY format",
			)
		} else {
			dateValid = true
		}
	}

	// Default a blank tax year only when the game date is valid.
	if row.Data.TaxYear == "" && dateValid {
		row.Data.TaxYear = strconv.Itoa(gameDate.Year())
	}

	// A supplied or derived tax year must contain exactly four digits
	// and be between utils.MinTaxYear and utils.MaxTaxYear.
	if row.Data.TaxYear != "" {
		taxYear, err := strconv.Atoi(row.Data.TaxYear)

		digitsOnly := len(row.Data.TaxYear) == 4
		for _, char := range row.Data.TaxYear {
			if char < '0' || char > '9' {
				digitsOnly = false
				break
			}
		}

		if !digitsOnly || err != nil || taxYear < utils.MinTaxYear || taxYear > utils.MaxTaxYear {
			row.Errors = append(
				row.Errors,
				fmt.Sprintf(
					"Invalid tax year; expected a four-digit year between %d and %d",
					utils.MinTaxYear,
					utils.MaxTaxYear,
				),
			)
		}
	}

	var dollarAmountPattern = regexp.MustCompile(`^\$?[0-9]+(\.[0-9]{1,2})?$`)
	var timePattern = regexp.MustCompile(`^(1[0-2]|[1-9]):[0-5][0-9] (AM|PM)$`)

	if !dollarAmountPattern.MatchString(row.Data.GameFee) {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Invalid Game Fee: %q",
				row.Data.GameFee,
			),
		)
	}
	if !dollarAmountPattern.MatchString(row.Data.TravelPay) {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Invalid Travel Pay: %q",
				row.Data.TravelPay,
			),
		)
	}
	if !dollarAmountPattern.MatchString(row.Data.AssignorFee) {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Invalid Assignor Fee: %q",
				row.Data.AssignorFee,
			),
		)
	}

	if !timePattern.MatchString(row.Data.Time) {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Invalid Time: %q; use h:mm AM or h:mm PM",
				row.Data.Time,
			),
		)
	} else {
		timeValid = true
	}

	if dateValid && timeValid {

		key := row.Data.Date + "|" + row.Data.Time

		if seenDateTimes[key] {
			row.Errors = append(
				row.Errors,
				"Duplicate game in file with date and time",
			)
		} else {
			dupGames, err := gc.DupGamesWithDateAndTime(tId, row.Data.Date, row.Data.Time)
			if err != nil {
				row.Errors = append(
					row.Errors,
					fmt.Sprintf(
						"Error occurred while checking for duplicate games with date %q and time %q: %v",
						row.Data.Date,
						row.Data.Time,
						err,
					),
				)
			} else if dupGames {
				row.Errors = append(
					row.Errors,
					"Game with the same date and time already exists",
				)
			} else {
				seenDateTimes[key] = true
			}
		}
	}

	// Set this after all validation checks.
	row.Valid = len(row.Errors) == 0

	if utf8.RuneCountInString(row.Data.Notes) > MaxNotesLength {
		row.Errors = append(row.Errors, fmt.Sprintf("Notes cannot exceed %d characters.", MaxNotesLength))
	}

	/*
		Validate level.
	*/
	levelName := strings.TrimSpace(row.Data.Level)

	if levelName == "" {
		row.Errors = append(
			row.Errors,
			"Level is required",
		)
	} else {
		levelExists, levelErr := lc.LevelExists(
			tId,
			levelName,
		)

		if levelErr != nil {
			row.Errors = append(
				row.Errors,
				fmt.Sprintf(
					"Error occurred while validating level %q: %v",
					levelName,
					levelErr,
				),
			)
		} else if !levelExists {
			row.Errors = append(
				row.Errors,
				fmt.Sprintf(
					"Level %q does not exist",
					levelName,
				),
			)
		}
	}

	/*
		Validate association.
	*/
	exists, err := ac.Exists(
		row.Data.Association,
		tId,
	)

	if err != nil {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Error occurred while fetching association ID: %v",
				err,
			),
		)
	} else if !exists {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Association %q does not exist",
				row.Data.Association,
			),
		)
	}

	/*
		Load the roles configured for this sport.

		database.GetOfficialRoles returns the roles for the requested sport.
		Only active roles participate in a game import. The active roles are
		sorted by DisplayOrder so official1 maps to the first configured role,
		official2 maps to the second configured role, and so on.
	*/
	sportName := strings.TrimSpace(row.Data.Sport)

	if sportName == "" {
		row.Errors = append(
			row.Errors,
			"Sport is required",
		)
	} else {
		roleResponse, roleErr := database.GetOfficialRoles(sportName)

		if roleErr != nil {
			row.Errors = append(
				row.Errors,
				fmt.Sprintf(
					"Error occurred while fetching official roles for sport %q: %v",
					sportName,
					roleErr,
				),
			)
		} else {
			sort.SliceStable(
				roleResponse.Roles,
				func(i, j int) bool {
					return roleResponse.Roles[i].DisplayOrder <
						roleResponse.Roles[j].DisplayOrder
				},
			)

			activeRoleCount := 0
			for _, role := range roleResponse.Roles {
				if role.Active {
					activeRoleCount++
				}
			}

			if activeRoleCount > maxOfficialColumns {
				row.Errors = append(
					row.Errors,
					fmt.Sprintf(
						"Sport %q has %d active official roles, but the Games CSV supports a maximum of %d",
						sportName,
						activeRoleCount,
						maxOfficialColumns,
					),
				)
			} else {
				officialPosition := 0

				for _, role := range roleResponse.Roles {
					if !role.Active {
						continue
					}

					name := strings.TrimSpace(
						csvColumn(
							record,
							firstOfficialColumn+officialPosition,
						),
					)

					if name == "" {
						name = "Unassigned"
					}

					gameOfficial := model.GameOfficialDoc{
						RoleId:       role.RoleId,
						Title:        role.Title,
						DisplayOrder: role.DisplayOrder,
						Name:         name,
					}

					if !strings.EqualFold(name, "Unassigned") {
						officialExists, officialErr := oc.Exists(
							name,
							tId,
						)

						if officialErr != nil {
							row.Errors = append(
								row.Errors,
								fmt.Sprintf(
									"Unable to validate %s %q: %v",
									role.Title,
									name,
									officialErr,
								),
							)
						} else if !officialExists {
							row.Errors = append(
								row.Errors,
								fmt.Sprintf(
									"%s %q does not exist",
									role.Title,
									name,
								),
							)
						}
					}

					row.Data.Officials = append(
						row.Data.Officials,
						gameOfficial,
					)

					officialPosition++
				}

				/*
					Columns beyond the number of active roles for the sport
					must be blank. This catches an official entered in a
					position that does not exist for that sport.
				*/
				for i := activeRoleCount; i < maxOfficialColumns; i++ {
					name := strings.TrimSpace(
						csvColumn(
							record,
							firstOfficialColumn+i,
						),
					)

					if name != "" &&
						!strings.EqualFold(name, "Unassigned") {

						row.Errors = append(
							row.Errors,
							fmt.Sprintf(
								"Sport %q has %d active official roles; official%d must be blank",
								sportName,
								activeRoleCount,
								i+1,
							),
						)
					}
				}
			}
		}
	}

	fmt.Printf(
		"Errors before assignor validation: %#v\n",
		row.Errors,
	)

	fmt.Printf(
		"AssignorExists arguments: name=%q tenantId=%q associationId=%q\n",
		row.Data.Assignor,
		tId,
		row.Data.Association,
	)

	/*
		Validate assignor unless the game is unassigned.
	*/
	if !strings.EqualFold(
		strings.TrimSpace(row.Data.Assignor),
		"Unassigned",
	) {
		assignorExists, assignorErr := ac.AssignorExists(
			row.Data.Assignor,
			tId,
			row.Data.Association,
		)

		fmt.Printf(
			"AssignorExists returned: exists=%t err=%v assignor=%q association=%q\n",
			assignorExists,
			assignorErr,
			row.Data.Assignor,
			row.Data.Association,
		)

		if assignorErr != nil {
			row.Errors = append(
				row.Errors,
				fmt.Sprintf(
					"Error occurred while fetching Assignor: %v",
					assignorErr,
				),
			)
		} else if !assignorExists {
			row.Errors = append(
				row.Errors,
				fmt.Sprintf(
					"Assignor %q does not exist",
					row.Data.Assignor,
				),
			)
		}
	}

	fmt.Printf(
		"Errors after assignor validation: %#v\n",
		row.Errors,
	)

	row.Valid = len(row.Errors) == 0

	return row
}

func buildOfficialPreviewRow(rowNumber int, record []string) OfficialPreviewRow {

	row := OfficialPreviewRow{
		RowNumber: rowNumber,
		Valid:     false,
		Errors:    make([]string, 0),
	}

	if len(record) != 5 && len(record) != 6 {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Expected 5 or 6 columns but found %d",
				len(record),
			),
		)

		/* Still copy any available values so the user can see what was read from the CSV. */

		row.Data = OfficialImportData{
			FirstName: csvColumn(record, 0),
			LastName:  csvColumn(record, 1),
			Phone:     csvColumn(record, 2),
			Email:     csvColumn(record, 3),
			Address:   csvColumn(record, 4),
		}
		return row
	}

	row.Data = OfficialImportData{
		FirstName:    strings.TrimSpace(record[0]),
		LastName:     strings.TrimSpace(record[1]),
		Phone:        strings.TrimSpace(record[2]),
		Email:        strings.TrimSpace(record[3]),
		Address:      strings.TrimSpace(record[4]),
		Associations: csvColumn(record, 5),
	}

	if row.Data.FirstName == "" {
		row.Errors = append(
			row.Errors,
			"First name is required",
		)
	}

	if row.Data.LastName == "" {
		row.Errors = append(
			row.Errors,
			"Last name is required",
		)
	}

	if len(row.Data.FirstName) > 100 {
		row.Errors = append(
			row.Errors,
			"First name cannot exceed 100 characters",
		)
	}
	if len(row.Data.LastName) > 100 {
		row.Errors = append(
			row.Errors,
			"Last name cannot exceed 100 characters",
		)
	}
	if len(row.Data.Phone) > 50 {
		row.Errors = append(
			row.Errors,
			"Phone number cannot exceed 50 characters",
		)
	}
	if len(row.Data.Email) > 254 {
		row.Errors = append(
			row.Errors,
			"Email cannot exceed 254 characters",
		)
	}
	if len(row.Data.Address) > 500 {
		row.Errors = append(
			row.Errors,
			"Address cannot exceed 500 characters",
		)
	}
	if row.Data.Email != "" {
		if _, err := mail.ParseAddress(row.Data.Email); err != nil {
			row.Errors = append(
				row.Errors,
				"Email address is invalid",
			)
		}
	}

	row.Valid = len(row.Errors) == 0

	return row

}

func buildSitePreviewRow(rowNumber int, record []string, expectedColumns ...int) SitePreviewRow {

	row := SitePreviewRow{
		RowNumber: rowNumber,
		Valid:     false,
		Errors:    make([]string, 0),
	}

	if len(expectedColumns) > 0 && len(record) != expectedColumns[0] {
		row.Errors = append(row.Errors, fmt.Sprintf("Expected %d columns but found %d", expectedColumns[0], len(record)))
		row.Data.SiteName = csvColumn(record, 0)
		return row
	}

	if len(record) != 4 && len(record) != 5 && len(record) != 8 {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf("Expected 4, 5, or 8 columns but found %d", len(record)),
		)

		/* Still copy any available values so the user can see what was read from the CSV. */

		row.Data.SiteName = csvColumn(record, 0)
		if len(record) == 5 {
			row.Data.Address = csvColumn(record, 1)
			row.Data.ContactName = csvColumn(record, 2)
			row.Data.ContactNumber = csvColumn(record, 3)
			row.Data.ContactEmail = csvColumn(record, 4)
		} else {
			row.Data.ContactName = csvColumn(record, 1)
			row.Data.ContactNumber = csvColumn(record, 2)
			row.Data.ContactEmail = csvColumn(record, 3)
		}
		return row
	}

	if len(record) == 4 {
		row.Data = SiteImportData{
			SiteName:      strings.TrimSpace(record[0]),
			ContactName:   strings.TrimSpace(record[1]),
			ContactNumber: strings.TrimSpace(record[2]),
			ContactEmail:  strings.TrimSpace(record[3]),
		}
	} else if len(record) == 5 {
		row.Data = SiteImportData{
			SiteName:      strings.TrimSpace(record[0]),
			Address:       strings.TrimSpace(record[1]),
			ContactName:   strings.TrimSpace(record[2]),
			ContactNumber: strings.TrimSpace(record[3]),
			ContactEmail:  strings.TrimSpace(record[4]),
		}
	} else {
		row.Data = SiteImportData{
			SiteName:      strings.TrimSpace(record[0]),
			Street:        strings.TrimSpace(record[1]),
			City:          strings.TrimSpace(record[2]),
			State:         strings.TrimSpace(record[3]),
			Zip:           strings.TrimSpace(record[4]),
			ContactName:   strings.TrimSpace(record[5]),
			ContactNumber: strings.TrimSpace(record[6]),
			ContactEmail:  strings.TrimSpace(record[7]),
		}
	}
	row.Data.SiteId = row.Data.SiteName

	if row.Data.SiteName == "" {
		row.Errors = append(
			row.Errors,
			"Site name is required",
		)
	}

	if len(row.Data.SiteName) > 100 {
		row.Errors = append(
			row.Errors,
			"Site name cannot exceed 100 characters",
		)
	}
	if len(row.Data.ContactName) > 100 {
		row.Errors = append(
			row.Errors,
			"Contact name cannot exceed 100 characters",
		)
	}
	if len(row.Data.ContactNumber) > 50 {
		row.Errors = append(
			row.Errors,
			"Contact number cannot exceed 50 characters",
		)
	}
	if len(row.Data.ContactEmail) > 254 {
		row.Errors = append(
			row.Errors,
			"Contact email cannot exceed 254 characters",
		)
	}
	if len(row.Data.Address) > 250 || len(row.Data.Street) > 250 {
		row.Errors = append(row.Errors, "Address cannot exceed 250 characters")
	}
	if len(row.Data.City) > 100 || len(row.Data.State) > 50 || len(row.Data.Zip) > 20 {
		row.Errors = append(row.Errors, "City, state, or ZIP exceeds its maximum length")
	}

	if row.Data.ContactEmail != "" {
		if _, err := mail.ParseAddress(row.Data.ContactEmail); err != nil {
			row.Errors = append(
				row.Errors,
				"Contact email address is invalid",
			)
		}
	}

	row.Valid = len(row.Errors) == 0

	return row

}

func buildAssociationPreviewRow(rowNumber int, record []string) AssociationPreviewRow {

	row := AssociationPreviewRow{
		RowNumber: rowNumber,
		Valid:     false,
		Errors:    make([]string, 0),
	}

	if len(record) != 6 {
		row.Errors = append(
			row.Errors,
			fmt.Sprintf(
				"Expected 6 columns but found %d",
				len(record),
			),
		)

		/* Still copy any available values so the user can see what was read from the CSV. */

		row.Data = AssociationImportData{
			AssociationId:   csvColumn(record, 0),
			AssociationName: csvColumn(record, 1),
			ContactName:     csvColumn(record, 2),
			ContactNumber:   csvColumn(record, 3),
			ContactEmail:    csvColumn(record, 4),
		}
		return row
	}

	row.Data = AssociationImportData{
		AssociationId:   csvColumn(record, 0),
		AssociationName: csvColumn(record, 1),
		ContactName:     csvColumn(record, 2),
		ContactNumber:   csvColumn(record, 3),
		ContactEmail:    csvColumn(record, 4),
	}

	if row.Data.AssociationId == "" {
		row.Errors = append(
			row.Errors,
			"Association ID is required",
		)
	}

	if row.Data.AssociationName == "" {
		row.Errors = append(
			row.Errors,
			"Association name is required",
		)
	}

	if len(row.Data.ContactName) > 100 {
		row.Errors = append(
			row.Errors,
			"Contact name cannot exceed 100 characters",
		)
	}

	if len(row.Data.ContactNumber) > 50 {
		row.Errors = append(
			row.Errors,
			"Contact number cannot exceed 50 characters",
		)
	}

	if row.Data.ContactEmail != "" {
		if _, err := mail.ParseAddress(row.Data.ContactEmail); err != nil {
			row.Errors = append(
				row.Errors,
				"Contact email address is invalid",
			)
		}
	}

	row.Data.AssignorContacts = []database.AssignorContact{}
	if value := csvColumn(record, 5); value != "" {
		var entries []database.AssignorContact
		if err := json.Unmarshal([]byte(value), &entries); err != nil || entries == nil {
			row.Errors = append(row.Errors, "Assignor contacts must be a JSON array")
		} else if entries, err := database.NormalizeAssignorContacts(entries); err != nil {
			row.Errors = append(row.Errors, err.Error())
		} else {
			row.Data.AssignorContacts = entries
		}
	}

	row.Valid = len(row.Errors) == 0

	return row

}

func generatePreviewToken() (string, error) {

	bytes := make([]byte, 32)

	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}

	return hex.EncodeToString(bytes), nil
}

func saveAssociationsPreview(preview AssociationsImportPreview) {

	associationsPreviewStore.Lock()

	defer associationsPreviewStore.Unlock()

	associationsPreviewStore.items[preview.Token] = preview
}

func saveOfficialsPreview(preview OfficialsImportPreview) {

	officialsPreviewStore.Lock()

	defer officialsPreviewStore.Unlock()

	officialsPreviewStore.items[preview.Token] = preview
}

func saveSitesPreview(preview SitesImportPreview) {

	sitesPreviewStore.Lock()

	defer sitesPreviewStore.Unlock()

	sitesPreviewStore.items[preview.Token] = preview
}

func saveGamesPreview(preview GamesImportPreview) {

	fmt.Println("Saving Games Preview", preview, "with Token:", preview.Token)
	gamesPreviewStore.Lock()

	defer gamesPreviewStore.Unlock()

	gamesPreviewStore.items[preview.Token] = preview
}

func deleteOfficialsPreview(token string) {

	officialsPreviewStore.Lock()
	defer officialsPreviewStore.Unlock()

	delete(officialsPreviewStore.items, token)

}

func deleteGamesPreview(token string) {

	gamesPreviewStore.Lock()
	defer gamesPreviewStore.Unlock()

	delete(gamesPreviewStore.items, token)

}

func deleteSitesPreview(token string) {

	sitesPreviewStore.Lock()
	defer sitesPreviewStore.Unlock()

	delete(sitesPreviewStore.items, token)

}

func deleteAssociationsPreview(token string) {

	associationsPreviewStore.Lock()
	defer associationsPreviewStore.Unlock()

	delete(associationsPreviewStore.items, token)

}

func removeExpiredOfficialsPreviews() {
	now := time.Now()
	officialsPreviewStore.Lock()
	defer officialsPreviewStore.Unlock()
	for token, preview := range officialsPreviewStore.items {
		if now.After(preview.ExpiresAt) {
			delete(
				officialsPreviewStore.items,
				token,
			)
		}
	}
}

func removeExpiredGamesPreviews() {
	now := time.Now()
	gamesPreviewStore.Lock()
	defer gamesPreviewStore.Unlock()
	for token, preview := range gamesPreviewStore.items {
		if now.After(preview.ExpiresAt) {
			delete(
				gamesPreviewStore.items,
				token,
			)
		}
	}
}

func removeExpiredSitesPreviews() {
	now := time.Now()
	sitesPreviewStore.Lock()
	defer sitesPreviewStore.Unlock()
	for token, preview := range sitesPreviewStore.items {
		if now.After(preview.ExpiresAt) {
			delete(
				sitesPreviewStore.items,
				token,
			)
		}
	}
}

func removeExpiredAssociationsPreviews() {
	now := time.Now()
	associationsPreviewStore.Lock()
	defer associationsPreviewStore.Unlock()
	for token, preview := range associationsPreviewStore.items {
		if now.After(preview.ExpiresAt) {
			delete(
				associationsPreviewStore.items,
				token,
			)
		}
	}
}

func getAssociationsPreview(token string) (AssociationsImportPreview, bool) {

	associationsPreviewStore.RLock()
	defer associationsPreviewStore.RUnlock()

	preview, found := associationsPreviewStore.items[token]

	if !found {
		return AssociationsImportPreview{}, false
	}

	// Treat expired previews as missing.
	if time.Now().After(preview.ExpiresAt) {
		return AssociationsImportPreview{}, false
	}

	return preview, true
}

func getSitesPreview(token string) (SitesImportPreview, bool) {
	sitesPreviewStore.RLock()
	defer sitesPreviewStore.RUnlock()

	preview, found := sitesPreviewStore.items[token]
	if !found || !time.Now().Before(preview.ExpiresAt) {
		return SitesImportPreview{}, false
	}

	return preview, true
}

func getGamesPreview(token string) (GamesImportPreview, bool) {

	gamesPreviewStore.RLock()
	defer gamesPreviewStore.RUnlock()

	preview, found := gamesPreviewStore.items[token]

	if !found {
		return GamesImportPreview{}, false
	}

	// Treat expired previews as missing.
	if time.Now().After(preview.ExpiresAt) {
		return GamesImportPreview{}, false
	}

	return preview, true
}

func getOfficialsPreview(token string) (OfficialsImportPreview, bool) {

	officialsPreviewStore.RLock()
	defer officialsPreviewStore.RUnlock()

	preview, found := officialsPreviewStore.items[token]

	if !found {
		return OfficialsImportPreview{}, false
	}

	// Treat expired previews as missing.
	if time.Now().After(preview.ExpiresAt) {
		return OfficialsImportPreview{}, false
	}

	return preview, true
}

func CommitAssociationsImportHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	if r.Method != http.MethodPost {
		writeJSONError(
			w,
			http.StatusMethodNotAllowed,
			"Method not allowed.",
		)
		return
	}

	var request struct {
		PreviewToken    string `json:"previewToken"`
		DuplicateAction string `json:"duplicateAction"`
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&request); err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"Invalid request body.",
		)
		return
	}

	request.PreviewToken = strings.TrimSpace(request.PreviewToken)
	request.DuplicateAction = strings.ToLower(strings.TrimSpace(request.DuplicateAction))

	if request.PreviewToken == "" {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"Preview token is required.",
		)
		return
	}

	if request.DuplicateAction == "" {
		request.DuplicateAction = "skip"
	}

	if request.DuplicateAction != "skip" && request.DuplicateAction != "stop" {
		writeJSONError(
			w,
			http.StatusBadRequest,
			`Duplicate action must be "skip" or "stop".`,
		)
		return
	}

	preview, found := getAssociationsPreview(request.PreviewToken)
	if !found {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The import preview was not found or has expired.",
		)
		return
	}

	if preview.TenantID != tId {
		writeJSONError(
			w,
			http.StatusForbidden,
			"The import preview does not belong to the current tenant.",
		)
		return
	}

	if time.Now().After(preview.ExpiresAt) {
		deleteAssociationsPreview(request.PreviewToken)
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The import preview has expired. Preview the CSV file again.",
		)
		return
	}

	if ac.Coll == nil {
		log.Printf("CommitAssociationsImportHandler: associations collection is nil")
		writeJSONError(
			w,
			http.StatusInternalServerError,
			"Associations collection is not available.",
		)
		return
	}

	added := 0
	skipped := 0
	failed := 0
	rowResults := make([]AssociationsCommitRowResult, 0)

	for _, previewRow := range preview.Rows {
		if !previewRow.Valid {
			continue
		}
		data := previewRow.Data

		exists, err := ac.Exists(data.AssociationId, tId)

		if err != nil {
			log.Printf(
				"CommitAssociationsImportHandler: "+"duplicate lookup failed: tenant=%s row=%d associationId=%s error=%v",
				tId,
				previewRow.RowNumber,
				data.AssociationId,
				err,
			)

			failed++

			rowResults = append(
				rowResults,
				AssociationsCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "failed",
					Message:   "Unable to check whether the association already exists.",
				},
			)
			continue
		}

		if exists {
			if request.DuplicateAction == "stop" {
				writeJSON(
					w,
					http.StatusConflict,
					AssociationsCommitResponse{
						Added:   added,
						Skipped: skipped,
						Failed:  failed,
						Message: fmt.Sprintf(
							"Import stopped because %s already exists.",
							data.AssociationId,
						),
						Rows: rowResults,
					},
				)

				return
			}

			skipped++

			rowResults = append(
				rowResults,
				AssociationsCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "skipped",
					Message: fmt.Sprintf(
						"%s already exists.",
						data.AssociationId,
					),
				},
			)

			continue

		}

		association := database.Association{
			Id:               data.AssociationId,
			Name:             data.AssociationName,
			Contact:          data.ContactName,
			Phone:            data.ContactNumber,
			Email:            data.ContactEmail,
			AssignorContacts: data.AssignorContacts,
		}

		err = ac.AddWithContext(r.Context(), association, tId)

		if err != nil {
			if mongo.IsDuplicateKeyError(err) {
				if request.DuplicateAction == "stop" {
					writeJSON(
						w,
						http.StatusConflict,
						AssociationsCommitResponse{
							Added:   added,
							Skipped: skipped,
							Failed:  failed,
							Message: fmt.Sprintf(
								"Import stopped because %s already exists.",
								data.AssociationId,
							),
							Rows: rowResults,
						},
					)
					return
				}

				skipped++

				rowResults = append(
					rowResults,
					AssociationsCommitRowResult{
						RowNumber: previewRow.RowNumber,
						Status:    "skipped",
						Message: fmt.Sprintf(
							"%s already exists.",
							data.AssociationId,
						),
					},
				)

				continue

			}

			log.Printf(
				"CommitAssociationsImportHandler: "+"insert failed: tenant=%s row=%d association=%s error=%v",
				tId,
				previewRow.RowNumber,
				data.AssociationId,
				err,
			)

			failed++

			rowResults = append(
				rowResults,
				AssociationsCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "failed",
					Message:   "Unable to insert association.",
				},
			)

			continue
		}
		added++
		rowResults = append(
			rowResults,
			AssociationsCommitRowResult{
				RowNumber: previewRow.RowNumber,
				Status:    "added",
				Message:   fmt.Sprintf("%s was added.", data.AssociationId),
			},
		)
	}

	deleteAssociationsPreview(request.PreviewToken)

	writeJSON(
		w,
		http.StatusOK,
		AssociationsCommitResponse{
			Added:   added,
			Skipped: skipped,
			Failed:  failed,
			Message: "Associations import completed.",
			Rows:    rowResults,
		},
	)

}

func CommitOfficialsImportHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	if r.Method != http.MethodPost {
		writeJSONError(
			w,
			http.StatusMethodNotAllowed,
			"Method not allowed.",
		)
		return
	}

	var request struct {
		PreviewToken    string `json:"previewToken"`
		DuplicateAction string `json:"duplicateAction"`
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&request); err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"Invalid request body.",
		)
		return
	}

	request.PreviewToken = strings.TrimSpace(request.PreviewToken)
	request.DuplicateAction = strings.ToLower(strings.TrimSpace(request.DuplicateAction))

	if request.PreviewToken == "" {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"Preview token is required.",
		)
		return
	}

	if request.DuplicateAction == "" {
		request.DuplicateAction = "skip"
	}

	if request.DuplicateAction != "skip" && request.DuplicateAction != "stop" {
		writeJSONError(
			w,
			http.StatusBadRequest,
			`Duplicate action must be "skip" or "stop".`,
		)
		return
	}

	preview, found := getOfficialsPreview(request.PreviewToken)
	if !found {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The import preview was not found or has expired.",
		)
		return
	}

	if preview.TenantID != tId {
		writeJSONError(
			w,
			http.StatusForbidden,
			"The import preview does not belong to the current tenant.",
		)
		return
	}

	if time.Now().After(preview.ExpiresAt) {
		deleteOfficialsPreview(request.PreviewToken)
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The import preview has expired. Preview the CSV file again.",
		)
		return
	}

	if oc.Coll == nil {
		log.Printf("CommitOfficialsImportHandler: officials collection is nil")
		writeJSONError(
			w,
			http.StatusInternalServerError,
			"Officials collection is not available.",
		)
		return
	}

	added := 0
	skipped := 0
	failed := 0
	rowResults := make([]OfficialsCommitRowResult, 0)

	for _, previewRow := range preview.Rows {
		if !previewRow.Valid {
			continue
		}
		data := previewRow.Data

		name := data.FirstName + " " + data.LastName
		exists, err := oc.Exists(name, tId)

		if err != nil {
			log.Printf(
				"CommitOfficialsImportHandler: "+"duplicate lookup failed: tenant=%s row=%d official=%s %s error=%v",
				tId,
				previewRow.RowNumber,
				data.FirstName,
				data.LastName,
				err,
			)

			failed++

			rowResults = append(
				rowResults,
				OfficialsCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "failed",
					Message:   "Unable to check whether the official already exists.",
				},
			)
			continue
		}

		if exists {
			if request.DuplicateAction == "stop" {
				writeJSON(
					w,
					http.StatusConflict,
					OfficialsCommitResponse{
						Added:   added,
						Skipped: skipped,
						Failed:  failed,
						Message: fmt.Sprintf(
							"Import stopped because %s %s already exists.",
							data.FirstName,
							data.LastName,
						),
						Rows: rowResults,
					},
				)

				return
			}

			skipped++

			rowResults = append(
				rowResults,
				OfficialsCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "skipped",
					Message: fmt.Sprintf(
						"%s %s already exists.",
						data.FirstName,
						data.LastName,
					),
				},
			)

			continue

		}

		official := database.Official{
			AssociationIDs: data.AssociationIDs,
			FirstName:      data.FirstName,
			LastName:       data.LastName,
			Phone:          data.Phone,
			Email:          data.Email,
			Address:        data.Address,
		}

		err = oc.AddWithContext(r.Context(), official, tId)

		if err != nil {
			if mongo.IsDuplicateKeyError(err) {
				if request.DuplicateAction == "stop" {
					writeJSON(
						w,
						http.StatusConflict,
						OfficialsCommitResponse{
							Added:   added,
							Skipped: skipped,
							Failed:  failed,
							Message: fmt.Sprintf(
								"Import stopped because %s %s already exists.",
								data.FirstName,
								data.LastName,
							),
							Rows: rowResults,
						},
					)
					return
				}

				skipped++

				rowResults = append(
					rowResults,
					OfficialsCommitRowResult{
						RowNumber: previewRow.RowNumber,
						Status:    "skipped",
						Message: fmt.Sprintf(
							"%s %s already exists.",
							data.FirstName,
							data.LastName,
						),
					},
				)

				continue

			}

			log.Printf(
				"CommitOfficialsImportHandler: "+"insert failed: tenant=%s row=%d official=%s %s error=%v",
				tId,
				previewRow.RowNumber,
				data.FirstName,
				data.LastName,
				err,
			)

			failed++

			rowResults = append(
				rowResults,
				OfficialsCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "failed",
					Message:   "Unable to insert official.",
				},
			)

			continue
		}
		added++
		rowResults = append(
			rowResults,
			OfficialsCommitRowResult{
				RowNumber: previewRow.RowNumber,
				Status:    "added",
				Message:   fmt.Sprintf("%s %s was added.", data.FirstName, data.LastName),
			},
		)
	}

	deleteOfficialsPreview(request.PreviewToken)

	writeJSON(
		w,
		http.StatusOK,
		OfficialsCommitResponse{
			Added:   added,
			Skipped: skipped,
			Failed:  failed,
			Message: "Officials import completed.",
			Rows:    rowResults,
		},
	)
}

func CommitGamesImportHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	if r.Method != http.MethodPost {
		writeJSONError(
			w,
			http.StatusMethodNotAllowed,
			"Method not allowed.",
		)
		return
	}

	var request struct {
		PreviewToken    string `json:"previewToken"`
		DuplicateAction string `json:"duplicateAction"`
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&request); err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"Invalid request body.",
		)
		return
	}

	request.PreviewToken =
		strings.TrimSpace(request.PreviewToken)

	request.DuplicateAction = strings.ToLower(
		strings.TrimSpace(request.DuplicateAction),
	)

	if request.PreviewToken == "" {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"Preview token is required.",
		)
		return
	}

	if request.DuplicateAction == "" {
		request.DuplicateAction = "skip"
	}

	if request.DuplicateAction != "skip" &&
		request.DuplicateAction != "stop" {

		writeJSONError(
			w,
			http.StatusBadRequest,
			`Duplicate action must be "skip" or "stop".`,
		)
		return
	}

	preview, found :=
		getGamesPreview(request.PreviewToken)

	if !found {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The import preview was not found or has expired.",
		)
		return
	}

	if preview.TenantID != tId {
		writeJSONError(
			w,
			http.StatusForbidden,
			"The import preview does not belong to the current tenant.",
		)
		return
	}

	if time.Now().After(preview.ExpiresAt) {
		deleteGamesPreview(request.PreviewToken)

		writeJSONError(
			w,
			http.StatusBadRequest,
			"The import preview has expired. Preview the CSV file again.",
		)
		return
	}

	// This must check the games collection, not the officials collection.
	if gc.Coll == nil {
		log.Printf(
			"CommitGamesImportHandler: games collection is nil",
		)

		writeJSONError(
			w,
			http.StatusInternalServerError,
			"Games collection is not available.",
		)
		return
	}

	added := 0
	skipped := 0
	failed := 0

	rowResults := make(
		[]GamesCommitRowResult,
		0,
	)

	for _, previewRow := range preview.Rows {

		if !previewRow.Valid {
			continue
		}

		data := previewRow.Data
		gameIDText := utils.ConvertInt64ToStr(data.GameId)

		exists, err := gc.Exists(
			data.Association,
			gameIDText,
			tId,
		)

		if err != nil {
			log.Printf(
				"CommitGamesImportHandler: duplicate lookup failed: "+
					"tenant=%s row=%d game=%d error=%v",
				tId,
				previewRow.RowNumber,
				data.GameId,
				err,
			)

			failed++

			rowResults = append(
				rowResults,
				GamesCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "failed",
					Message: "Unable to check whether " +
						"the game already exists.",
				},
			)

			continue
		}

		if exists {
			if request.DuplicateAction == "stop" {
				writeJSON(
					w,
					http.StatusConflict,
					GamesCommitResponse{
						Added:   added,
						Skipped: skipped,
						Failed:  failed,
						Message: fmt.Sprintf(
							"Import stopped because game %d already exists.",
							data.GameId,
						),
						Rows: rowResults,
					},
				)

				return
			}

			skipped++

			rowResults = append(
				rowResults,
				GamesCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "skipped",
					Message: fmt.Sprintf(
						"Game %d already exists.",
						data.GameId,
					),
				},
			)

			continue
		}

		if strings.TrimSpace(data.TaxYear) == "" {
			gameDate, err := time.Parse("1/2/2006", strings.TrimSpace(data.Date))
			if err == nil {
				data.TaxYear = strconv.Itoa(gameDate.Year())
			}
		}

		game := model.GameDescriptor{
			GameId:  gameIDText,
			Date:    data.Date,
			TaxYear: data.TaxYear,
			Time:    data.Time,
			Sport:   data.Sport,
			Site:    data.Site,
			Field:   data.Field,
			NumOfGames: utils.ConvertInt64ToStr(
				data.NumOfGames,
			),
			Level:       data.Level,
			Home:        data.Home,
			Visitor:     data.Visitor,
			GameFee:     data.GameFee,
			TravelPay:   data.TravelPay,
			AssignorFee: data.AssignorFee,
			Association: data.Association,
			Status:      data.Status,
			Officials:   data.Officials,
			Assignor:    data.Assignor,
			Notes:       data.Notes,
		}

		err = gc.AddWithContext(r.Context(), tId, game)
		if err != nil {

			if mongo.IsDuplicateKeyError(err) {

				if request.DuplicateAction == "stop" {
					writeJSON(
						w,
						http.StatusConflict,
						GamesCommitResponse{
							Added:   added,
							Skipped: skipped,
							Failed:  failed,
							Message: fmt.Sprintf(
								"Import stopped because game %d already exists.",
								data.GameId,
							),
							Rows: rowResults,
						},
					)

					return
				}

				skipped++

				rowResults = append(
					rowResults,
					GamesCommitRowResult{
						RowNumber: previewRow.RowNumber,
						Status:    "skipped",
						Message: fmt.Sprintf(
							"Game %d already exists.",
							data.GameId,
						),
					},
				)

				continue
			}

			log.Printf(
				"CommitGamesImportHandler: insert failed: "+
					"tenant=%s row=%d game=%d error=%v",
				tId,
				previewRow.RowNumber,
				data.GameId,
				err,
			)

			failed++

			rowResults = append(
				rowResults,
				GamesCommitRowResult{
					RowNumber: previewRow.RowNumber,
					Status:    "failed",
					Message: fmt.Sprintf(
						"Unable to insert game %d: %v",
						data.GameId,
						err,
					),
				},
			)

			continue
		}

		added++

		rowResults = append(
			rowResults,
			GamesCommitRowResult{
				RowNumber: previewRow.RowNumber,
				Status:    "added",
				Message: fmt.Sprintf(
					"Game %d was added.",
					data.GameId,
				),
			},
		)
	}

	deleteGamesPreview(request.PreviewToken)

	writeJSON(
		w,
		http.StatusOK,
		GamesCommitResponse{
			Added:   added,
			Skipped: skipped,
			Failed:  failed,
			Message: "Games import completed.",
			Rows:    rowResults,
		},
	)
}

func CommitSitesImportHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "Method not allowed.")
		return
	}

	tId, err := getTenantId(r)
	if err != nil || tId == "" || tId == "na" {
		writeJSONError(w, http.StatusBadRequest, "Invalid tenant ID.")
		return
	}

	var request struct {
		PreviewToken    string `json:"previewToken"`
		DuplicateAction string `json:"duplicateAction"`
	}

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&request); err != nil {
		writeJSONError(w, http.StatusBadRequest, "Invalid request body.")
		return
	}

	request.PreviewToken = strings.TrimSpace(request.PreviewToken)
	request.DuplicateAction = strings.ToLower(
		strings.TrimSpace(request.DuplicateAction),
	)

	if request.PreviewToken == "" {
		writeJSONError(w, http.StatusBadRequest, "Preview token is required.")
		return
	}

	if request.DuplicateAction == "" {
		request.DuplicateAction = "skip"
	}

	if request.DuplicateAction != "skip" &&
		request.DuplicateAction != "stop" {
		writeJSONError(
			w,
			http.StatusBadRequest,
			`Duplicate action must be "skip" or "stop".`,
		)
		return
	}

	preview, found := getSitesPreview(request.PreviewToken)
	if !found {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The import preview was not found or has expired.",
		)
		return
	}

	if preview.TenantID != tId {
		writeJSONError(
			w,
			http.StatusForbidden,
			"The import preview does not belong to the current tenant.",
		)
		return
	}

	if !time.Now().Before(preview.ExpiresAt) {
		deleteSitesPreview(request.PreviewToken)
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The import preview has expired. Preview the CSV file again.",
		)
		return
	}

	if sc.Coll == nil {
		log.Printf("CommitSitesImportHandler: sites collection is nil")
		writeJSONError(
			w,
			http.StatusInternalServerError,
			"Sites collection is not available.",
		)
		return
	}

	response := SitesCommitResponse{
		Message: "Sites import completed.",
		Rows:    make([]SitesCommitRowResult, 0),
	}

	// Returns true when the import must stop.
	handleDuplicate := func(rowNumber int, siteId string) bool {
		if request.DuplicateAction == "stop" {
			response.Message = fmt.Sprintf(
				"Import stopped because %s already exists.",
				siteId,
			)
			writeJSON(w, http.StatusConflict, response)
			return true
		}

		response.Skipped++
		response.Rows = append(response.Rows, SitesCommitRowResult{
			RowNumber: rowNumber,
			Status:    "skipped",
			Message:   fmt.Sprintf("%s already exists.", siteId),
		})
		return false
	}

	for _, previewRow := range preview.Rows {
		if !previewRow.Valid {
			continue
		}

		data := previewRow.Data

		exists, err := sc.Exists(data.SiteId, tId)
		if err != nil {
			log.Printf(
				"CommitSitesImportHandler: duplicate lookup failed: "+
					"tenant=%s row=%d site=%s error=%v",
				tId,
				previewRow.RowNumber,
				data.SiteId,
				err,
			)

			response.Failed++
			response.Rows = append(response.Rows, SitesCommitRowResult{
				RowNumber: previewRow.RowNumber,
				Status:    "failed",
				Message:   "Unable to check whether the site already exists.",
			})
			continue
		}

		if exists {
			if handleDuplicate(previewRow.RowNumber, data.SiteId) {
				return
			}
			continue
		}

		site := database.Site{
			Name:    data.SiteName,
			Address: data.Address,
			Street:  data.Street,
			City:    data.City,
			State:   data.State,
			Zip:     data.Zip,
			Contact: data.ContactName,
			Phone:   data.ContactNumber,
			Email:   data.ContactEmail,
		}

		if err := sc.AddWithContext(r.Context(), site, tId); err != nil {
			if mongo.IsDuplicateKeyError(err) {
				if handleDuplicate(previewRow.RowNumber, data.SiteId) {
					return
				}
				continue
			}

			log.Printf(
				"CommitSitesImportHandler: insert failed: "+
					"tenant=%s row=%d site=%s error=%v",
				tId,
				previewRow.RowNumber,
				data.SiteId,
				err,
			)

			response.Failed++
			response.Rows = append(response.Rows, SitesCommitRowResult{
				RowNumber: previewRow.RowNumber,
				Status:    "failed",
				Message:   "Unable to insert site.",
			})
			continue
		}

		response.Added++
		response.Rows = append(response.Rows, SitesCommitRowResult{
			RowNumber: previewRow.RowNumber,
			Status:    "added",
			Message: fmt.Sprintf(
				"%s %s was added.",
				data.SiteId,
				data.SiteName,
			),
		})
	}

	deleteSitesPreview(request.PreviewToken)
	writeJSON(w, http.StatusOK, response)
}

func PreviewAssociationsImportHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	/* Limit the complete request body. The additional 1 MB allows room for the multipart boundary and HTTP form metadata. */

	r.Body = http.MaxBytesReader(w, r.Body, maxCSVSize+(oneMB))

	if err := r.ParseMultipartForm(maxCSVSize); err != nil {
		writeJSONError(w, http.StatusBadRequest, "The CSV upload is invalid or exceeds the 5 MB limit.")
		return
	}

	file, fileHeader, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "An Officials CSV file is required.")
		return
	}

	defer file.Close()

	if err := validateCSVFile(fileHeader); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	csvReader := csv.NewReader(file)

	/* Allow variable-length records so we can report a useful row-level error instead of stopping immediately. */
	csvReader.FieldsPerRecord = -1

	/* This trims spaces that appear outside quoted CSV values. For example: John, Smith is treated similarly to: John,Smith */
	csvReader.TrimLeadingSpace = true

	header, err := csvReader.Read()
	if err == io.EOF {
		writeJSONError(w, http.StatusBadRequest, "The CSV file is empty.")
		return
	}

	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Unable to read the CSV header: "+err.Error())
		return
	}

	if err := validateAssociationsCSVHeader(header); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	rows := make([]AssociationPreviewRow, 0)

	/* Used to detect duplicates inside the uploaded CSV file. */
	namesInFile := make(map[string]int)
	csvRowNumber := 1

	for {
		record, readErr := csvReader.Read()

		if readErr == io.EOF {
			break
		}

		csvRowNumber++
		if len(rows) >= maxCSVRows {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("The CSV file contains more than %d data rows.", maxCSVRows))
			return
		}

		if readErr != nil {
			rows = append(
				rows,
				AssociationPreviewRow{
					RowNumber: csvRowNumber,
					Valid:     false,
					Data:      AssociationImportData{},
					Errors: []string{
						"Unable to parse CSV row: " + readErr.Error(),
					},
				},
			)
			/* Some CSV syntax errors leave the reader unable to continue reliably. Stop after recording the error. */
			break
		}

		if isBlankCSVRecord(record) {
			continue
		}

		previewRow := buildAssociationPreviewRow(
			csvRowNumber,
			record,
		)

		nameKey := normalizeAssociationId(previewRow.Data.AssociationId)

		if nameKey != "" {
			if previousRow, found := namesInFile[nameKey]; found {
				previewRow.Errors = append(
					previewRow.Errors,
					fmt.Sprintf(
						"Duplicate association in CSV file; first appeared on row %d",
						previousRow,
					),
				)
			} else {
				namesInFile[nameKey] = csvRowNumber
			}
		}

		previewRow.Valid = len(previewRow.Errors) == 0

		rows = append(rows, previewRow)
	}

	if len(rows) == 0 {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The CSV file does not contain any associations.",
		)
		return
	}
	/* Check MongoDB for associations that already exist. This only runs for rows that passed the basic CSV validation. */

	for i := range rows {
		if !rows[i].Valid {
			continue
		}

		associationId := normalizeAssociationId(rows[i].Data.AssociationId)

		exists, err := ac.Exists(associationId, tId)

		if err != nil {
			log.Printf(
				"PreviewAssociationsImportHandler: duplicate lookup failed for tenant %s, association %s: %v",
				tId,
				rows[i].Data.AssociationId,
				err,
			)
			writeJSONError(
				w,
				http.StatusInternalServerError,
				"Unable to validate associations against the database.",
			)
			return
		}

		if exists {
			rows[i].Errors = append(
				rows[i].Errors,
				"Association already exists",
			)
			rows[i].Valid = false
		}
	}

	validRows := 0
	invalidRows := 0

	for _, row := range rows {
		if row.Valid {
			validRows++
		} else {
			invalidRows++
		}
	}

	previewToken, err := generatePreviewToken()
	if err != nil {
		log.Printf(
			"PreviewAssociationsImportHandler: unable to generate preview token: %v",
			err,
		)
		writeJSONError(
			w,
			http.StatusInternalServerError,
			"Unable to create the import preview.",
		)
		return
	}

	now := time.Now()
	preview := AssociationsImportPreview{
		Token:     previewToken,
		TenantID:  tId,
		Rows:      rows,
		CreatedAt: now,
		ExpiresAt: now.Add(previewExpiration),
	}

	saveAssociationsPreview(preview)
	removeExpiredAssociationsPreviews()

	response := AssociationsPreviewResponse{
		PreviewToken: previewToken,
		TotalRows:    len(rows),
		ValidRows:    validRows,
		InvalidRows:  invalidRows,
		Rows:         rows,
	}

	writeJSON(w, http.StatusOK, response)
}

func PreviewSitesImportHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Allow additional space for multipart boundaries and form metadata.
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVSize+oneMB)

	if err := r.ParseMultipartForm(maxCSVSize); err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The CSV upload is invalid or exceeds the 5 MB limit.",
		)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, fileHeader, err := r.FormFile("file")
	if err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"A Sites CSV file is required.",
		)
		return
	}
	defer file.Close()

	if err := validateCSVFile(fileHeader); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	csvReader := csv.NewReader(file)
	csvReader.FieldsPerRecord = -1
	csvReader.TrimLeadingSpace = true

	header, err := csvReader.Read()
	if err == io.EOF {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The CSV file is empty.",
		)
		return
	}
	if err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"Unable to read the CSV header: "+err.Error(),
		)
		return
	}

	if err := validateSitesCSVHeader(header); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	rows := make([]SitePreviewRow, 0)
	namesInFile := make(map[string]int)
	csvRowNumber := 1

	for {
		record, readErr := csvReader.Read()
		if readErr == io.EOF {
			break
		}

		csvRowNumber++

		if readErr == nil && isBlankCSVRecord(record) {
			continue
		}

		if len(rows) >= maxCSVRows {
			writeJSONError(
				w,
				http.StatusBadRequest,
				fmt.Sprintf(
					"The CSV file contains more than %d data rows.",
					maxCSVRows,
				),
			)
			return
		}

		if readErr != nil {
			rows = append(rows, SitePreviewRow{
				RowNumber: csvRowNumber,
				Valid:     false,
				Data:      SiteImportData{},
				Errors: []string{
					"Unable to parse CSV row: " + readErr.Error(),
				},
			})
			break
		}

		previewRow := buildSitePreviewRow(csvRowNumber, record, len(header))
		previewRow.Data.SiteName = strings.TrimSpace(
			previewRow.Data.SiteName,
		)

		// Compare names without regard to case or surrounding spaces.
		nameKey := strings.ToLower(previewRow.Data.SiteName)

		if nameKey != "" {
			if previousRow, found := namesInFile[nameKey]; found {
				previewRow.Errors = append(
					previewRow.Errors,
					fmt.Sprintf(
						"Duplicate site in CSV file; first appeared on row %d",
						previousRow,
					),
				)
			} else {
				namesInFile[nameKey] = csvRowNumber
			}
		}

		previewRow.Valid = len(previewRow.Errors) == 0
		rows = append(rows, previewRow)
	}

	if len(rows) == 0 {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The CSV file does not contain any sites.",
		)
		return
	}

	// Check existing sites only for rows that passed CSV validation.
	for i := range rows {
		if !rows[i].Valid {
			continue
		}

		name := rows[i].Data.SiteName
		exists, err := sc.Exists(name, tId)
		if err != nil {
			log.Printf(
				"PreviewSitesImportHandler: duplicate lookup failed for tenant %s, site %s: %v",
				tId,
				name,
				err,
			)
			writeJSONError(
				w,
				http.StatusInternalServerError,
				"Unable to validate sites against the database.",
			)
			return
		}

		if exists {
			rows[i].Errors = append(
				rows[i].Errors,
				"Site already exists",
			)
			rows[i].Valid = false
		}
	}

	validRows := 0
	invalidRows := 0

	for _, row := range rows {
		if row.Valid {
			validRows++
		} else {
			invalidRows++
		}
	}

	previewToken, err := generatePreviewToken()
	if err != nil {
		log.Printf(
			"PreviewSitesImportHandler: unable to generate preview token: %v",
			err,
		)
		writeJSONError(
			w,
			http.StatusInternalServerError,
			"Unable to create the import preview.",
		)
		return
	}

	now := time.Now()
	preview := SitesImportPreview{
		Token:     previewToken,
		TenantID:  tId,
		Rows:      rows,
		CreatedAt: now,
		ExpiresAt: now.Add(previewExpiration),
	}

	saveSitesPreview(preview)
	removeExpiredSitesPreviews()

	writeJSON(w, http.StatusOK, SitesPreviewResponse{
		PreviewToken: previewToken,
		TotalRows:    len(rows),
		ValidRows:    validRows,
		InvalidRows:  invalidRows,
		Rows:         rows,
	})
}

func PreviewGamesImportHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("Previewing games import...")

	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	// Allow additional space for multipart boundaries and form metadata.
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVSize+oneMB)

	if err := r.ParseMultipartForm(maxCSVSize); err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The CSV upload is invalid or exceeds the 5 MB limit.",
		)
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, fileHeader, err := r.FormFile("file")
	if err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"A Games CSV file is required.",
		)
		return
	}
	defer file.Close()

	if err := validateCSVFile(fileHeader); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	csvReader := csv.NewReader(file)
	csvReader.FieldsPerRecord = -1
	csvReader.TrimLeadingSpace = true

	header, err := csvReader.Read()
	if err == io.EOF {
		writeJSONError(w, http.StatusBadRequest, "The CSV file is empty.")
		return
	}
	if err != nil {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"Unable to read the CSV header: "+err.Error(),
		)
		return
	}

	if err := validateGamesCSVHeader(header); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	rows := make([]GamePreviewRow, 0)
	type gameImportKey struct {
		GameId      int64
		Association string
	}

	gamesInFile := make(map[gameImportKey]int)

	csvRowNumber := 1
	seenDateTimes := make(map[string]bool)

	for {
		record, readErr := csvReader.Read()
		if readErr == io.EOF {
			break
		}

		csvRowNumber++

		if readErr == nil && isBlankCSVRecord(record) {
			continue
		}

		if len(rows) >= maxCSVRows {
			writeJSONError(
				w,
				http.StatusBadRequest,
				fmt.Sprintf(
					"The CSV file contains more than %d data rows.",
					maxCSVRows,
				),
			)
			return
		}

		if readErr != nil {
			rows = append(rows, GamePreviewRow{
				RowNumber: csvRowNumber,
				Valid:     false,
				Data:      GameImportData{},
				Errors: []string{
					"Unable to parse CSV row: " + readErr.Error(),
				},
			})

			// Stop because malformed CSV may prevent reliable parsing.
			break
		}

		// Map official1..official10 to the sport's active roles.
		previewRow := buildGamePreviewRow(
			csvRowNumber,
			record,
			tId,
			seenDateTimes,
		)

		gameId := previewRow.Data.GameId

		if gameId != 0 {
			key := gameImportKey{
				GameId:      gameId,
				Association: previewRow.Data.Association,
			}

			if previousRow, found := gamesInFile[key]; found {
				previewRow.Errors = append(
					previewRow.Errors,
					fmt.Sprintf(
						"Duplicate game ID %d for association %q in CSV file; "+
							"first appeared on row %d",
						gameId,
						previewRow.Data.Association,
						previousRow,
					),
				)
			} else {
				gamesInFile[key] = csvRowNumber
			}
		}

		previewRow.Valid = len(previewRow.Errors) == 0
		rows = append(rows, previewRow)
	}

	if len(rows) == 0 {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The CSV file does not contain any games.",
		)
		return
	}

	// Check database duplicates for rows that passed initial validation.
	// Lookup failures become row errors instead of ending the preview.
	for i := range rows {
		if !rows[i].Valid {
			continue
		}

		exists, err := gc.Exists(
			rows[i].Data.Association,
			utils.ConvertInt64ToStr(rows[i].Data.GameId),
			tId,
		)
		if err != nil {
			log.Printf(
				"PreviewGamesImportHandler: duplicate lookup failed "+
					"for tenant %s, game %d: %v",
				tId,
				rows[i].Data.GameId,
				err,
			)

			rows[i].Errors = append(
				rows[i].Errors,
				"Unable to check whether the game already exists.",
			)
			rows[i].Valid = false
			continue
		}

		if exists {
			rows[i].Errors = append(
				rows[i].Errors,
				"Game already exists",
			)
			rows[i].Valid = false
		}
	}

	validRows := 0
	invalidRows := 0

	for _, row := range rows {
		if row.Valid {
			validRows++
		} else {
			invalidRows++
		}
	}

	previewToken, err := generatePreviewToken()
	if err != nil {
		log.Printf(
			"PreviewGamesImportHandler: unable to generate preview token: %v",
			err,
		)
		writeJSONError(
			w,
			http.StatusInternalServerError,
			"Unable to create the import preview.",
		)
		return
	}

	now := time.Now()

	preview := GamesImportPreview{
		Token:     previewToken,
		TenantID:  tId,
		Rows:      rows,
		CreatedAt: now,
		ExpiresAt: now.Add(previewExpiration),
	}

	saveGamesPreview(preview)
	removeExpiredGamesPreviews()

	response := GamesPreviewResponse{
		PreviewToken: previewToken,
		TotalRows:    len(rows),
		ValidRows:    validRows,
		InvalidRows:  invalidRows,
		Rows:         rows,
	}

	writeJSON(w, http.StatusOK, response)
}

func PreviewOfficialsImportHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	/* Limit the complete request body. The additional 1 MB allows room for the multipart boundary and HTTP form metadata. */

	r.Body = http.MaxBytesReader(w, r.Body, maxCSVSize+(oneMB))

	if err := r.ParseMultipartForm(maxCSVSize); err != nil {
		writeJSONError(w, http.StatusBadRequest, "The CSV upload is invalid or exceeds the 5 MB limit.")
		return
	}

	file, fileHeader, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "An Officials CSV file is required.")
		return
	}

	defer file.Close()

	if err := validateCSVFile(fileHeader); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	csvReader := csv.NewReader(file)

	/* Allow variable-length records so we can report a useful row-level error instead of stopping immediately. */
	csvReader.FieldsPerRecord = -1

	/* This trims spaces that appear outside quoted CSV values. For example: John, Smith is treated similarly to: John,Smith */
	csvReader.TrimLeadingSpace = true

	header, err := csvReader.Read()
	if err == io.EOF {
		writeJSONError(w, http.StatusBadRequest, "The CSV file is empty.")
		return
	}

	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "Unable to read the CSV header: "+err.Error())
		return
	}

	if err := validateOfficialsCSVHeader(header); err != nil {
		writeJSONError(w, http.StatusBadRequest, err.Error())
		return
	}

	csvReader.FieldsPerRecord = len(header)
	associationsByCode := make(map[string]primitive.ObjectID)
	if len(header) == 6 {
		associations, err := ac.GetAssociationsDirectory(tId)
		if err != nil {
			writeJSONError(w, http.StatusInternalServerError, "Unable to load associations.")
			return
		}
		for _, association := range associations {
			if !association.ObjectID.IsZero() {
				associationsByCode[association.Id] = association.ObjectID
			}
		}
	}
	rows := make([]OfficialPreviewRow, 0)

	/* Used to detect duplicates inside the uploaded CSV file. */
	namesInFile := make(map[string]int)
	csvRowNumber := 1

	for {
		record, readErr := csvReader.Read()

		if readErr == io.EOF {
			break
		}

		csvRowNumber++
		if len(rows) >= maxCSVRows {
			writeJSONError(w, http.StatusBadRequest, fmt.Sprintf("The CSV file contains more than %d data rows.", maxCSVRows))
			return
		}

		if readErr != nil {
			rows = append(
				rows,
				OfficialPreviewRow{
					RowNumber: csvRowNumber,
					Valid:     false,
					Data:      OfficialImportData{},
					Errors: []string{
						"Unable to parse CSV row: " + readErr.Error(),
					},
				},
			)
			/* Some CSV syntax errors leave the reader unable to continue reliably. Stop after recording the error. */
			break
		}

		if isBlankCSVRecord(record) {
			continue
		}

		previewRow := buildOfficialPreviewRow(
			csvRowNumber,
			record,
		)

		if value := strings.TrimSpace(previewRow.Data.Associations); value != "" {
			records, err := csv.NewReader(strings.NewReader(value)).ReadAll()
			if err != nil || len(records) != 1 {
				previewRow.Errors = append(previewRow.Errors, "Invalid list of association codes.")
			} else {
				for _, value := range records[0] {
					code := strings.TrimSpace(value)
					id, found := associationsByCode[code]
					if !found {
						previewRow.Errors = append(previewRow.Errors, fmt.Sprintf("Unknown association code: %s", code))
						continue
					}
					previewRow.Data.AssociationIDs = append(previewRow.Data.AssociationIDs, id)
				}
			}
			previewRow.Valid = len(previewRow.Errors) == 0
		}

		nameKey := normalizeOfficialName(
			previewRow.Data.FirstName,
			previewRow.Data.LastName,
		)

		if nameKey != "|" {
			if previousRow, found := namesInFile[nameKey]; found {
				previewRow.Errors = append(
					previewRow.Errors,
					fmt.Sprintf(
						"Duplicate official in CSV file; first appeared on row %d",
						previousRow,
					),
				)
			} else {
				namesInFile[nameKey] = csvRowNumber
			}
		}

		previewRow.Valid = len(previewRow.Errors) == 0

		rows = append(rows, previewRow)
	}

	if len(rows) == 0 {
		writeJSONError(
			w,
			http.StatusBadRequest,
			"The CSV file does not contain any officials.",
		)
		return
	}
	/* Check MongoDB for officials that already exist. This only runs for rows that passed the basic CSV validation. */

	for i := range rows {
		if !rows[i].Valid {
			continue
		}

		name := rows[i].Data.FirstName + " " + rows[i].Data.LastName

		exists, err := oc.Exists(name, tId)

		if err != nil {
			log.Printf(
				"PreviewOfficialsImportHandler: duplicate lookup failed for tenant %s, official %s %s: %v",
				tId,
				rows[i].Data.FirstName,
				rows[i].Data.LastName,
				err,
			)
			writeJSONError(
				w,
				http.StatusInternalServerError,
				"Unable to validate officials against the database.",
			)
			return
		}

		if exists {
			rows[i].Errors = append(
				rows[i].Errors,
				"Official already exists",
			)
			rows[i].Valid = false
		}
	}

	validRows := 0
	invalidRows := 0

	for _, row := range rows {
		if row.Valid {
			validRows++
		} else {
			invalidRows++
		}
	}

	previewToken, err := generatePreviewToken()
	if err != nil {
		log.Printf(
			"PreviewOfficialsImportHandler: unable to generate preview token: %v",
			err,
		)
		writeJSONError(
			w,
			http.StatusInternalServerError,
			"Unable to create the import preview.",
		)
		return
	}

	now := time.Now()
	preview := OfficialsImportPreview{
		Token:     previewToken,
		TenantID:  tId,
		Rows:      rows,
		CreatedAt: now,
		ExpiresAt: now.Add(previewExpiration),
	}

	saveOfficialsPreview(preview)
	removeExpiredOfficialsPreviews()

	response := OfficialsPreviewResponse{
		PreviewToken: previewToken,
		TotalRows:    len(rows),
		ValidRows:    validRows,
		InvalidRows:  invalidRows,
		Rows:         rows,
	}

	writeJSON(w, http.StatusOK, response)
}

func GetExpenseTypes(w http.ResponseWriter, r *http.Request) {

	LogVisitor(r)

	expenseTypes := database.GetExpenseTypes()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(expenseTypes)

}

func GetStatusTypes(w http.ResponseWriter, r *http.Request) {

	LogVisitor(r)

	expenseTypes := database.GetStatusTypes()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(expenseTypes)

}
func GetOfficialsHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)

	officials, err := oc.GetOfficialsNames(tId)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(officials)
}

func GetIpAddress(r *http.Request) string {

	//
	// Get Cloudfare Connecting IP Address
	//
	ip := r.Header.Get("CF-Connecting-IP")
	if ip != "" {
		return "CF-Connecting-IP " + ip
	}

	//
	// Get the real IP Address that was proxied
	//
	realIpAddr := r.Header.Get("X-Forwarded-For")

	if realIpAddr != "" {
		return "X-Forwarded-For " + realIpAddr
	}

	//
	// Get the original IP Address
	//
	originalIpAddr := r.Header.Get("X-Real-IP")

	if originalIpAddr != "" {
		return "X-Real-IP " + originalIpAddr
	}

	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		return "Host " + host
	}

	return "RemoteAddr " + r.RemoteAddr

}

func LogVisitor(r *http.Request) {

	remoteIpAddr := GetIpAddress(r)
	method := r.Method
	path := r.URL.Path
	url := r.URL.String()
	userAgent := r.UserAgent()
	referer := r.Referer()
	host := r.Host

	protocol := "HTTP"
	if r.TLS != nil {
		protocol = "HTTPS"
	} else {
		protocol = r.Header.Get("X-Forwarded-Proto")
	}

	username := "anonymous"

	session, err := database.GetSession(r)
	if err == nil {
		username = session.Username
	}

	log.Printf(
		"User=%s IP=%s Method=%s Path=%s URL=%s Host=%s Protocol=%s UserAgent=%q Referer=%q",
		username,
		remoteIpAddr,
		method,
		path,
		url,
		host,
		protocol,
		userAgent,
		referer,
	)
}

//
// Obsolete:  Use the new Generate Report Functions instead.
//
// }
// }
// }
// }
// }

// }

func GenerateGameReport(
	w http.ResponseWriter,
	r *http.Request,
) {
	fmt.Println("GenerateGameReport is called")
	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	tId, err := getTenantId(r)
	if err != nil {
		http.Error(
			w,
			"Invalid tenant ID",
			http.StatusBadRequest,
		)
		return
	}

	/*
		A request such as:

		/api/game-report?
			association=MSO&
			association=GOLLC&
			status=Pending&
			status=Completed

		produces:

		associations = []string{"MSO", "GOLLC"}
		statuses     = []string{"Pending", "Completed"}
	*/
	query := r.URL.Query()

	associations := query["association"]
	statuses := query["status"]
	home := strings.TrimSpace(r.URL.Query().Get("home"))
	visitor := strings.TrimSpace(r.URL.Query().Get("visitor"))
	sites := r.URL.Query()["site"]
	levels := r.URL.Query()["level"]
	sports := r.URL.Query()["sport"]
	assignors := r.URL.Query()["assignor"]
	officials := r.URL.Query()["official"]
	ecos := r.URL.Query()["eco"]
	taxyear := r.URL.Query().Get("taxYear")

	bDate, eDate, err := utils.FormatDateFilter(r.URL.Query().Get("begindate"), r.URL.Query().Get("enddate"))
	if err != nil {
		fmt.Println(err)
	}

	fmt.Println("Begin Date:", bDate, "End Date:", eDate)

	filter := model.GameFilter{
		TenantId:    tId,
		Association: associations,
		Status:      statuses,
		Home:        home,
		Visitor:     visitor,
		Site:        sites,
		Level:       levels,
		Sport:       sports,
		Assignor:    assignors,
		Official:    officials,
		ECO:         ecos,
		BeginDate:   bDate,
		EndDate:     eDate,
		TaxYear:     taxyear,
	}

	fmt.Printf(
		"Game report filters — Associations: %v, Statuses: %v\n",
		associations,
		statuses,
	)

	gameReports, err := database.GetGameReport(filter)
	if err != nil {
		fmt.Printf(
			"GenerateGameReport failed: %v\n",
			err,
		)

		http.Error(
			w,
			"Unable to generate game report",
			http.StatusInternalServerError,
		)
		return
	}

	fmt.Println(
		"===== Game Report Returned",
		gameReports,
		"=====",
	)

	w.Header().Set(
		"Content-Type",
		"application/json",
	)

	if err := json.NewEncoder(w).Encode(gameReports); err != nil {
		fmt.Printf(
			"GenerateGameReport JSON encoding failed: %v\n",
			err,
		)
	}
}

func GenerateAccountsReceivableReport(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("GenerateAccountsReceivableReport is called")
	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Supports:
	// ?association=MSO
	// ?association=MSO&association=GOLLC
	associations := r.URL.Query()["association"]

	acctsRecvReports, err :=
		database.GetAccountsReceivableReport(tId, associations)
	if err != nil {
		fmt.Printf(
			"GenerateAccountsReceivableReport failed: %v\n",
			err,
		)

		http.Error(
			w,
			"Unable to generate financial report",
			http.StatusInternalServerError,
		)
		return
	}

	fmt.Println("===== Accounts Receivable Reports Returned", acctsRecvReports, "=====")
	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(acctsRecvReports); err != nil {
		fmt.Printf(
			"GenerateAccountsReceivableReport JSON encoding failed: %v\n",
			err,
		)
		return
	}
}

func GenerateRevenueReport(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("GenerateReconciliationReport is called")
	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Supports:
	// ?association=MSO
	// ?association=MSO&association=GOLLC
	associations := r.URL.Query()["association"]
	taxYear := r.URL.Query().Get("taxYear")

	revenueReports, err :=
		database.GetRevenueReports(tId, associations, taxYear)
	if err != nil {
		fmt.Printf(
			"GenerateRevenueReport failed: %v\n",
			err,
		)

		http.Error(
			w,
			"Unable to generate revenue report",
			http.StatusInternalServerError,
		)
		return
	}

	fmt.Println("===== Revenue Reports Returned", revenueReports, "=====")
	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(revenueReports); err != nil {
		fmt.Printf(
			"GenerateRevenueReport JSON encoding failed: %v\n",
			err,
		)
		return
	}
}

func GenerateReconciliationReport(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("GenerateReconciliationReport is called")
	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Supports:
	// ?association=MSO
	// ?association=MSO&association=GOLLC
	associations := r.URL.Query()["association"]
	taxYear := r.URL.Query().Get("taxYear")

	acctsRecvReports, err :=
		database.GetReconciliationReports(tId, associations, taxYear)
	if err != nil {
		fmt.Printf(
			"GenerateReconciliationReport failed: %v\n",
			err,
		)

		http.Error(
			w,
			"Unable to generate reconciliation report",
			http.StatusInternalServerError,
		)
		return
	}

	fmt.Println("===== Reconciliation Reports Returned", acctsRecvReports, "=====")
	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(acctsRecvReports); err != nil {
		fmt.Printf(
			"GenerateReconciliationReport JSON encoding failed: %v\n",
			err,
		)
		return
	}
}

func GenerateFinancialReport(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("GenerateFinancialReport is called")
	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Supports:
	// ?association=MSO
	// ?association=MSO&association=GOLLC
	associations := r.URL.Query()["association"]
	taxyear := r.URL.Query().Get("taxYear")

	financialReports, err :=
		database.GetFinancialReports(tId, associations, taxyear)
	if err != nil {
		fmt.Printf(
			"GenerateFinancialReport failed: %v\n",
			err,
		)

		http.Error(
			w,
			"Unable to generate financial report",
			http.StatusInternalServerError,
		)
		return
	}

	fmt.Println("===== Financial Reports Returned", financialReports, "=====")
	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(financialReports); err != nil {
		fmt.Printf(
			"GenerateFinancialReport JSON encoding failed: %v\n",
			err,
		)
		return
	}
}

func Generate1099Report(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("Generate1099Report is called")
	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Supports:
	// ?association=MSO
	// ?association=MSO&association=GOLLC
	associations := r.URL.Query()["association"]
	taxyear := r.URL.Query().Get("taxYear")

	expenseReports, err :=
		database.Get1099Reports(tId, associations, taxyear)
	if err != nil {
		fmt.Printf(
			"Generate1099Report failed: %v\n",
			err,
		)

		http.Error(
			w,
			"Unable to generate 1099 report",
			http.StatusInternalServerError,
		)
		return
	}

	fmt.Println("===== 1099 Reports Returned", expenseReports, "=====")
	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(expenseReports); err != nil {
		fmt.Printf(
			"Generate1099Report JSON encoding failed: %v\n",
			err,
		)
		return
	}
}

func GenerateExpenseReport(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("GenerateExpenseReport is called")
	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	// Supports:
	// ?association=MSO
	// ?association=MSO&association=GOLLC
	associations := r.URL.Query()["association"]
	taxyear := r.URL.Query().Get("taxYear")

	expenseReports, err :=
		database.GetExpenseReports(tId, associations, taxyear)
	if err != nil {
		fmt.Printf(
			"GenerateExpenseReport failed: %v\n",
			err,
		)

		http.Error(
			w,
			"Unable to generate expense report",
			http.StatusInternalServerError,
		)
		return
	}

	fmt.Println("===== Expense Reports Returned", expenseReports, "=====")
	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(expenseReports); err != nil {
		fmt.Printf(
			"GenerateExpenseReport JSON encoding failed: %v\n",
			err,
		)
		return
	}
}

// GenerateReport keeps the retired endpoint explicit for old bookmarks.
func GenerateReport(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "This report endpoint has been retired; use /reports_v2.", http.StatusGone)
}

func UpdateGame(w http.ResponseWriter, r *http.Request) {

	tId, err := getTenantId(r)
	if err != nil || tId == "" || tId == "na" {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	var game Game
	var singleGameDesc model.GameDescriptor = model.GameDescriptor{}

	fmt.Println("##### UpdateGame Enpoint Called #####")

	err = json.NewDecoder(r.Body).Decode(&game)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	if utf8.RuneCountInString(game.Notes) > MaxNotesLength {
		http.Error(w, fmt.Sprintf("Notes cannot exceed %d characters.", MaxNotesLength), http.StatusBadRequest)
		return
	}

	if game.Version == "" {
		http.Error(w, database.ErrConflict.Error(), http.StatusConflict)
		return
	}

	if game.Status == "Cancelled" {
		fmt.Println("UpdateGame: Game Status Cancelled.  Setting fees to zero.")
		game.GameFee = float64(0)
		game.TravelPay = float64(0)
		game.AssignorFee = float64(0)
	}

	singleGameDesc = GameDocToGameDescr(game)
	if game.Status == "Delete" {
		fmt.Println("UpdateGame: Game Status Delete.  Deleting game.")
		if err := gc.DeleteWithContext(r.Context(), singleGameDesc.Association, singleGameDesc.GameId, tId, game.Version); err != nil {
			if writeConflict(w, err) {
				return
			}
			http.Error(w, "Unable to delete game", 500)
		}
		return
	}

	existingGame, err := gc.Get(game.Association, strconv.Itoa(game.GameId), tId)
	if err != nil {
		http.Error(w, "Unable to validate the existing game's catalog selections", http.StatusBadRequest)
		return
	}
	if err := validateGameCatalogSelections(tId, game, &existingGame); err != nil {
		http.Error(w, "Invalid Game: "+err.Error(), http.StatusBadRequest)
		return
	}

	err = api.ValidateGameDescriptor(
		r.Context(),
		singleGameDesc,
		false,
		tId,
	)

	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(
			w,
			"Invalid Game: "+err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	err = database.UpdateOneGameDoc(
		r.Context(),
		singleGameDesc,
		database.Database,
		"games",
		tId,
	)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		log.Printf("game update failed: category=%s", database.SafeErrorCategory(err))
		http.Error(
			w,
			"Unable to update game",
			http.StatusInternalServerError,
		)
		return
	}

	recordUserAction(r, tId)
	w.WriteHeader(http.StatusOK)
}

func SaveGame(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	var game Game
	var gameDesc []model.GameDescriptor
	var singleGameDesc model.GameDescriptor = model.GameDescriptor{}

	fmt.Println("##### SaveGame Enpoint Called #####")

	err = json.NewDecoder(r.Body).Decode(&game)
	if err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	if utf8.RuneCountInString(game.Notes) > MaxNotesLength {
		http.Error(w, fmt.Sprintf("Notes cannot exceed %d characters.", MaxNotesLength), http.StatusBadRequest)
		return
	}

	if game.Status == "Cancelled" {
		fmt.Println("UpdateGame: Game Status Cancelled.  Setting fees to zero.")
		game.GameFee = float64(0)
		game.TravelPay = float64(0)
		game.AssignorFee = float64(0)
	}

	singleGameDesc = GameDocToGameDescr(game)

	if game.Status == "Delete" {
		fmt.Println("UpdateGame: Game Status Delete.  Deleting game.")
		if err := gc.DeleteWithContext(r.Context(), singleGameDesc.Association, singleGameDesc.GameId, tId, game.Version); err != nil {
			if writeConflict(w, err) {
				return
			}
			http.Error(w, "Unable to delete game", 500)
		}
		return
	}

	var gDoc model.GameDoc = model.GameDoc{}

	gDoc.GameId = int64(game.GameId)
	gDoc.Association = game.Association
	gDoc.TenantId = tId

	checkForDup := true
	if err := validateGameCatalogSelections(tId, game, nil); err != nil {
		http.Error(w, "Invalid Game: "+err.Error(), http.StatusBadRequest)
		return
	}
	err = api.ValidateGameDescriptor(context.TODO(), singleGameDesc, checkForDup, tId)
	if err != nil {
		fmt.Println(err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	gameExists, err := database.GameExists(gDoc)

	if err != nil {
		fmt.Println(err)
		return
	}

	//
	// We shouldn't update game if it already exists.  We should return an error to the user.
	//

	if gameExists {
		http.Error(w, "Game already exists", http.StatusBadRequest)
		return
	}

	gameDesc = append(gameDesc, singleGameDesc)
	if database.InsertGameDocs(r.Context(), gameDesc, database.Database, "games", tId) > 0 {
		recordUserAction(r, tId)
	}

}

func UpdateGameStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusUnauthorized)
		return
	}

	LogVisitor(r)

	var request GameStatusUpdate

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&request); err != nil {
		http.Error(w, "Invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		http.Error(w, "Provide one JSON object", http.StatusBadRequest)
		return
	}

	request.Status = strings.TrimSpace(request.Status)

	if request.Status == "Delete" {
		http.Error(
			w,
			"Use the game deletion endpoint to delete games.",
			http.StatusBadRequest,
		)
		return
	}

	if !database.ValidStatus(request.Status) {
		http.Error(w, "Invalid game status", http.StatusBadRequest)
		return
	}

	if len(request.Games) == 0 {
		http.Error(w, "At least one game is required", http.StatusBadRequest)
		return
	}

	// Validate the complete request before updating any records.
	uniqueGames := make([]GameStatusTarget, 0, len(request.Games))
	seen := make(map[GameStatusTarget]bool)

	for _, game := range request.Games {
		game.Association = strings.TrimSpace(game.Association)

		if game.Version == "" {
			http.Error(w, database.ErrConflict.Error(), http.StatusConflict)
			return
		}
		if game.GameId <= 0 || game.Association == "" {
			http.Error(
				w,
				"Each game requires a positive game ID and an association.",
				http.StatusBadRequest,
			)
			return
		}

		if !seen[game] {
			seen[game] = true
			uniqueGames = append(uniqueGames, game)
		}
	}

	if gc.Coll == nil {
		http.Error(
			w,
			"Games collection is not available",
			http.StatusInternalServerError,
		)
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	trace := database.NewWriteTrace(ctx, "games.status.update", gc.Coll.Name(), tId, "", "", map[string]any{
		"status": request.Status, "gameCount": int64(len(uniqueGames)),
	})
	updated := 0
	failures := make([]string, 0)
	writeErrors := make([]error, 0)

	for _, game := range uniqueGames {
		filter := bson.M{
			"gameId":      game.GameId,
			"association": game.Association,
			"tenantId":    tId,
			// Check this during the write so Paid games cannot be changed.
			"status": bson.M{"$ne": "Paid"},
		}

		fields := bson.M{
			"status": request.Status,
		}

		if request.Status == "Cancelled" {
			fields["gameFee"] = int64(0)
			fields["travelPay"] = int64(0)
			fields["assignorFee"] = int64(0)
		}

		conditional, err := database.ConditionalFilter(ctx, gc.Coll, filter, game.Version)
		if err != nil {
			writeErrors = append(writeErrors, err)
			failures = append(failures, fmt.Sprintf("%s game %d: %v", game.Association, game.GameId, err))
			continue
		}
		filter = conditional
		result, err := gc.Coll.UpdateOne(
			ctx,
			filter,
			bson.M{"$set": fields},
		)

		if err != nil {
			log.Printf("game status update failed: category=%s", database.SafeErrorCategory(err))
			writeErrors = append(writeErrors, err)

			failures = append(failures, fmt.Sprintf(
				"%s game %d: database update failed",
				game.Association,
				game.GameId,
			))
			continue
		}

		if result.MatchedCount == 0 {
			writeErrors = append(writeErrors, database.ErrConflict)
			failures = append(failures, fmt.Sprintf(
				"%s game %d: game changed, was removed, or is already Paid; refresh before trying again",
				game.Association,
				game.GameId,
			))
			continue
		}

		// An already-matching status is also a successful request.
		updated++
		trace.Event(database.LogLevelInfo, "game.status.updated", "Game status updated", map[string]any{
			"gameId": game.GameId, "association": game.Association, "status": request.Status,
		})
	}

	if len(failures) > 0 {
		outcome := "failed"
		if updated > 0 {
			outcome = "partial"
		}
		trace.Failure(errors.Join(writeErrors...), map[string]any{
			"matchedCount": int64(updated), "partial": updated > 0,
		}, outcome)
		http.Error(
			w,
			fmt.Sprintf(
				"%d of %d games updated. %s",
				updated,
				len(uniqueGames),
				strings.Join(failures, "; "),
			),
			http.StatusConflict,
		)
		return
	}

	trace.Success(map[string]any{"matchedCount": int64(updated)}, nil)
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	fmt.Fprintf(w, "%d game statuses updated successfully.", updated)
}

func CreatePayment(
	w http.ResponseWriter,
	r *http.Request,
) {
	var payment Payment

	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	err = json.NewDecoder(r.Body).Decode(&payment)
	if err != nil {
		fmt.Println("Invalid JSON. Error:", err)
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	if payment.TaxYear < utils.MinTaxYear || payment.TaxYear > utils.MaxTaxYear {
		http.Error(
			w,
			fmt.Sprintf("Tax Year must be between %d and %d.", utils.MinTaxYear, utils.MaxTaxYear),
			http.StatusBadRequest,
		)
		return
	}

	singlePayment := PaymentDocToPaymentDescr(payment)
	singlePayment.TaxYear = strconv.Itoa(payment.TaxYear)

	paymentDescr := []model.PaymentDescriptor{
		singlePayment,
	}

	fmt.Println("Payment Descr:", singlePayment)

	totalAdded, totalErrors, totalUpdatedToPaid, insertErrors :=
		database.InsertPaymentDocs(
			r.Context(),
			paymentDescr,
			database.Database,
			"payments",
			tId,
		)

	errorMessages := make([]string, 0, len(insertErrors))

	for _, insertError := range insertErrors {
		errorMessages = append(
			errorMessages,
			insertError.Error(),
		)
	}

	response := map[string]interface{}{
		"totalAdded":         totalAdded,
		"totalErrors":        totalErrors,
		"totalUpdatedToPaid": totalUpdatedToPaid,
		"errors":             errorMessages,
	}

	w.Header().Set("Content-Type", "application/json")

	if totalAdded > 0 {
		recordUserAction(r, tId)
	}
	if totalErrors > 0 {
		w.WriteHeader(http.StatusInternalServerError)
	} else {
		w.WriteHeader(http.StatusCreated)
	}

	if err := json.NewEncoder(w).Encode(response); err != nil {
		fmt.Println(
			"Unable to encode payment response. Error:",
			err,
		)
	}
}

func UpdatePayment(
	w http.ResponseWriter,
	r *http.Request,
) {
	var payment Payment

	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	err = json.NewDecoder(r.Body).Decode(&payment)
	if err != nil {
		fmt.Println("Invalid JSON. Error:", err)
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	if payment.TaxYear < utils.MinTaxYear || payment.TaxYear > utils.MaxTaxYear {
		http.Error(
			w,
			fmt.Sprintf("Tax Year must be between %d and %d.", utils.MinTaxYear, utils.MaxTaxYear),
			http.StatusBadRequest,
		)
		return
	}

	singlePayment := PaymentDocToPaymentDescr(payment)
	singlePayment.TaxYear = strconv.Itoa(payment.TaxYear)

	if err := database.MutatePayment(r.Context(), tId, payment.PaymentId, payment.Association, payment.Version, &singlePayment); err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	recordUserAction(r, tId)
	writeJSON(w, http.StatusOK, map[string]interface{}{"totalUpdated": 1, "totalErrors": 0, "errors": []string{}})
}

func DeletePayment(w http.ResponseWriter, r *http.Request) {

	paymentID := strings.TrimSpace(
		r.URL.Query().Get("paymentId"),
	)

	if paymentID == "" {
		http.Error(
			w,
			"paymentId is required",
			http.StatusBadRequest,
		)
		return
	}

	association := strings.TrimSpace(
		r.URL.Query().Get("association"),
	)

	if association == "" {
		http.Error(
			w,
			"association is required",
			http.StatusBadRequest,
		)
		return
	}

	tid, err := getTenantId(r)
	if err != nil {
		http.Error(
			w,
			"Failed to retrieve tenant ID",
			http.StatusInternalServerError,
		)
		return
	}

	err = database.MutatePayment(r.Context(), tid, paymentID, association, requestVersion(r), nil)
	if writeConflict(w, err) {
		return
	}
	if err != nil {
		http.Error(
			w,
			"Failed to delete payment",
			http.StatusInternalServerError,
		)
		return
	}

	w.Header().Set("Content-Type", "text/plain")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("Payment deleted successfully"))
}

func ParseGameIds(value string) ([]int64, error) {
	value = strings.TrimSpace(value)

	if value == "" {
		return nil, nil
	}

	gameIds := make([]int64, 0)
	seen := make(map[int64]struct{})

	parts := strings.Split(value, ",")

	for _, part := range parts {
		part = strings.TrimSpace(part)

		if part == "" {
			return nil, fmt.Errorf(
				"game IDs cannot contain empty values",
			)
		}

		/*
			A hyphen indicates a range, such as 1992-1996.
		*/
		if strings.Contains(part, "-") {
			rangeParts := strings.Split(part, "-")

			if len(rangeParts) != 2 {
				return nil, fmt.Errorf(
					"invalid game ID range %q",
					part,
				)
			}

			firstId, err := strconv.ParseInt(
				strings.TrimSpace(rangeParts[0]),
				10,
				64,
			)
			if err != nil || firstId <= 0 {
				return nil, fmt.Errorf(
					"invalid starting game ID in range %q",
					part,
				)
			}

			lastId, err := strconv.ParseInt(
				strings.TrimSpace(rangeParts[1]),
				10,
				64,
			)
			if err != nil || lastId <= 0 {
				return nil, fmt.Errorf(
					"invalid ending game ID in range %q",
					part,
				)
			}

			if firstId > lastId {
				return nil, fmt.Errorf(
					"game ID range %q must be in ascending order",
					part,
				)
			}

			for gameId := firstId; gameId <= lastId; gameId++ {
				if _, exists := seen[gameId]; exists {
					continue
				}

				seen[gameId] = struct{}{}
				gameIds = append(gameIds, gameId)
			}

			continue
		}

		gameId, err := strconv.ParseInt(
			part,
			10,
			64,
		)
		if err != nil || gameId <= 0 {
			return nil, fmt.Errorf(
				"invalid game ID %q",
				part,
			)
		}

		if _, exists := seen[gameId]; exists {
			continue
		}

		seen[gameId] = struct{}{}
		gameIds = append(gameIds, gameId)
	}

	return gameIds, nil
}

func LoadPaymentRegistry(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	paymentId := strings.TrimSpace(r.URL.Query().Get("paymentId"))
	date := strings.TrimSpace(r.URL.Query().Get("date"))
	taxYear := strings.TrimSpace(r.URL.Query().Get("taxYear"))

	// A blank tax year includes all years.
	if taxYear != "" {
		year, err := strconv.Atoi(taxYear)
		if err != nil || year < utils.MinTaxYear || year > utils.MaxTaxYear {
			http.Error(
				w,
				fmt.Sprintf("Tax Year must be between %d and %d, or blank for all years.", utils.MinTaxYear, utils.MaxTaxYear),
				http.StatusBadRequest,
			)
			return
		}
	}

	if date != "" {
		parsedDate, err := time.Parse("2006-01-02", date)
		if err != nil {
			http.Error(
				w,
				"Date must be a valid date.",
				http.StatusBadRequest,
			)
			return
		}

		date = fmt.Sprintf(
			"%d/%d/%d",
			int(parsedDate.Month()),
			parsedDate.Day(),
			parsedDate.Year(),
		)
	}

	association := strings.TrimSpace(r.URL.Query().Get("association"))
	amountText := strings.TrimSpace(r.URL.Query().Get("amount"))
	gameIdsText := strings.TrimSpace(r.URL.Query().Get("gameIdFilter"))

	gameIds, err := ParseGameIds(gameIdsText)
	if err != nil {
		http.Error(
			w,
			err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	var amount int64

	if amountText != "" {
		parsedAmount, err := strconv.ParseFloat(amountText, 64)
		if err != nil {
			http.Error(
				w,
				"Amount must be a valid dollar amount.",
				http.StatusBadRequest,
			)
			return
		}

		if parsedAmount < 0 {
			http.Error(
				w,
				"Amount cannot be negative.",
				http.StatusBadRequest,
			)
			return
		}

		amount = int64(math.Round(parsedAmount * 100))
	}

	registryFilter := model.PaymentRegistryFilter{
		PaymentId:   paymentId,
		Date:        date,
		Association: association,
		Amount:      amount,
		GameIds:     gameIds,
		TenantId:    tId,
		TaxYear:     taxYear,
	}

	fmt.Println("Payment Filter:", registryFilter)
	payments, err := database.GetPaymentRegistry(registryFilter)
	fmt.Println("Payments:", payments, " Error:", err)
	if err != nil {
		http.Error(
			w,
			err.Error(),
			http.StatusInternalServerError,
		)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	if err := json.NewEncoder(w).Encode(payments); err != nil {
		fmt.Println(
			"Failed to encode payment registry response:",
			err,
		)
	}
}

func LoadExpenseRegistry(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	expenseId := strings.TrimSpace(
		r.URL.Query().Get("expenseId"),
	)

	expenseType := strings.TrimSpace(
		r.URL.Query().Get("expenseType"),
	)

	date := strings.TrimSpace(
		r.URL.Query().Get("date"),
	)

	if date != "" {
		parsedDate, err := time.Parse(
			"2006-01-02",
			date,
		)
		if err != nil {
			http.Error(
				w,
				"Date must be a valid date.",
				http.StatusBadRequest,
			)
			return
		}

		date = fmt.Sprintf(
			"%d/%d/%d",
			int(parsedDate.Month()),
			parsedDate.Day(),
			parsedDate.Year(),
		)
	}

	association := strings.TrimSpace(
		r.URL.Query().Get("association"),
	)

	taxYear := strings.TrimSpace(
		r.URL.Query().Get("taxYear"),
	)

	description := strings.TrimSpace(
		r.URL.Query().Get("description"),
	)

	amountText := strings.TrimSpace(
		r.URL.Query().Get("amount"),
	)

	var amount int64

	if amountText != "" {
		parsedAmount, err := strconv.ParseFloat(
			amountText,
			64,
		)

		if err != nil {
			http.Error(
				w,
				"Amount must be a valid dollar amount.",
				http.StatusBadRequest,
			)
			return
		}

		if parsedAmount < 0 {
			http.Error(
				w,
				"Amount cannot be negative.",
				http.StatusBadRequest,
			)
			return
		}

		amount = int64(math.Round(parsedAmount * 100))
	}

	expenseFilter := model.ExpenseRegistryFilter{
		ExpenseId:   expenseId,
		Date:        date,
		Association: association,
		Type:        expenseType,
		Amount:      amount,
		Description: description,
		TenantId:    tId,
		TaxYear:     taxYear,
	}

	fmt.Println("Expense Filter:", expenseFilter)
	expenses, err := database.GetExpenseRegistry(expenseFilter)
	fmt.Println("Expenses:", expenses, " Error:", err)
	if err != nil {
		http.Error(
			w,
			err.Error(),
			http.StatusInternalServerError,
		)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	if err := json.NewEncoder(w).Encode(expenses); err != nil {
		fmt.Println(
			"Failed to encode expense registry response:",
			err,
		)
	}

}

func ValidateLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}

	var user model.User

	username := strings.ToLower(strings.TrimSpace(r.FormValue("username")))
	password := r.FormValue("password")

	usersCollection := database.Client.
		Database(database.GetMongoDbName()).
		Collection("users")

	err := usersCollection.FindOne(
		r.Context(),
		bson.M{"username": username},
	).Decode(&user)

	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	err = bcrypt.CompareHashAndPassword(
		[]byte(user.PasswordHash),
		[]byte(password),
	)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	if user.EmailVerified != nil && !*user.EmailVerified {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]string{"code": "EMAIL_NOT_VERIFIED", "message": "Confirm your email address before signing in."})
		return
	}

	if err := createWebSession(w, r, user, false); err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

func createWebSession(w http.ResponseWriter, r *http.Request, user model.User, secure bool) error {
	timeout, err := database.SessionIdleTimeout(r.Context())
	if err != nil {
		log.Printf("Unable to resolve web session idle timeout: %v", err)
		return err
	}
	sessionID := uuid.New().String()
	now := time.Now()

	session := model.Session{
		Client:            "web",
		SessionID:         sessionID,
		TargetID:          uuid.New().String(),
		Username:          user.Username,
		TenantID:          user.TenantID,
		ExpiresAt:         now.Add(timeout),
		CreatedAt:         now,
		LastActivityAt:    now,
		IdleTimeoutMillis: timeout.Milliseconds(),
		Role:              user.Role,
	}

	sessions := database.Client.Database(database.GetMongoDbName()).Collection("sessions")
	trace := database.NewWriteTrace(r.Context(), "session.create", sessions.Name(), user.TenantID, "", sessionID, nil)
	result, err := sessions.InsertOne(r.Context(), session)

	if err != nil {
		trace.Failure(err, nil, "failed")
		return err
	}
	trace.Success(nil, result.InsertedID)
	recordUserActivity(r.Context(), user.TenantID, user.Username, now, true)

	http.SetCookie(w, &http.Cookie{
		Name:     "rl_session",
		Value:    sessionID,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})

	return nil
}

func UpdateAssociation(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	var assocJson database.AssociationJson

	err = json.NewDecoder(r.Body).Decode(&assocJson)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "invalid JSON", http.StatusBadRequest)

		return
	}

	if assocJson.AssignorContacts == nil {
		http.Error(w, "Assignor contacts must be an array", http.StatusBadRequest)
		return
	}
	assocJson.AssignorContacts, err = database.NormalizeAssignorContacts(assocJson.AssignorContacts)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	err = ac.UpdateWithContext(r.Context(), ac.ConvAssocJsonToAssoc(assocJson), tId)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		fmt.Println("Failed to update association")
		http.Error(w, "Failed to update association", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte("Association updated successfully"))

}

func CreateAssociation(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	var assocJson database.AssociationJson

	err = json.NewDecoder(r.Body).Decode(&assocJson)
	if err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)

		return
	}

	err = ac.AddWithContext(r.Context(), ac.ConvAssocJsonToAssoc(assocJson), tId)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	fmt.Fprint(w, "Association added successfully.")
}

func CreateSite(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	var siteJson database.SiteJson

	err = json.NewDecoder(r.Body).Decode(&siteJson)
	if err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	err = sc.AddWithContext(r.Context(), sc.ConvJsonToSite(siteJson), tId)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	fmt.Fprint(w, "Site saved successfully.")
}

type CreateAssignorRequest struct {
	Association string `json:"association"`
	Name        string `json:"name"`
}

func CreateAssignor(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	var request CreateAssignorRequest
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}
	if err := ac.AddAssignorWithContext(r.Context(), request.Name, tenantID, request.Association); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{"message": "Assignor added successfully."})
}

func UpdateSite(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	var siteJson database.SiteJson

	err = json.NewDecoder(r.Body).Decode(&siteJson)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	if len(strings.TrimSpace(siteJson.Address)) > 250 {
		http.Error(w, "Site address cannot exceed 250 characters", http.StatusBadRequest)
		return
	}
	if siteJson.Street != nil && len(strings.TrimSpace(*siteJson.Street)) > 250 ||
		siteJson.City != nil && len(strings.TrimSpace(*siteJson.City)) > 100 ||
		siteJson.State != nil && len(strings.TrimSpace(*siteJson.State)) > 50 ||
		siteJson.Zip != nil && len(strings.TrimSpace(*siteJson.Zip)) > 20 {
		http.Error(w, "Site address fields exceed their maximum length", http.StatusBadRequest)
		return
	}

	err = sc.UpdateWithContext(r.Context(), sc.ConvJsonToSite(siteJson), tId)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		fmt.Println("Failed to update site")
		http.Error(w, "Failed to update site", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte("Site updated successfully"))
}

func UpdateOfficial(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)

	fmt.Println("Updating Official")
	var officialJson database.OfficialJson
	err = json.NewDecoder(r.Body).Decode(&officialJson)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	fmt.Println("Official JSON:", officialJson)

	err = oc.UpdateWithContext(r.Context(), tId, oc.ConvJsonToOfficial(officialJson))
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		fmt.Println("Failed to update official")
		http.Error(w, "Failed to update official", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte("Official updated successfully"))
}

func CreateOfficial(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)

	fmt.Println("Adding Official")

	var officialJson database.OfficialJson
	err = json.NewDecoder(r.Body).Decode(&officialJson)
	if err != nil {
		http.Error(w, "invalid JSON", http.StatusBadRequest)
		return
	}

	err = oc.AddWithContext(r.Context(), oc.ConvJsonToOfficial(officialJson), tId)
	if err != nil {
		fmt.Println("Failed to create official:", err)
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusCreated)
	fmt.Fprint(w, "Official created successfully")
}

type DeleteExpenseRequest struct {
	Version     string `json:"version"`
	ExpenseId   string `json:"expenseId"`
	Association string `json:"association"`
}

func DeleteExpenseHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)

	if r.Method != http.MethodDelete {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	var request DeleteExpenseRequest

	err = json.NewDecoder(r.Body).Decode(&request)
	if err != nil && !errors.Is(err, io.EOF) {
		http.Error(
			w,
			"Invalid delete expense request",
			http.StatusBadRequest,
		)
		return
	}

	// Fall back to URL parameters when no JSON value was provided.
	if strings.TrimSpace(request.ExpenseId) == "" {
		request.ExpenseId = r.URL.Query().Get("expenseId")
	}

	if strings.TrimSpace(request.Association) == "" {
		request.Association = r.URL.Query().Get("association")
	}

	request.ExpenseId = strings.TrimSpace(request.ExpenseId)
	request.Association = strings.TrimSpace(request.Association)
	tId = strings.TrimSpace(tId)

	fmt.Printf(
		"===== Attempting to delete Expense Id %s "+
			"for Association %s and tenant id %s =====\n",
		request.ExpenseId,
		request.Association,
		tId,
	)

	if request.ExpenseId == "" {
		http.Error(
			w,
			"Delete failed: expense ID is required",
			http.StatusBadRequest,
		)
		return
	}

	if request.Association == "" {
		http.Error(
			w,
			"Delete failed: association is required",
			http.StatusBadRequest,
		)
		return
	}

	err = ec.DeleteWithContext(
		r.Context(),
		request.ExpenseId,
		request.Association,
		tId,
		request.Version,
	)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(
			w,
			"Delete failed: "+err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	w.WriteHeader(http.StatusOK)

	fmt.Fprintf(
		w,
		"Expense %s deleted successfully.",
		request.ExpenseId,
	)
}

func UpdateExpense(w http.ResponseWriter, r *http.Request) {
	tenantId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)

	if r.Method != http.MethodPut {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	expenseId := strings.TrimSpace(
		r.URL.Query().Get("expenseId"),
	)

	association := strings.TrimSpace(
		r.URL.Query().Get("association"),
	)

	if expenseId == "" {
		http.Error(
			w,
			"Expense ID is required",
			http.StatusBadRequest,
		)
		return
	}

	if association == "" {
		http.Error(
			w,
			"Association is required",
			http.StatusBadRequest,
		)
		return
	}

	var expenseJSON database.ExpenseJson

	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()

	if err := decoder.Decode(&expenseJSON); err != nil {
		fmt.Println("JSON error:", err)

		http.Error(
			w,
			"Invalid JSON: "+err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	fmt.Printf(
		"Updating Expense ID %s for Association %s and Tenant ID %s\n",
		expenseId,
		association,
		tenantId,
	)

	expense := ec.ConvJsonToExpense(expenseJSON)

	err = ec.UpdateWithContext(
		r.Context(),
		expense,
		expenseId,
		association,
		tenantId,
	)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		fmt.Println("Failed to update expense:", err)

		// If Update returns a typed or sentinel not-found error,
		// this can instead return http.StatusNotFound.
		http.Error(
			w,
			err.Error(),
			http.StatusInternalServerError,
		)
		return
	}

	w.Header().Set(
		"Content-Type",
		"text/plain; charset=utf-8",
	)

	w.WriteHeader(http.StatusOK)

	_, _ = w.Write(
		[]byte("Expense updated successfully"),
	)
}

func CreateExpense(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	var expenseJson database.ExpenseJson

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "Unable to read request body", http.StatusBadRequest)
		return
	}

	fmt.Println("Request Body:")
	fmt.Println(string(body))

	if err := json.Unmarshal(body, &expenseJson); err != nil {
		fmt.Println("JSON error:", err)
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	err = ec.AddWithContext(r.Context(), ec.ConvJsonToExpense(expenseJson), tId)
	if err != nil {
		fmt.Println("Failed to create expense")
		http.Error(w, "Failed to create expense", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "text/plain")
	w.Write([]byte("Expense added successfully"))
}

func DeleteAssociation(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	fmt.Println("DeleteAssociation called")

	if r.Method != http.MethodDelete {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	assocId := r.PathValue("assocId")

	err = ac.DeleteWithContext(r.Context(), assocId, tId, requestVersion(r))

	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w,
			fmt.Sprintf("Delete failed: %v", err),
			http.StatusNotFound,
		)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func DeleteGame(w http.ResponseWriter, r *http.Request) {

	var err error

	LogVisitor(r)
	if r.Method != http.MethodDelete {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	tId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	association := r.PathValue("association")
	gameId := r.PathValue("gameId")

	fmt.Println("Deleting Game", gameId, "for association", association)

	err = gc.DeleteWithContext(r.Context(), association, gameId, tId, requestVersion(r))

	if err != nil {
		if writeConflict(w, err) {
			return
		}
		fmt.Println("Delete failed", err)
		http.Error(w,
			fmt.Sprintf("Delete failed: %v", err),
			http.StatusNotFound,
		)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func DeleteOfficial(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	if r.Method != http.MethodDelete {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	firstname := r.PathValue("firstName")
	lastname := r.PathValue("lastName")

	fmt.Println("Deleting Official", firstname, lastname)

	err = oc.DeleteWithContext(r.Context(), firstname, lastname, tId, requestVersion(r))

	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w,
			fmt.Sprintf("Delete failed: %v", err),
			http.StatusNotFound,
		)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func OfficialsDetailHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	if r.Method != http.MethodGet {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	officialId := r.PathValue("officialId")

	fmt.Println("Retrieving Official Details for official id", officialId)
	id, err := utils.ConvertStrToInt64(officialId)

	if err != nil {
		http.Error(w, "Invalid request data", http.StatusBadRequest)
		return
	}
	official, err := oc.GetById(id, tId)

	if err != nil {
		http.Error(w, "Invalid request data", http.StatusBadRequest)
		return
	}

	officialDetails := model.OfficialDetailsView{
		OfficialId: official.Id,
		Name:       official.FirstName + " " + official.LastName,
		Phone:      official.Phone,
		Email:      official.Email,
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	err = json.NewEncoder(w).Encode(officialDetails)
	if err != nil {
		http.Error(
			w,
			"Unable to encode official details",
			http.StatusInternalServerError,
		)
		return
	}

}

func DeleteSite(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	if r.Method != http.MethodDelete {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}

	siteId := r.PathValue("siteId")

	fmt.Println("Deleting Site", siteId)

	err = sc.DeleteWithContext(r.Context(), siteId, tId, requestVersion(r))

	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(w,
			fmt.Sprintf("Delete failed: %v", err),
			http.StatusNotFound,
		)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func GetOfficial(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	official, err := oc.Get(r.PathValue("firstName"), r.PathValue("lastName"), tId)
	if err != nil {
		http.Error(w, "Official not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(official)
}

func GetSingleAssociation(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	assoc, err := ac.Get(r.PathValue("assocId"), tId)
	if err != nil {
		http.Error(w, "Association not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(assoc)
}

func LoadSportsSupportedHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	sports, err := uc.GetSportsSupported(tId)
	if err != nil {
		http.Error(w, "Failed to retrieve sports supported", http.StatusInternalServerError)
		return
	}
	activeSports, err := spc.GetSports(true)
	if err != nil {
		http.Error(w, "Failed to validate the active sport catalog", http.StatusInternalServerError)
		return
	}
	active := make(map[string]struct{}, len(activeSports))
	for _, sport := range activeSports {
		active[sport.Name] = struct{}{}
	}
	eligible := make([]string, 0, len(sports))
	for _, sport := range sports {
		if _, ok := active[sport]; ok {
			eligible = append(eligible, sport)
		}
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(eligible)
}

func SaveSportsSupportedHandler(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)

	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var sports []string

	if err := json.NewDecoder(r.Body).Decode(&sports); err != nil {
		http.Error(w, "Invalid sports array", http.StatusBadRequest)
		return
	}

	if sports == nil {
		http.Error(w, "A sports array is required", http.StatusBadRequest)
		return
	}

	activeSports, err := spc.GetSports(true)
	if err != nil {
		http.Error(w, "Unable to validate active sports", http.StatusInternalServerError)
		return
	}
	active := make(map[string]struct{}, len(activeSports))
	for _, sport := range activeSports {
		active[sport.Name] = struct{}{}
	}
	seen := make(map[string]struct{}, len(sports))
	for i := range sports {
		sports[i] = strings.TrimSpace(sports[i])
		if sports[i] == "" {
			http.Error(w, "Sport names cannot be empty", http.StatusBadRequest)
			return
		}
		if _, ok := active[sports[i]]; !ok {
			http.Error(w, fmt.Sprintf("Sport %q is not active in the shared catalog", sports[i]), http.StatusBadRequest)
			return
		}
		if _, duplicate := seen[sports[i]]; duplicate {
			http.Error(w, fmt.Sprintf("Sport %q was selected more than once", sports[i]), http.StatusBadRequest)
			return
		}
		seen[sports[i]] = struct{}{}
	}

	if err := uc.SetSportsSupportedWithContext(r.Context(), tId, sports); err != nil {
		http.Error(
			w,
			"Failed to save supported sports",
			http.StatusInternalServerError,
		)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{
		"message": "Supported sports saved.",
	})
}

func ActivateSupportedSportHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantID, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}
	var request struct {
		Sport string `json:"sport"`
	}
	if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
		http.Error(w, "Invalid sport data", http.StatusBadRequest)
		return
	}
	if err := uc.EnableSportSupportedWithContext(r.Context(), tenantID, request.Sport); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	json.NewEncoder(w).Encode(map[string]string{"message": "Sport activated for this account."})
}

func GetSingleSite(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	LogVisitor(r)
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	site, err := sc.Get(r.PathValue("siteId"), tId)
	if err != nil {
		http.Error(w, "Site not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(site)
}

func GetSingleGame(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")

	LogVisitor(r)

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	tId, err := getTenantId(r)
	if err != nil {
		http.Error(
			w,
			"Invalid tenant ID",
			http.StatusBadRequest,
		)
		return
	}

	association := r.PathValue("association")
	gameID := r.PathValue("gameid")

	game, err := database.GetGameByGameIdAndAssoc(association, gameID, tId)
	if err != nil {
		http.Error(w, "Game not found", http.StatusNotFound)
		return
	}

	w.Header().Set("Content-Type", "application/json")

	json.NewEncoder(w).Encode(game)

}

func GetPendingGamesCount(w http.ResponseWriter, r *http.Request) {
	tId, err := getTenantId(r)
	if err != nil {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	fmt.Println("GetPendingGamesCount has been called")

	w.Header().Set("Content-Type", "application/json")

	// Use your application's tenant ID.

	_, todaysCount, err := gc.GetTodaysPendingGames(tId)

	if err != nil {
		http.Error(
			w,
			`{"success":false,"message":"Failed to retrieve today's pending games"}`,
			http.StatusInternalServerError,
		)
		return
	}

	_, tomorrowsCount, err := gc.GetTomorrowsPendingGames(tId)

	if err != nil {
		http.Error(
			w,
			`{"success":false,"message":"Failed to retrieve tomorrow's pending games"}`,
			http.StatusInternalServerError,
		)
		return
	}

	_, sevenDayCount, err := gc.Get7DayPendingGames(tId)

	if err != nil {
		http.Error(
			w,
			`{"success":false,"message":"Failed to retrieve next 7 day's pending games"}`,
			http.StatusInternalServerError,
		)
		return
	}

	response := struct {
		Success        bool `json:"success"`
		TodaysCount    int  `json:"todaysCount"`
		TomorrowsCount int  `json:"tomorrowsCount"`
		SevenDayCount  int  `json:"sevenDayCount"`
	}{
		Success:        true,
		TodaysCount:    todaysCount,
		TomorrowsCount: tomorrowsCount,
		SevenDayCount:  sevenDayCount,
	}

	fmt.Println("Response Success:", response.Success, "Todays Count:", response.TodaysCount, "Tomorrows Count:", response.TomorrowsCount, "Seven Day Count:", response.SevenDayCount)
	if err := json.NewEncoder(w).Encode(response); err != nil {
		fmt.Printf("Failed to encode pending game count: %v\n", err)
	}
}

func SortGamesByDateTime(games []model.HtmlResponse) ([]model.HtmlResponse, error) {

	const dateTimeLayout = "1/2/2006 3:04 PM"

	// Copy the slice so the original order is unchanged.
	sortedGames := append([]model.HtmlResponse(nil), games...)

	dateTimes := make(map[int64]time.Time, len(sortedGames))

	for _, game := range sortedGames {
		dateTimeValue := game.Date + " " + game.Time

		parsedDateTime, err := time.Parse(
			dateTimeLayout,
			dateTimeValue,
		)
		if err != nil {
			return nil, fmt.Errorf(
				"invalid date/time for game %d (%q): %w",
				game.GameId,
				dateTimeValue,
				err,
			)
		}

		dateTimes[game.GameId] = parsedDateTime
	}

	sort.SliceStable(
		sortedGames,
		func(i, j int) bool {
			firstDateTime := dateTimes[sortedGames[i].GameId]
			secondDateTime := dateTimes[sortedGames[j].GameId]

			if firstDateTime.Equal(secondDateTime) {
				return sortedGames[i].GameId < sortedGames[j].GameId
			}

			return firstDateTime.Before(secondDateTime)
		},
	)

	return sortedGames, nil
}

func GetGames(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	LogVisitor(r)

	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	type dashboardGameView struct {
		model.GameView
		Officials        []model.GameOfficialDoc `json:"Officials"`
		AssignorPhone    string                  `json:"AssignorPhone,omitempty"`
		AssignorHasEmail bool                    `json:"AssignorHasEmail,omitempty"`
	}

	var games []model.HtmlResponse
	gameViews := make([]dashboardGameView, 0)
	gameFilter := model.GameFilter{}

	var totals reports.AssocGameTotalsMap
	totals.Init()

	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	tId, err := getTenantId(r)
	if err != nil || tId == "" || tId == "na" {
		http.Error(w, "Invalid tenant ID", http.StatusBadRequest)
		return
	}

	query := r.URL.Query()

	cleanValues := func(values []string) []string {
		result := make([]string, 0, len(values))
		for _, value := range values {
			value = strings.TrimSpace(value)
			if value != "" {
				result = append(result, value)
			}
		}
		return result
	}

	statuses := cleanValues(query["status"])
	associations := cleanValues(query["association"])
	sports := cleanValues(query["sport"])
	levels := cleanValues(query["level"])
	sites := cleanValues(query["site"])
	ecos := cleanValues(query["eco"])
	assignors := cleanValues(query["assignor"])
	officials := cleanValues(query["official"])

	begindate := strings.TrimSpace(query.Get("begindate"))
	enddate := strings.TrimSpace(query.Get("enddate"))
	gameId := strings.TrimSpace(query.Get("gameId"))
	home := query.Get("home")
	visitor := query.Get("visitor")

	taxYear := strings.TrimSpace(query.Get("taxYear"))

	if taxYear != "" {
		valid := len(taxYear) == 4

		for _, digit := range taxYear {
			if digit < '0' || digit > '9' {
				valid = false
				break
			}
		}

		if !valid || taxYear < fmt.Sprintf("%d", utils.MinTaxYear) || taxYear > fmt.Sprintf("%d", utils.MaxTaxYear) {
			http.Error(
				w,
				fmt.Sprintf("Tax Year must be a four-digit year between %d and %d.", utils.MinTaxYear, utils.MaxTaxYear),
				http.StatusBadRequest,
			)
			return
		}
	}

	// Convert "today" to the date format expected by FormatDateFilter.
	if begindate == "today" || enddate == "today" {
		location, err := time.LoadLocation("America/New_York")
		if err != nil {
			http.Error(w, "Unable to determine today's date", http.StatusInternalServerError)
			return
		}

		today := time.Now().In(location).Format("2006-01-02")

		if begindate == "today" {
			begindate = today
			if enddate == "" {
				enddate = today
			}
		}

		if enddate == "today" {
			enddate = today
		}
	}

	for i, status := range statuses {
		runes := []rune(status)
		runes[0] = unicode.ToUpper(runes[0])
		statuses[i] = string(runes)
	}

	bDate, eDate, err := utils.FormatDateFilter(begindate, enddate)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if gameId != "" {
		gameFilter.GameId, err = utils.ConvertGameIdStrToInt(gameId)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}
	gameFilter.Date = &model.Date{From: bDate, To: eDate}
	gameFilter.TenantId = tId
	gameFilter.Home = home
	gameFilter.Visitor = visitor
	mongoDbFilter := database.BuildMongoGameFilter(gameFilter)

	if taxYear != "" {
		mongoDbFilter["taxYear"] = taxYear
	}

	if len(statuses) > 0 {
		mongoDbFilter["status"] = bson.M{"$in": statuses}
	}

	if len(associations) > 0 {
		mongoDbFilter["association"] = bson.M{"$in": associations}
	}

	if len(sports) > 0 {
		mongoDbFilter["sport"] = bson.M{"$in": sports}
	}

	if len(levels) > 0 {
		mongoDbFilter["level"] = bson.M{"$in": levels}
	}

	extraConditions := bson.A{}

	if len(officials) > 0 {
		extraConditions = append(extraConditions, bson.M{
			"officials": bson.M{
				"$elemMatch": bson.M{
					"name":  bson.M{"$in": officials},
					"title": bson.M{"$ne": "ECO"},
				},
			},
		})
	}

	if len(ecos) > 0 {
		extraConditions = append(extraConditions, bson.M{
			"officials": bson.M{
				"$elemMatch": bson.M{
					"title": "ECO",
					"name":  bson.M{"$in": ecos},
				},
			},
		})
	}

	if len(assignors) > 0 {
		mongoDbFilter["assignor"] = bson.M{"$in": assignors}
	}

	if len(sites) > 0 {
		mongoDbFilter["site"] = bson.M{"$in": sites}
	}

	if len(extraConditions) > 0 {
		conditions := bson.A{mongoDbFilter}
		conditions = append(conditions, extraConditions...)
		mongoDbFilter = bson.M{"$and": conditions}
	}

	coll := database.Client.
		Database(database.Database).
		Collection("games")

	opts := options.Find().SetSort(bson.D{
		{Key: "gameDateTime", Value: 1},
	})

	cursor, err := coll.Find(ctx, mongoDbFilter, opts)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer cursor.Close(ctx)

	if err := cursor.All(ctx, &games); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	if len(games) == 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)

		if err := json.NewEncoder(w).Encode(map[string]string{
			"message": "No games were found matching your search criteria.",
		}); err != nil {
			log.Printf("Unable to return empty dashboard response: %v", err)
		}
		return
	}

	sortedGames, err := SortGamesByDateTime(games)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	siteNames := make([]string, 0)
	seenSiteNames := make(map[string]struct{})
	for _, game := range sortedGames {
		if game.Site == "" {
			continue
		}
		if _, seen := seenSiteNames[game.Site]; !seen {
			siteNames = append(siteNames, game.Site)
			seenSiteNames[game.Site] = struct{}{}
		}
	}
	siteAddresses := make(map[string]string, len(siteNames))
	if len(siteNames) > 0 {
		siteCursor, findErr := database.Client.Database(database.Database).Collection("sites").Find(
			ctx,
			bson.M{"tenantId": tId, "name": bson.M{"$in": siteNames}},
			options.Find().SetProjection(bson.M{"_id": 0, "name": 1, "address": 1, "street": 1, "city": 1, "state": 1, "zip": 1}),
		)
		if findErr != nil {
			log.Printf("GetGames: unable to load site addresses: %v", findErr)
		} else {
			for siteCursor.Next(ctx) {
				var site struct {
					Name    string `bson:"name"`
					Address string `bson:"address"`
					Street  string `bson:"street"`
					City    string `bson:"city"`
					State   string `bson:"state"`
					Zip     string `bson:"zip"`
				}
				if err := siteCursor.Decode(&site); err != nil {
					log.Printf("GetGames: unable to read a site address: %v", err)
					continue
				}
				siteAddresses[site.Name] = siteMapQuery(site.Street, site.City, site.State, site.Zip, site.Address)
			}
			if err := siteCursor.Err(); err != nil {
				log.Printf("GetGames: error reading site addresses: %v", err)
			}
			siteCursor.Close(ctx)
		}
	}

	assignorContacts := loadDashboardAssignorContacts(ctx, tId, sortedGames)

	for _, game := range sortedGames {
		gameRec := model.GameDescriptor{
			GameFee:     utils.ConvertInt64ToAmtStr(game.GameFee),
			NumOfGames:  utils.ConvertInt64ToStr(game.NumOfGames),
			TravelPay:   utils.ConvertInt64ToAmtStr(game.TravelPay),
			AssignorFee: utils.ConvertInt64ToAmtStr(game.AssignorFee),
		}

		gameFee := utils.CalculateGameFee(gameRec)

		totals.Update(
			game.Association,
			game.Status,
			game.NumOfGames,
			gameFee,
		)

		view := model.GameView{
			Version:     game.Version,
			GameId:      game.GameId,
			Time:        game.Time,
			Sport:       game.Sport,
			Site:        game.Site,
			SiteAddress: siteAddresses[game.Site],
			Field:       game.Field,
			NumOfGames:  game.NumOfGames,
			Level:       game.Level,
			Home:        game.Home,
			Visitor:     game.Visitor,
			Status:      game.Status,
			Association: game.Association,
			Assignor:    game.Assignor,
			TaxYear:     game.TaxYear,
			Notes:       game.Notes,
		}

		view.GameFee = fmt.Sprintf("$%.2f", float64(gameFee)/100)
		view.TotalEarnings = utils.ConvertInt64ToAmtStr(gameFee)
		view.Date = fmt.Sprintf(
			"%s (%s)",
			game.Date,
			utils.DayOfWeekAbbreviation(game.Date),
		)

		assignments := make(
			[]model.GameOfficialDoc,
			len(game.Officials),
		)
		copy(assignments, game.Officials)

		for i := range assignments {
			assignment := &assignments[i]
			assignment.Name = strings.TrimSpace(assignment.Name)

			if assignment.Name == "" {
				if assignment.OfficialId != "" {
					assignment.Name = "Official " + assignment.OfficialId
				} else {
					assignment.Name = "Unassigned"
				}
			}
		}

		sort.SliceStable(assignments, func(i, j int) bool {
			return assignments[i].DisplayOrder < assignments[j].DisplayOrder
		})

		assignor := assignorContacts[game.Association].assignorFor(game.Assignor)
		gameViews = append(gameViews, dashboardGameView{
			GameView:         view,
			Officials:        assignments,
			AssignorPhone:    assignor.Phone,
			AssignorHasEmail: assignor.Email != nil && validGameEmailAddress(*assignor.Email) != "",
		})
	}

	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(gameViews); err != nil {
		log.Printf("Unable to return dashboard games: %v", err)
	}
}

func isAuthenticated(r *http.Request) bool {
	_, authenticated := authenticatedSession(r)
	return authenticated
}

func authenticatedSession(r *http.Request) (model.Session, bool) {
	cookie, err := r.Cookie("rl_session")
	if err != nil {
		return model.Session{}, false
	}

	sessionID := cookie.Value

	collection := database.Client.
		Database(database.GetMongoDbName()).
		Collection("sessions")

	var session model.Session

	filter := database.WebSessionFilter(sessionID)
	filter["expiresAt"] = bson.M{"$gt": time.Now()}
	err = collection.FindOne(r.Context(), filter).
		Decode(&session)

	return session, err == nil
}

func authRequired(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {

		if r.URL.Path == "/login" || r.URL.Path == "/api/login" {
			next(w, r)
			return
		}

		session, err := database.TouchWebSession(r)
		if err != nil {
			if strings.HasPrefix(r.URL.Path, "/api/") {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			http.Redirect(w, r, "/login", http.StatusSeeOther)
			return
		}

		ctx := database.WithStructuredLogContext(r.Context(), "", session.SessionID)
		ctx = context.WithValue(ctx, authenticatedTenantContextKey{}, session.TenantID)
		ctx = context.WithValue(ctx, authenticatedUsernameKey{}, session.Username)
		next(w, r.WithContext(ctx))
	}
}

func Logout(w http.ResponseWriter, r *http.Request) {

	cookie, err := r.Cookie("rl_session")
	if err == nil {
		sessions := database.Client.Database(database.GetMongoDbName()).Collection("sessions")
		tenantID, _ := getTenantId(r)
		trace := database.NewWriteTrace(r.Context(), "session.logout", sessions.Name(), tenantID, "", cookie.Value, nil)
		result, deleteErr := sessions.DeleteOne(r.Context(), database.WebSessionFilter(cookie.Value))
		if deleteErr != nil {
			trace.Failure(deleteErr, nil, "failed")
		} else if result.DeletedCount == 0 {
			trace.Complete(map[string]any{"deletedCount": result.DeletedCount}, nil, "unmatched")
		} else {
			trace.Success(map[string]any{"deletedCount": result.DeletedCount}, nil)
		}
	}

	http.SetCookie(w, &http.Cookie{
		Name:     "rl_session",
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
	})

	w.WriteHeader(http.StatusOK)
}

func EmailReport(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(status int, message string) {
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	// Read the tenant from this request's session, never the global development tenant.
	session, err := database.GetSession(r)
	if err != nil || session == nil || session.TenantID == "" || session.TenantID == "na" {
		fail(http.StatusUnauthorized, "Please sign in again")
		return
	}
	if session.Role == "readonly" {
		fail(http.StatusForbidden, "Readonly users cannot email reports")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128*1024)
	defer r.Body.Close()
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var request database.EmailReportRequest
	if err := decoder.Decode(&request); err != nil {
		fail(http.StatusBadRequest, "Invalid report email request")
		return
	}
	var extra interface{}
	if err := decoder.Decode(&extra); err != io.EOF {
		fail(http.StatusBadRequest, "Request must contain one JSON object")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	emailID, err := database.EmailReport(ctx, session.TenantID, request)
	if err != nil {
		switch {
		case errors.Is(err, database.ErrInvalidEmailReport):
			fail(http.StatusBadRequest, err.Error())
		case errors.Is(err, database.ErrNoEmailReportData):
			fail(http.StatusBadRequest, "No records matched the selected report filters")
		default:
			log.Printf("EmailReport failed: %v", err)
			fail(http.StatusBadGateway, "Unable to email the report. Check the server log for details. A timeout can occur after acceptance; check Resend before retrying.")
		}
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]string{
		"message": "Report submitted to Resend successfully. Delivery may take a moment.",
		"emailId": emailID,
	})
}

// OfficialRolesHandler supplies the shared role catalog to customer pages.
// Role administration is implemented only by the separate monitor service.
func OfficialRolesHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	response, err := database.GetOfficialRoles(r.URL.Query().Get("sport"))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(response); err != nil {
		fmt.Printf("Unable to return official roles: %v\n", err)
	}
}

func CreateAccount(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		json.NewEncoder(w).Encode(map[string]string{
			"message": "method not allowed",
		})
		return
	}

	var req model.UserRequest

	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{
			"message": "invalid request",
		})
		return
	}

	maxUserAccountsString := strings.TrimSpace(
		os.Getenv("MAX_USER_ACCOUNTS"),
	)

	if maxUserAccountsString == "" {
		maxUserAccountsString = "10"
	}

	maxUserAccounts, err := strconv.ParseInt(
		maxUserAccountsString,
		10,
		64,
	)
	if err != nil || maxUserAccounts < 0 {
		log.Printf(
			"Invalid MAX_USER_ACCOUNTS value: %q",
			maxUserAccountsString,
		)

		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{
			"message": "account creation is not configured correctly",
		})
		return
	}

	currentUserAccounts, err := uc.GetNumOfUserAccounts()
	if err != nil {
		log.Printf("Could not count user accounts: %v", err)

		w.WriteHeader(http.StatusInternalServerError)
		json.NewEncoder(w).Encode(map[string]string{
			"message": "could not create account",
		})
		return
	}

	if maxUserAccounts > 0 { // 0 means unlimited
		if currentUserAccounts >= maxUserAccounts {
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]string{
				"message": "the maximum number of user accounts has been reached",
			})
			return
		}
	}

	if len(req.Password) < 8 || len(req.Password) > 72 {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"message": "Password must be 8 to 72 bytes."})
		return
	}
	if err := handlers.VerificationConfigured(); err != nil {
		log.Printf("Account verification configuration: %v", err)
		w.WriteHeader(http.StatusServiceUnavailable)
		json.NewEncoder(w).Encode(map[string]string{"message": "Account registration is temporarily unavailable."})
		return
	}
	tenantID, err := uc.Add(r.Context(), req)
	if err != nil {
		switch {
		case errors.Is(err, database.ErrUserAlreadyExists):
			w.WriteHeader(http.StatusConflict)
			json.NewEncoder(w).Encode(map[string]string{
				"message": "username already exists",
			})

		case errors.Is(err, database.ErrInvalidEmail):
			w.WriteHeader(http.StatusBadRequest)
			json.NewEncoder(w).Encode(map[string]string{
				"message": "username must be a valid email address",
			})

		default:
			log.Printf("Could not create user account: %v", err)

			w.WriteHeader(http.StatusInternalServerError)
			json.NewEncoder(w).Encode(map[string]string{
				"message": "could not create account",
			})
		}

		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := handlers.SendAccountVerification(ctx, strings.ToLower(strings.TrimSpace(req.Username)), tenantID); err != nil {
		log.Printf("Account confirmation email failed: %v", err)
		w.WriteHeader(http.StatusAccepted)
		json.NewEncoder(w).Encode(map[string]string{"message": "Account created but the confirmation email could not be sent. Use Resend confirmation email on the login page after one minute.", "status": "verification_email_failed"})
		return
	}
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(map[string]string{
		"message":  "Check your email to activate your account.",
		"status":   "verification_required",
		"tenantId": tenantID,
	})
}

func DelLevel(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodDelete {
		w.Header().Set("Allow", http.MethodDelete)

		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	tenantID, err := getTenantId(r)

	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(
			w,
			"Unable to determine tenant ID",
			http.StatusUnauthorized,
		)
		return
	}

	levelID := strings.TrimSpace(
		r.URL.Query().Get("id"),
	)

	if levelID == "" {
		http.Error(
			w,
			"Level ID is required",
			http.StatusBadRequest,
		)
		return
	}

	if err := lc.DeleteWithContext(r.Context(), levelID, tenantID, requestVersion(r)); err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(
			w,
			err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	w.Header().Set(
		"Content-Type",
		"application/json",
	)

	w.WriteHeader(http.StatusOK)

	if err := json.NewEncoder(w).Encode(
		map[string]string{
			"message": fmt.Sprintf(
				"Level %q deleted successfully",
				levelID,
			),
		},
	); err != nil {
		fmt.Printf(
			"Unable to encode delete level response: %v\n",
			err,
		)
	}
}

func AddLevel(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	tenantId, err := getTenantId(r)

	if err != nil {
		http.Error(
			w,
			"Unable to determine tenant ID",
			http.StatusUnauthorized,
		)
		return
	}

	var level database.Level

	if err := json.NewDecoder(r.Body).Decode(&level); err != nil {
		http.Error(
			w,
			"Invalid level data",
			http.StatusBadRequest,
		)
		return
	}

	supported, err := uc.IsSportSupported(tenantId, strings.TrimSpace(level.Sport))
	if err != nil {
		http.Error(w, "Unable to validate the selected sport", http.StatusInternalServerError)
		return
	}
	if !supported {
		http.Error(w, "Select a sport activated for this account before adding a level", http.StatusBadRequest)
		return
	}

	if err := lc.AddWithContext(r.Context(), level, tenantId); err != nil {
		http.Error(
			w,
			err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	levels, err := lc.GetLevels(tenantId, false, level.Sport)
	if err != nil {
		http.Error(w, "Level was added but could not be reloaded for activation", http.StatusInternalServerError)
		return
	}
	for _, created := range levels {
		if created.Name == strings.TrimSpace(level.Name) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			if err := json.NewEncoder(w).Encode(created); err != nil {
				fmt.Printf("Unable to encode created level: %v\n", err)
			}
			return
		}
	}

	http.Error(w, "Level was added but could not be found for activation", http.StatusInternalServerError)
}

func ActivateLevel(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	tenantId, err := getTenantId(r)

	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(
			w,
			"Unable to determine tenant ID",
			http.StatusUnauthorized,
		)
		return
	}

	var level database.Level

	if err := json.NewDecoder(r.Body).Decode(&level); err != nil {
		http.Error(
			w,
			"Invalid level data",
			http.StatusBadRequest,
		)
		return
	}

	levels, err := lc.GetLevels(tenantId, false, "")
	if err != nil {
		http.Error(w, "Unable to validate the level", http.StatusInternalServerError)
		return
	}
	var ownedLevel *database.Level
	for i := range levels {
		if levels[i].ID == strings.TrimSpace(level.ID) {
			ownedLevel = &levels[i]
			break
		}
	}
	if ownedLevel == nil {
		http.Error(w, "Level not found in this account", http.StatusNotFound)
		return
	}
	supported, err := uc.IsSportSupported(tenantId, ownedLevel.Sport)
	if err != nil {
		http.Error(w, "Unable to validate the selected sport", http.StatusInternalServerError)
		return
	}
	if !supported {
		http.Error(w, "Activate this level's sport for the account before activating the level", http.StatusBadRequest)
		return
	}
	activeSports, err := spc.GetSports(true)
	if err != nil {
		http.Error(w, "Unable to validate the active sport catalog", http.StatusInternalServerError)
		return
	}
	sportActive := false
	for _, sport := range activeSports {
		if sport.Name == ownedLevel.Sport {
			sportActive = true
			break
		}
	}
	if !sportActive {
		http.Error(w, fmt.Sprintf("Sport %q is inactive; activate it before activating this level", ownedLevel.Sport), http.StatusBadRequest)
		return
	}
	ownedLevel.Version = level.Version

	if err := lc.ActivateWithContext(r.Context(), *ownedLevel, tenantId); err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(
			w,
			err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Level activated successfully.",
	})
}

func DeactivateLevel(w http.ResponseWriter, r *http.Request) {

	if r.Method != http.MethodPost {
		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
		return
	}

	tenantId, err := getTenantId(r)

	if err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(
			w,
			"Unable to determine tenant ID",
			http.StatusUnauthorized,
		)
		return
	}

	var level database.Level

	if err := json.NewDecoder(r.Body).Decode(&level); err != nil {
		http.Error(
			w,
			"Invalid level data",
			http.StatusBadRequest,
		)
		return
	}

	if err := lc.DeactivateWithContext(r.Context(), level, tenantId); err != nil {
		if writeConflict(w, err) {
			return
		}
		http.Error(
			w,
			err.Error(),
			http.StatusBadRequest,
		)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)

	json.NewEncoder(w).Encode(map[string]interface{}{
		"success": true,
		"message": "Level deactivated successfully.",
	})
}

func UpdateLevel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		w.Header().Set("Allow", "PUT")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	tenantId, err := getTenantId(r)
	if err != nil || strings.TrimSpace(tenantId) == "" || tenantId == "na" {
		http.Error(w, "Unable to determine tenant ID", http.StatusUnauthorized)
		return
	}
	var level database.Level
	if err := json.NewDecoder(r.Body).Decode(&level); err != nil {
		http.Error(w, "Invalid level data", http.StatusBadRequest)
		return
	}
	if err := lc.UpdateWithContext(r.Context(), level, tenantId); err != nil {
		if writeConflict(w, err) {
			return
		}
		status := http.StatusBadRequest
		if errors.Is(err, mongo.ErrNoDocuments) {
			status = http.StatusNotFound
		}
		http.Error(w, err.Error(), status)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"message": "Level sport and game fee saved successfully"})
}

func LevelsHandler(w http.ResponseWriter, r *http.Request) {

	switch r.Method {
	case http.MethodGet:
		GetLevelsHandler(w, r)

	case http.MethodPost:
		AddLevel(w, r)

	case http.MethodPut:
		UpdateLevel(w, r)

	case http.MethodDelete:
		DelLevel(w, r)

	default:
		w.Header().Set(
			"Allow",
			"GET, POST, PUT, DELETE",
		)

		http.Error(
			w,
			"Method not allowed",
			http.StatusMethodNotAllowed,
		)
	}
}

func validateGameCatalogSelections(tenantID string, game Game, existing *model.GameDescriptor) error {
	association := strings.TrimSpace(game.Association)
	if association == "" {
		return fmt.Errorf("association is required")
	}
	associationExists, err := ac.Exists(association, tenantID)
	if err != nil {
		return fmt.Errorf("failed to validate association: %w", err)
	}
	if !associationExists {
		return fmt.Errorf("association %q does not belong to this account", association)
	}

	site := strings.TrimSpace(game.Site)
	if site != "" {
		siteExists, err := sc.Exists(site, tenantID)
		if err != nil {
			return fmt.Errorf("failed to validate site: %w", err)
		}
		if !siteExists {
			return fmt.Errorf("site %q does not belong to this account", site)
		}
	}

	sport := strings.TrimSpace(game.Sport)
	levelName := strings.TrimSpace(game.Level)
	retainingSport := existing != nil && sport == strings.TrimSpace(existing.Sport)
	if sport == "" {
		return fmt.Errorf("sport is required")
	}
	if sport != "" && !retainingSport {
		supported, err := uc.IsSportSupported(tenantID, sport)
		if err != nil {
			return fmt.Errorf("failed to validate supported sport: %w", err)
		}
		if !supported {
			return fmt.Errorf("sport %q is not activated for this account", sport)
		}
		activeSports, err := spc.GetSports(true)
		if err != nil {
			return fmt.Errorf("failed to validate active sports: %w", err)
		}
		active := false
		for _, candidate := range activeSports {
			if candidate.Name == sport {
				active = true
				break
			}
		}
		if !active {
			return fmt.Errorf("sport %q is inactive in the shared catalog", sport)
		}
	}

	if levelName == "" {
		return fmt.Errorf("level is required")
	}
	levels, err := lc.GetLevels(tenantID, false, sport)
	if err != nil {
		return fmt.Errorf("failed to validate level: %w", err)
	}
	levelFound := false
	levelActive := false
	for _, level := range levels {
		if level.Name == levelName {
			levelFound = true
			levelActive = level.Active
			break
		}
	}
	if !levelFound {
		return fmt.Errorf("level %q is not configured for sport %q in this account", levelName, sport)
	}
	retainingLevel := existing != nil &&
		sport == strings.TrimSpace(existing.Sport) &&
		levelName == strings.TrimSpace(existing.Level)
	if !levelActive && !retainingLevel {
		return fmt.Errorf("level %q is inactive; activate it before selecting it for a game", levelName)
	}
	return nil
}

func main() {
	webAuth, err := configureWebAuth0()
	if err != nil {
		log.Fatalf("Web authentication configuration: %v", err)
	}

	registration, err := configureAuth0Registration()
	if err != nil {
		log.Fatalf("Auth0 registration configuration: %v", err)
	}
	if webAuth != nil {
		webAuth.registration = registration
	}

	if err = utils.InitLogging(); err != nil {
		panic(err)
	}

	podName := os.Getenv("POD_NAME")
	if podName == "" {
		podName = "local-dev"
	}

	log.Printf("Ref Ledger running on pod: %s", podName)

	environMentInfo := database.GetEnvironment()

	fmt.Println("Ref Ledger V2.1 Web Page Server Environment:", environMentInfo.Environment)
	fmt.Println("Ref Ledger V2.1 Web Page Server Establing database connection...")
	utils.AuditLog.Println("Ref Ledger V2.1 Web Page Server Establing database connection...")

	err = database.Connect()

	if err != nil {
		category := database.SafeErrorCategory(err)
		log.Printf("database initialization failed: category=%s", category)
		utils.AuditLog.Printf("database initialization failed: category=%s", category)

		return
	}

	message, err := database.VerifyMongoConnection(database.Client)
	if err == nil {
		fmt.Println(message)
		utils.AuditLog.Println(message)
		utils.AuditLog.Println("Database connection established successfully")
		startupCtx, cancelStartup := context.WithTimeout(context.Background(), 15*time.Second)
		if initErr := database.InitializeStructuredLogging(startupCtx); initErr != nil {
			log.Printf("structured log store initialization failed: category=%s", database.SafeErrorCategory(initErr))
		} else {
			threshold, thresholdErr := database.CaptureThreshold(startupCtx)
			if thresholdErr != nil {
				log.Printf("structured log threshold unavailable during startup: category=%s", database.SafeErrorCategory(thresholdErr))
			} else {
				database.RecordStructuredLog(database.LogLevelInfo, "server.startup", "Ref Ledger startup", map[string]any{
					"environment":  environMentInfo.Environment,
					"appVersion":   environMentInfo.Release,
					"release":      database.DatabaseVersion,
					"databaseName": environMentInfo.Database,
					"threshold":    threshold,
					"port":         os.Getenv("PORT"),
				})
				database.RecordStructuredLog(database.LogLevelInfo, "database.connected", "MongoDB connection verified", map[string]any{
					"environment":  environMentInfo.Environment,
					"databaseName": environMentInfo.Database,
				})
			}
		}
		cancelStartup()
	} else {
		log.Printf("MongoDB connection verification failed: category=%s", database.SafeErrorCategory(err))
		return
	}

	err = lc.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize levels collection.")
		utils.AuditLog.Println("Failed to initialize levels collection.")
		return
	}
	if err := lc.CreateIndices(); err != nil {
		fmt.Println("Failed to create unique index for Levels Collection. Reason:", err)
		utils.AuditLog.Println("Failed to create unique index for Levels Collection.")
		return
	}

	err = spc.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize sports collection.")
		utils.AuditLog.Println("Failed to initialize sports collection.")
		return
	}

	err = ac.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize associations collection.")
		utils.AuditLog.Println("Failed to initialize associations collection.")
		return
	}
	if err := ac.CreateIndices(); err != nil {
		fmt.Println("Failed to create unique index for Associations Collection. Reason:", err)
		utils.AuditLog.Println("Failed to create unique index for Associations Collection.")
		return
	}

	err = sc.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize site collection.")
		utils.AuditLog.Println("Failed to initialize site collection.")
		return
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	database.CreateSettingsIndexes()

	result, err, numOfIndices := sc.IsIndexed()

	if result == false && numOfIndices != 3 {
		err = sc.CreateIndices()
	}

	if err != nil {
		fmt.Println("Failed to create indices for Sites Collection.  Reason:", err)
		utils.AuditLog.Println("Failed to create indices for Sites Collection.")
		return
	} else {
		fmt.Println("Sites Collection successfully indexed")
	}

	err = gc.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize game collection.")
		utils.AuditLog.Println("Failed to initialize game collection.")
		return
	}

	err = oc.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize official collection.")
		utils.AuditLog.Println("Failed to initialize official collection.")
		return
	}

	err = oc.CreateIndices()

	if err != nil {
		fmt.Println("Failed to create indices for Officials Collection.  Reason:", err)
		utils.AuditLog.Println("Failed to create indices for Officials Collection.")
		return
	} else {
		fmt.Println("Officials Collection successfully indexed")
	}
	if database.IsSessionIndexed() {
		database.CreateSessionIndices()
	}

	err = ec.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize expenses collection.")
		utils.AuditLog.Println("Failed to initialize expenses collection.")
		return
	}
	if err = database.CreatePayrollDeductionIndexes(context.Background()); err != nil {
		fmt.Println("Failed to create payroll deduction expense index:", err)
		utils.AuditLog.Println("Failed to create payroll deduction expense index:", err)
		return
	}

	err = se.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize sessions collection.")
		utils.AuditLog.Println("Failed to initialize sessions collection.")
		return
	}

	err = uc.Init(database.Client)
	if err != nil {
		fmt.Println("Failed to initialize users collection.")
		utils.AuditLog.Println("Failed to initialize users collection.")
		return
	}

	err = metrics.EnsureIndexes(ctx, database.Client.Database(database.Database).Collection("metrics"))

	if err != nil {
		log.Fatalf("Failed to initialize metrics: %v", err)
	}

	utils.AuditLog.Println("All collections initialized successfully.")

	fmt.Println("Registering routes...")
	utils.AuditLog.Println("Registering routes...")
	if webAuth != nil {
		indexCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		indexErr := ensureWebAuthIdentityIndex(indexCtx)
		cancel()
		if registration != nil {
			signupCtx, cancelSignup := context.WithTimeout(context.Background(), 15*time.Second)
			signupErr := registration.initialize(signupCtx)
			cancelSignup()
			if signupErr != nil {
				log.Fatalf("Could not initialize Auth0 registration: %v", signupErr)
			}
		}
		if indexErr != nil {
			log.Fatalf("Could not ensure unique Auth0 account links: %v", indexErr)
		}
	}

	mux := http.NewServeMux()

	mux.HandleFunc(logsAdminPrefix, logsAdminAPI)
	mux.HandleFunc(logsAdminPrefix+"/", logsAdminAPI)
	mux.Handle("/images/", http.StripPrefix("/images/",
		http.FileServer(http.Dir("./internal/html/images"))))

	mux.HandleFunc("/api/environment", GetEnvironmentHandler)
	mux.HandleFunc("/api/about", AboutHandler)
	mux.HandleFunc("/settings", authRequired(SettingsPage))
	mux.HandleFunc("/api/settings/notifications", authRequired(notificationSettings))
	mux.HandleFunc("/api/settings/export-records", authRequired(ExportRecordsHandler))
	mux.HandleFunc("/api/settings/delete-records", authRequired(readOnlyForbidden(DeleteRecordsHandler)))

	mux.HandleFunc("/expenses", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/expenses.html")
	}))

	mux.HandleFunc("/about", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/about.html")
	}))

	mux.HandleFunc("/gameStatus", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
	}))

	mux.HandleFunc("/reports_v2", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/reports_v2.html")
	}))

	mux.HandleFunc("/games", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/games.html")
	}))

	mux.HandleFunc("/dashboard", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/dashboard.html")
	}))

	mux.HandleFunc("/payments", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/payments.html")
	}))

	mux.HandleFunc("/associations", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/associations.html")
	}))

	mux.HandleFunc("/sites", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/sites.html")
	}))

	mux.HandleFunc("/officials", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/officials.html")
	}))

	mux.HandleFunc("/ask-ref-ledger", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/ask-ref-ledger.html")
	}))
	mux.HandleFunc("/api/ask-ref-ledger", authRequired(askRefLedger))

	mux.HandleFunc("/contact", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/contact.html")
	}))
	mux.HandleFunc("POST /api/contact", authRequired(contactEmail))
	mux.HandleFunc("POST /api/mobile/contact", mobileAccountHandlerWithPolicy(contactEmail, 30*time.Second,
		func(role, _ string) bool { return role == "readonly" || mobileCanWrite(role) }))

	mux.HandleFunc("GET /continue-sign-in", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, "./internal/html/continueSignIn.html")
	})

	if webAuth != nil {
		mux.HandleFunc("/login", webAuth.login)
		mux.HandleFunc("/account/sign-in", webAuth.signInPage)
		mux.HandleFunc(webAuthCallback, webAuth.callback)
		if registration != nil {
			mux.HandleFunc("/createAccount", webAuth.signup)
			mux.HandleFunc("GET "+mobileSignupPath, func(w http.ResponseWriter, r *http.Request) {
				http.ServeFile(w, r, "./internal/html/mobileCreateAccount.html")
			})
			mux.HandleFunc("GET "+mobileSetupPath, authRequired(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				http.ServeFile(w, r, "./internal/html/mobileSetup.html")
			}))
			mux.HandleFunc("/api/mobile/register", webAuth.mobileRegistration)
		}
	} else {
		mux.HandleFunc("/login", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, "./internal/html/login.html")
		})
	}

	mux.HandleFunc("/api/games/pending-games/count", GetPendingGamesCount)

	mux.HandleFunc("/api/session", getCurrentSession)
	mux.HandleFunc("/api/pod", PodInfoHandler)

	mux.HandleFunc("/api/import/payments/preview", authRequired(readOnlyForbidden(PreviewPaymentsImportHandler)))
	mux.HandleFunc("/api/import/payments/commit", authRequired(readOnlyForbidden(CommitPaymentsImportHandler)))
	mux.HandleFunc("/api/import/levels/preview", authRequired(readOnlyForbidden(PreviewLevelsImportHandler)))
	mux.HandleFunc("/api/import/levels/commit", authRequired(readOnlyForbidden(CommitLevelsImportHandler)))
	mux.HandleFunc("/api/import/expenses/preview", authRequired(readOnlyForbidden(PreviewExpensesImportHandler)))
	mux.HandleFunc("/api/import/expenses/commit", authRequired(readOnlyForbidden(CommitExpensesImportHandler)))

	mux.HandleFunc("/api/import/officials/preview", authRequired(readOnlyForbidden(PreviewOfficialsImportHandler)))
	mux.HandleFunc("/api/import/officials/commit", authRequired(readOnlyForbidden(CommitOfficialsImportHandler)))

	mux.HandleFunc("/api/import/associations/preview", authRequired(readOnlyForbidden(PreviewAssociationsImportHandler)))
	mux.HandleFunc("/api/import/associations/commit", authRequired(readOnlyForbidden(CommitAssociationsImportHandler)))

	mux.HandleFunc("/api/import/sites/preview", authRequired(readOnlyForbidden(PreviewSitesImportHandler)))
	mux.HandleFunc("/api/import/sites/commit", authRequired(readOnlyForbidden(CommitSitesImportHandler)))

	mux.HandleFunc("/api/import/games/preview", authRequired(readOnlyForbidden(PreviewGamesImportHandler)))
	mux.HandleFunc("/api/import/games/commit", authRequired(readOnlyForbidden(CommitGamesImportHandler)))

	mux.HandleFunc("/api/loadOfficials", GetOfficialsHandler)
	mux.HandleFunc("/api/loadExpenseTypes", GetExpenseTypes)
	mux.HandleFunc("/api/loadStatusTypes", GetStatusTypes)
	mux.HandleFunc("/api/loadSites", GetSitesHandler)
	mux.HandleFunc("/api/loadSportsSupported", LoadSportsSupportedHandler)
	mux.HandleFunc("/api/loadLevels", GetLevelsHandler)
	mux.HandleFunc("/api/loadSports", authRequired(catalogReadOnly(GetSportsHandler)))
	mux.HandleFunc("/api/sports", authRequired(catalogReadOnly(GetSportsHandler)))
	mux.HandleFunc("/api/levels", authRequired(readOnlyForbidden(LevelsHandler)))
	mux.HandleFunc("/api/loadAssociations", GetAssociationsHandler)
	mux.HandleFunc("/api/officialsDirectory", GetOfficialsDirectoryHandler)
	mux.HandleFunc("/api/associationsDirectory", GetAssociationsDirectoryHandler)
	mux.HandleFunc("/api/sitesDirectory", GetSitesDirectoryHandler)
	mux.HandleFunc("/api/loadAssignors", GetAssignorsHandler)
	mux.HandleFunc("/api/game/{association}/{gameid}", GetSingleGame)
	mux.HandleFunc("/api/association/{assocId}", GetSingleAssociation)
	mux.HandleFunc("/api/officials/{firstName}/{lastName}", GetOfficial)
	mux.HandleFunc("/api/level-active", authRequired(readOnlyForbidden(ActivateLevel)))
	mux.HandleFunc("/api/level-inactive", authRequired(readOnlyForbidden(DeactivateLevel)))
	mux.HandleFunc("/api/updateExpense", authRequired(readOnlyForbidden(UpdateExpense)))

	mux.HandleFunc("/api/import/officials/template", authRequired(readOnlyForbidden(DownloadOfficialsTemplateHandler)))
	mux.HandleFunc("/api/import/associations/template", authRequired(readOnlyForbidden(DownloadAssociationsTemplateHandler)))
	mux.HandleFunc("/api/import/sites/template", authRequired(readOnlyForbidden(DownloadSitesTemplateHandler)))
	mux.HandleFunc("/api/import/games/template", authRequired(readOnlyForbidden(DownloadGamesTemplateHandler)))
	mux.HandleFunc("/api/deleteExpense", authRequired(readOnlyForbidden(DeleteExpenseHandler)))

	mux.HandleFunc("/api/sports_supported", authRequired(readOnlyForbidden(SaveSportsSupportedHandler)))
	mux.HandleFunc("/api/sports_supported/activate", authRequired(readOnlyForbidden(ActivateSupportedSportHandler)))
	mux.HandleFunc("/api/assignors", authRequired(readOnlyForbidden(CreateAssignor)))
	mux.HandleFunc("/api/deleteAssociation/{assocId}",
		authRequired(readOnlyForbidden(DeleteAssociation)))

	mux.HandleFunc("/api/site/{siteId}", GetSingleSite)
	mux.HandleFunc("/api/deleteSite/{siteId}", authRequired(readOnlyForbidden(DeleteSite)))
	mux.HandleFunc("/api/deleteGame/{association}/{gameId}", authRequired(readOnlyForbidden(DeleteGame)))
	mux.HandleFunc("/api/deleteOfficial/{firstName}/{lastName}", authRequired(readOnlyForbidden(DeleteOfficial)))
	mux.HandleFunc("/api/officials/{officialId}", authRequired(readOnlyForbidden(OfficialsDetailHandler)))

	mux.HandleFunc("/importOfficials", authRequired(readOnlyForbidden(ImportOfficialsPageHandler)))
	mux.HandleFunc("/importAssociations", authRequired(readOnlyForbidden(ImportAssociationsPageHandler)))
	mux.HandleFunc("/importGames", authRequired(readOnlyForbidden(ImportGamesPageHandler)))
	mux.HandleFunc("/importSites", authRequired(readOnlyForbidden(ImportSitesPageHandler)))

	mux.HandleFunc("/api/officials", authRequired(readOnlyForbidden(CreateOfficial)))
	mux.HandleFunc("/api/officials-update", authRequired(readOnlyForbidden(UpdateOfficial)))
	mux.HandleFunc("/api/expenses", authRequired(readOnlyForbidden(CreateExpense)))

	mux.HandleFunc("/api/associations",
		authRequired(readOnlyForbidden(CreateAssociation)))

	mux.HandleFunc("/api/associations-update",
		authRequired(readOnlyForbidden(UpdateAssociation)))

	if webAuth == nil {
		mux.HandleFunc("/createAccount", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, "./internal/html/createAccount.html")
		})

		mux.HandleFunc("/forgotPassword", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, "./internal/html/forgotPassword.html")
		})

		mux.HandleFunc("/resetPassword", func(w http.ResponseWriter, r *http.Request) {
			http.ServeFile(w, r, "./internal/html/resetPassword.html")
		})

		mux.HandleFunc("/api/createAccount", CreateAccount)
		mux.HandleFunc("/api/confirmEmail", handlers.ConfirmEmailHandler)
		mux.HandleFunc("/api/resendVerification", handlers.ResendVerificationHandler)
		mux.HandleFunc("/verifyEmail", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Referrer-Policy", "no-referrer")
			http.ServeFile(w, r, "./internal/html/verifyEmail.html")
		})
	}

	mux.HandleFunc("/api/sites", authRequired(readOnlyForbidden(CreateSite)))
	mux.HandleFunc("/api/sites-update", authRequired(readOnlyForbidden(UpdateSite)))
	mux.HandleFunc("/api/games/status", authRequired(readOnlyForbidden(UpdateGameStatus)))
	mux.HandleFunc("/api/reports", GenerateReport)
	mux.HandleFunc("/api/financial-report", GenerateFinancialReport)
	mux.HandleFunc("/api/expense-report", GenerateExpenseReport)
	mux.HandleFunc("/api/1099-report", Generate1099Report)
	mux.HandleFunc("/api/revenue-report", GenerateRevenueReport)
	mux.HandleFunc("/api/accounts-receivable-report", GenerateAccountsReceivableReport)
	mux.HandleFunc("/api/game-report", GenerateGameReport)
	mux.HandleFunc("/api/reconciliation-report", GenerateReconciliationReport)
	mux.HandleFunc("/api/game-save", authRequired(readOnlyForbidden(SaveGame)))
	mux.HandleFunc("/api/game-update", authRequired(readOnlyForbidden(UpdateGame)))
	mux.HandleFunc("/api/dashboard", GetGames)
	mux.HandleFunc("/api/mobile/dashboard", MobileDashboard)
	mux.HandleFunc("/api/mobile/ask-ref-ledger", mobileAccountHandlerWithPolicy(askRefLedger, 15*time.Second, func(string, string) bool { return true }))
	mux.HandleFunc("/api/mobile/session", MobileSession)
	mux.HandleFunc("/api/announcements/current", webAnnouncementCurrent)
	mux.HandleFunc("/api/announcements/events", webAnnouncementEvents)
	mux.HandleFunc("/api/announcements/dismiss", webAnnouncementDismiss)
	mux.HandleFunc("/api/mobile/announcements/dismiss", mobileAnnouncementDismiss)
	mux.HandleFunc("/api/mobile/announcements/current", mobileAnnouncementCurrent)
	mux.HandleFunc(announcementAdminPrefix, announcementAdminHandler)
	mux.HandleFunc(announcementAdminPrefix+"/", announcementAdminHandler)
	mux.HandleFunc("/api/mobile/game", mobileAccountHandler(MobileGame))
	mux.HandleFunc("/api/mobile/catalog", mobileAccountHandler(mobileReadOnly(MobileCatalog)))
	mux.HandleFunc("/api/mobile/catalog/create/{type}", mobileAccountHandler(MobileCatalogCreate))
	mux.HandleFunc("/api/mobile/catalog/records/{type}", mobileAccountHandler(MobileCatalogRecords))
	mux.HandleFunc("/api/mobile/catalog/activate/level", mobileAccountHandler(MobileCatalogActivateLevel))
	mux.HandleFunc("/api/mobile/access", mobileAccountHandler(mobileReadOnly(MobileAccess)))
	mux.HandleFunc("/api/mobile/expenses", mobileAccountHandler(MobileExpenses))
	mux.HandleFunc("/api/mobile/expense", mobileAccountHandler(MobileExpense))
	mux.HandleFunc("/api/mobile/officials", mobileAccountHandler(mobileReadOnly(GetOfficialsDirectoryHandler)))
	mux.HandleFunc("/api/mobile/roles", mobileAccountHandler(mobileReadOnly(OfficialRolesHandler)))
	mux.HandleFunc("/api/mobile/reports/{type}", mobileAccountHandler(mobileReadOnly(MobileReports)))
	mux.HandleFunc("/api/mobile/payments", mobileAccountHandler(MobilePayments))
	mux.HandleFunc("/api/mobile/expense-types", mobileAccountHandler(mobileReadOnly(GetExpenseTypes)))
	mux.HandleFunc("/api/mobile/settings/notifications", mobileAccountHandler(notificationSettings))
	mux.HandleFunc("/api/mobile/settings/device", mobileAccountHandler(pendingDevice))
	mux.HandleFunc("/api/mobile/settings/sports", mobileAccountHandler(mobileReadOnly(GetSportsHandler)))
	mux.HandleFunc("/api/mobile/settings/supported-sports", mobileAccountHandler(MobileSupportedSports))
	mux.HandleFunc("/api/mobile/settings/levels", mobileAccountHandler(LevelsHandler))
	mux.HandleFunc("/api/mobile/settings/level-active", mobileAccountHandler(ActivateLevel))
	mux.HandleFunc("/api/mobile/settings/level-inactive", mobileAccountHandler(DeactivateLevel))
	mux.HandleFunc("/api/mobile/settings/delete-records", mobileAccountHandlerWithTimeout(DeleteRecordsHandler, 2*time.Minute))
	mux.HandleFunc("/api/payments", authRequired(readOnlyForbidden(CreatePayment)))
	mux.HandleFunc("/api/update-payment", authRequired(readOnlyForbidden(UpdatePayment)))
	mux.HandleFunc("/api/payment-registry", authRequired(readOnlyForbidden(LoadPaymentRegistry)))
	mux.HandleFunc("/api/expense-registry", authRequired(readOnlyForbidden(LoadExpenseRegistry)))
	mux.HandleFunc("/api/deletePayment", authRequired(readOnlyForbidden(DeletePayment)))
	if webAuth == nil {
		mux.HandleFunc("/api/login", ValidateLogin)
		mux.HandleFunc("/api/forgotPassword", handlers.ForgotPasswordHandler)
		mux.HandleFunc("/api/resetPassword", handlers.ResetPasswordHandler)
	}
	mux.HandleFunc("/api/logout", Logout)
	mux.HandleFunc("/api/settings/official-roles", authRequired(catalogReadOnly(OfficialRolesHandler)))
	mux.HandleFunc("/api/game-email", authRequired(readOnlyForbidden(gameEmail)))
	mux.HandleFunc("/api/mobile/game-email", mobileAccountHandlerWithPolicy(gameEmail, 30*time.Second,
		func(role, _ string) bool { return mobileCanWrite(role) }))
	mux.HandleFunc("/api/email-report", authRequired(readOnlyForbidden(EmailReport)))

	mux.HandleFunc("/components-test", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "NEW BINARY IS RUNNING")
	})

	mux.HandleFunc("/debug/components", func(w http.ResponseWriter, r *http.Request) {

		fmt.Fprintln(w, "components route is active")

	})

	monitorURL, err := url.Parse(
		"https://refledgermonitor-yn2l3v49.back4.app",
	)
	if err != nil {
		log.Fatalf("Invalid monitor URL: %v", err)
	}

	monitorProxy := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(monitorURL)

			// Forward only the monitor's admin session cookie.
			r.Out.Header.Del("Cookie")
			if cookie, err := r.In.Cookie("rl_admin_session"); err == nil {
				r.Out.AddCookie(cookie)
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			log.Printf("Monitor proxy error: %v", err)
			http.Error(
				w,
				"Administration service is temporarily unavailable.",
				http.StatusBadGateway,
			)
		},
	}

	// Relative assets and API URLs must resolve beneath /admin/.
	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		http.Redirect(w, r, "/admin/", http.StatusTemporaryRedirect)
	})
	// /admin/api/... becomes /api/... on the monitor, which authenticates requests.
	mux.Handle("/admin/", http.StripPrefix("/admin", monitorProxy))

	mux.Handle(
		"/components/",
		http.StripPrefix(
			"/components/",
			http.FileServer(
				http.Dir("./internal/html/components"),
			),
		),
	)

	mux.Handle(
		"/css/",
		http.StripPrefix(
			"/css/",
			http.FileServer(
				http.Dir("./internal/html/css"),
			),
		),
	)

	mux.HandleFunc("/home", authRequired(func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(
			w,
			r,
			"./internal/html/index.html",
		)
	}))

	mux.Handle("/", authRequired(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}

		http.Redirect(
			w,
			r,
			"/dashboard",
			http.StatusSeeOther,
		)
	}))

	fmt.Println("Routes successfully registered")

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	address := ":" + port

	loggedMux := LogRequest(HTTPBytesMiddleware(maintenanceMiddleware(mux)))

	listener, err := net.Listen("tcp", address)
	if err != nil {
		category := database.SafeErrorCategory(err)
		log.Printf("Ref Ledger HTTP server failed to bind: category=%s", category)
		database.RecordStructuredLog(database.LogLevelError, "server.failure", "Ref Ledger HTTP server failed to bind", map[string]any{
			"failureCategory": category,
		})
		return
	}
	server := &http.Server{
		Addr:              address,
		Handler:           loggedMux,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	database.RecordStructuredLog(database.LogLevelInfo, "server.ready", "Required dependencies and routes are ready", nil)
	serverErrors := make(chan error, 1)
	go func() {
		serverErrors <- server.Serve(listener)
	}()
	shutdownContext, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go database.RunLogCommandWorker(shutdownContext)
	go runAnnouncementCommandWorker(shutdownContext)
	go runPendingMail(shutdownContext)
	go runPendingPush(shutdownContext)
	select {
	case err := <-serverErrors:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			category := database.SafeErrorCategory(err)
			log.Printf("Ref Ledger HTTP server stopped: category=%s", category)
			database.RecordStructuredLog(database.LogLevelError, "server.failure", "Ref Ledger HTTP server stopped unexpectedly", map[string]any{
				"failureCategory": category,
			})
		}
	case <-shutdownContext.Done():
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			_ = server.Close()
			category := database.SafeErrorCategory(err)
			log.Printf("Ref Ledger HTTP server shutdown failed: category=%s", category)
			database.RecordStructuredLog(database.LogLevelError, "server.shutdown.failed", "Ref Ledger HTTP server shutdown failed", map[string]any{
				"failureCategory": category,
			})
			return
		}
		database.RecordStructuredLog(database.LogLevelInfo, "server.shutdown", "Ref Ledger shut down cleanly", nil)
	}

}

// Data exports use the current session's tenant and an explicit collection allowlist.
var dataCollectionNames = []string{"associations", "expenses", "games", "levels", "officials", "payments", "sites"}

func selectedDataCollections(names []string) ([]string, error) {
	if len(names) == 0 {
		return nil, fmt.Errorf("Select at least one collection.")
	}
	seen := map[string]bool{}
	for _, name := range names {
		valid := false
		for _, allowed := range dataCollectionNames {
			if name == allowed {
				valid = true
				break
			}
		}
		if !valid {
			return nil, fmt.Errorf("Unsupported collection: %s", name)
		}
		seen[name] = true
	}
	out := []string{}
	for _, name := range dataCollectionNames {
		if seen[name] {
			out = append(out, name)
		}
	}
	return out, nil
}

// Match existing BSON spellings (including fields without explicit BSON tags).
func exportValue(doc bson.M, names ...string) any {
	for _, name := range names {
		if value, ok := doc[name]; ok {
			return value
		}
		for key, value := range doc {
			if strings.EqualFold(strings.ReplaceAll(key, "_", ""), strings.ReplaceAll(name, "_", "")) {
				return value
			}
		}
	}
	return nil
}
func exportText(value any) string {
	if value == nil {
		return ""
	}
	switch v := value.(type) {
	case string:
		return v
	case primitive.A:
		parts := make([]string, len(v))
		for i, x := range v {
			parts[i] = exportText(x)
		}
		return strings.Join(parts, ",")
	case []string:
		return strings.Join(v, ",")
	default:
		return fmt.Sprint(value)
	}
}
func exportCents(value any) (string, error) {
	if value == nil || strings.TrimSpace(exportText(value)) == "" {
		return "0.00", nil
	}
	cents, err := strconv.ParseInt(exportText(value), 10, 64)
	if err != nil {
		return "", fmt.Errorf("invalid stored cents value %q", exportText(value))
	}
	// Avoid floating point rounding, including for large stored amounts.
	negative := cents < 0
	var magnitude uint64
	if negative {
		magnitude = uint64(-(cents + 1)) + 1
	} else {
		magnitude = uint64(cents)
	}
	text := fmt.Sprintf("%d.%02d", magnitude/100, magnitude%100)
	if negative {
		text = "-" + text
	}
	return text, nil
}
func dataExportHeader(name string) []string {
	switch name {
	case "associations":
		return []string{"associationId", "associationName", "contactName", "contactNumber", "contactEmail", "assignorContacts"}
	case "officials":
		return []string{"firstname", "lastname", "phone", "email", "address", "associations"}
	case "sites":
		return []string{"sitename", "street", "city", "state", "zip", "contactname", "contactnumber", "contactemail"}
	case "games":
		return []string{"gameid", "date", "taxyear", "time", "sport", "site", "field", "numofgames", "level", "gamefee", "travelpay", "assignorfee", "association", "status", "official1", "official2", "official3", "official4", "official5", "official6", "official7", "official8", "official9", "official10", "assignor", "home", "visitor", "notes"}
	case "levels":
		return []string{"sport", "name", "gameFee", "active"}
	case "expenses":
		return []string{"date", "taxYear", "type", "amount", "association", "description"}
	case "payments":
		return []string{"paymentId", "paymentDate", "taxYear", "paymentAmt", "association", "gameIds(comma-separated)", "deductionAmount", "deductionType"}
	}
	return nil
}
func dataExportRow(name string, doc bson.M) ([]string, error) {
	get := func(names ...string) string { return exportText(exportValue(doc, names...)) }
	var row []string
	switch name {
	case "associations":
		raw, err := bson.Marshal(doc)
		if err != nil {
			return nil, err
		}
		var association database.AssociationDoc
		if err := bson.Unmarshal(raw, &association); err != nil {
			return nil, err
		}
		entries := association.AssignorContacts
		if entries == nil {
			entries = []database.AssignorContact{}
		}
		encoded, err := json.Marshal(entries)
		if err != nil {
			return nil, err
		}
		row = []string{get("id", "associationId"), get("name", "associationName"), get("contact", "contactName"), get("phone", "contactNumber"), get("email", "contactEmail"), string(encoded)}
	case "officials":
		row = []string{get("firstName"), get("lastName"), get("phone"), get("email"), get("address"), get("associations")}
	case "sites":
		street := get("street")
		if street == "" {
			street = get("address")
		}
		row = []string{get("name", "siteName"), street, get("city"), get("state"), get("zip"), get("contact", "contactName"), get("phone", "contactNumber"), get("email", "contactEmail")}
	case "levels":
		row = []string{get("sport"), get("name"), get("gameFee"), get("active")}
	case "expenses":
		// The CSV uses one amount column for money or mileage, selected by type.
		value := get("amount")
		if strings.EqualFold(strings.TrimSpace(get("type")), "Mileage") {
			value = get("mileage")
		}
		row = []string{get("date"), get("taxYear"), get("type"), value, get("association"), get("description")}
	case "payments":
		row = []string{get("paymentId"), get("paymentDate"), get("taxYear"), get("paymentAmt"), get("association"), get("gameIds"), get("deductionAmount"), get("deductionType")}
	case "games":
		row = make([]string, 28)
		for i, field := range dataExportHeader(name) {
			if i < 14 || i > 23 {
				row[i] = get(field)
			}
		}
		// Use the same active-role order as buildGamePreviewRow; sorting only
		// stored officials would shift columns when a role is absent.
		roles, err := database.GetOfficialRoles(get("sport"))
		if err != nil {
			return nil, err
		}
		sort.SliceStable(roles.Roles, func(i, j int) bool { return roles.Roles[i].DisplayOrder < roles.Roles[j].DisplayOrder })
		var stored struct {
			Officials []model.GameOfficialDoc `bson:"officials"`
		}
		encoded, err := bson.Marshal(bson.M{"officials": exportValue(doc, "officials")})
		if err != nil {
			return nil, err
		}
		if err = bson.Unmarshal(encoded, &stored); err != nil {
			return nil, err
		}
		matched := map[int]bool{}
		position := 0
		for _, role := range roles.Roles {
			if !role.Active {
				continue
			}
			if position == 10 {
				return nil, fmt.Errorf("sport %s has more than ten active roles", get("sport"))
			}
			row[14+position] = "Unassigned"
			found := false
			for i, official := range stored.Officials {
				if official.RoleId == role.RoleId {
					if found {
						return nil, fmt.Errorf("duplicate stored assignment for %s", role.Title)
					}
					found = true
					row[14+position] = official.Name
					matched[i] = true
				}
			}
			// Support older games with the original role fields.
			if len(stored.Officials) == 0 {
				legacy := get(strings.ToLower(role.Title))
				if legacy != "" {
					row[14+position] = legacy
				}
			}
			position++
		}
		for i, official := range stored.Officials {
			if !matched[i] && official.Name != "" && !strings.EqualFold(official.Name, "Unassigned") {
				return nil, fmt.Errorf("game %s has an assigned inactive or unknown role %s; cannot export without losing its assignment", get("gameId"), official.Title)
			}
		}
	}
	// Amounts and legacy expense mileage are stored in hundredths; export both divided by 100.
	money := map[string][]int{"games": {9, 10, 11}, "levels": {2}, "expenses": {3}, "payments": {3, 6}}
	for _, index := range money[name] {
		value, err := exportCents(row[index])
		if err != nil {
			return nil, err
		}
		row[index] = value
	}
	if name == "payments" {
		row[3] = "$" + row[3]
		row[6] = "$" + row[6]
	}
	if name == "expenses" {
		if strings.EqualFold(strings.TrimSpace(get("type")), "Mileage") {
			// Remove unnecessary decimal zeros without losing fractional miles.
			row[3] = strings.TrimRight(strings.TrimRight(row[3], "0"), ".")
		} else {
			row[3] = "$" + row[3]
		}
	}
	return row, nil
}

// officialExportAssociations writes an inner CSV record for the association list.
func officialExportAssociations(doc bson.M, codes map[primitive.ObjectID]string) (string, error) {
	raw, err := bson.Marshal(doc)
	if err != nil {
		return "", err
	}
	var official database.OfficialDoc
	if err := bson.Unmarshal(raw, &official); err != nil {
		return "", err
	}
	fields := make([]string, 0, len(official.AssociationIDs))
	for _, id := range official.AssociationIDs {
		code, found := codes[id]
		if !found {
			return "", fmt.Errorf("an association for %s %s no longer exists; update the official before exporting", official.FirstName, official.LastName)
		}
		if strings.ContainsAny(code, "\",\r\n") || (code != "" && strings.ContainsRune("=+@-\t", rune(code[0]))) {
			code = "\"" + strings.ReplaceAll(code, "\"", "\"\"") + "\""
		}
		fields = append(fields, code)
	}
	return strings.Join(fields, ","), nil
}

func ExportRecordsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	tId, err := getTenantId(r)
	if err != nil || strings.TrimSpace(tId) == "" {
		writeJSONError(w, 401, "Invalid tenant.")
		return
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSONError(w, 415, "JSON is required.")
		return
	}
	var request struct {
		Collections []string `json:"collections"`
		Prefix      string   `json:"prefix"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&request); err != nil {
		writeJSONError(w, 400, "Invalid export request.")
		return
	}
	names, err := selectedDataCollections(request.Collections)
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	prefix := strings.TrimSpace(request.Prefix)
	if prefix == "" {
		prefix = "ref-ledger"
	}
	if !regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,79}$`).MatchString(prefix) {
		writeJSONError(w, 400, "Use a prefix of 1–80 letters, numbers, hyphens or underscores.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	// Stage output on disk: errors never result in a successful partial download.
	file, err := os.CreateTemp("", "ref-ledger-export-*")
	if err != nil {
		writeJSONError(w, 500, "Unable to create export.")
		return
	}
	defer os.Remove(file.Name())
	defer file.Close()
	var archive *zip.Writer
	if len(names) > 1 {
		archive = zip.NewWriter(file)
	}
	db := database.Client.Database(database.GetMongoDbName())
	for _, name := range names {
		var associationCodes map[primitive.ObjectID]string
		if name == "officials" {
			var associations []database.AssociationDoc
			cursor, readErr := db.Collection("associations").Find(ctx, bson.M{"tenantId": tId})
			if readErr != nil {
				err = readErr
				break
			}
			if err = cursor.All(ctx, &associations); err != nil {
				break
			}
			associationCodes = make(map[primitive.ObjectID]string, len(associations))
			for _, association := range associations {
				if id, ok := association.ObjectID.ObjectIDOK(); ok {
					associationCodes[id] = association.Id
				}
			}
		}
		var destination io.Writer = file
		if archive != nil {
			destination, err = archive.Create(prefix + "-" + name + ".csv")
			if err != nil {
				break
			}
		}
		writer := csv.NewWriter(destination)
		writer.UseCRLF = true
		err = writer.Write(dataExportHeader(name))
		if err != nil {
			break
		}
		cursor, findErr := db.Collection(name).Find(ctx, bson.M{"tenantId": tId}, options.Find().SetSort(bson.D{{Key: "_id", Value: 1}}))
		if findErr != nil {
			err = findErr
			break
		}
		for cursor.Next(ctx) {
			var doc bson.M
			if err = cursor.Decode(&doc); err != nil {
				break
			}
			if name == "officials" {
				doc["associations"], err = officialExportAssociations(doc, associationCodes)
				if err != nil {
					break
				}
			}
			var row []string
			row, err = dataExportRow(name, doc)
			if err != nil {
				break
			}
			if err = writer.Write(row); err != nil {
				break
			}
		}
		if err == nil {
			err = cursor.Err()
		}
		cursor.Close(ctx)
		writer.Flush()
		if err == nil {
			err = writer.Error()
		}
		if err != nil {
			break
		}
	}
	if archive != nil {
		closeErr := archive.Close()
		if err == nil {
			err = closeErr
		}
	}
	if err != nil {
		log.Printf("ExportRecordsHandler: tenant=%s error=%v", tId, err)
		writeJSONError(w, 500, "Export could not be completed. Check the server log for details.")
		return
	}
	filename := prefix + "-" + names[0] + ".csv"
	contentType := "text/csv; charset=utf-8"
	if archive != nil {
		filename = prefix + "-export.zip"
		contentType = "application/zip"
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		writeJSONError(w, 500, "Unable to read export.")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+filename+`"`)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, filename, time.Time{}, file)
}

func DeleteRecordsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	tId, err := getTenantId(r)
	if err != nil || strings.TrimSpace(tId) == "" {
		writeJSONError(w, 401, "Invalid tenant.")
		return
	}
	// Requiring JSON prevents cross-site HTML forms from submitting deletions.
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
		writeJSONError(w, 415, "JSON is required.")
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		writeJSONError(w, 403, "Cross-site deletion is forbidden.")
		return
	}
	var request struct {
		Collections  []string `json:"collections"`
		Confirmation string   `json:"confirmation"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&request); err != nil || request.Confirmation != "DELETE" {
		writeJSONError(w, 400, "Select collections and confirm with DELETE.")
		return
	}
	names, err := selectedDataCollections(request.Collections)
	if err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	trace := database.NewWriteTrace(ctx, "tenant.records.delete", "", tId, "", "", map[string]any{
		"affectedCollections": names,
	})
	session, err := database.Client.StartSession()
	if err != nil {
		trace.Failure(err, nil, "failed")
		writeJSONError(w, 500, "Unable to start deletion.")
		return
	}
	defer session.EndSession(ctx)
	levelInUse := errors.New("Cannot delete levels because one or more are used by games. Delete Games along with the Levels.")
	selected := make(map[string]bool, len(names))
	for _, name := range names {
		selected[name] = true
	}
	result, err := session.WithTransaction(ctx, func(sc mongo.SessionContext) (any, error) {
		db := database.Client.Database(database.GetMongoDbName())
		// Validate before deleting any collection. Games and Levels may be
		// cleared together because no games will retain those references.
		if selected["levels"] && !selected["games"] {
			cursor, findErr := db.Collection("levels").Find(sc, bson.M{"tenantId": tId})
			if findErr != nil {
				return nil, findErr
			}
			defer cursor.Close(sc)
			for cursor.Next(sc) {
				var level database.Level
				if decodeErr := cursor.Decode(&level); decodeErr != nil {
					return nil, decodeErr
				}
				filter := bson.M{"tenantId": tId, "level": level.Name}
				// A legacy level without a sport may be used by any sport.
				if level.Sport != "" {
					filter["sport"] = level.Sport
				}
				lookupErr := db.Collection("games").FindOne(sc, filter,
					options.FindOne().SetProjection(bson.M{"_id": 1})).Err()
				if lookupErr == nil {
					return nil, levelInUse
				}
				if !errors.Is(lookupErr, mongo.ErrNoDocuments) {
					return nil, lookupErr
				}
			}
			if cursorErr := cursor.Err(); cursorErr != nil {
				return nil, cursorErr
			}
		}
		counts := map[string]int64{}
		for _, name := range names {
			deleted, deleteErr := database.Client.Database(database.GetMongoDbName()).Collection(name).DeleteMany(sc, bson.M{"tenantId": tId})
			if deleteErr != nil {
				return nil, deleteErr
			}
			counts[name] = deleted.DeletedCount
		}
		return counts, nil
	})
	if err != nil {
		if errors.Is(err, levelInUse) {
			trace.Failure(err, nil, "failed")
			writeJSONError(w, http.StatusConflict, levelInUse.Error())
			return
		}
		trace.Failure(err, nil, "")
		log.Printf("tenant record deletion failed: category=%s", database.SafeErrorCategory(err))
		writeJSONError(w, 500, "Deletion was not confirmed. MongoDB transactions require a replica set or sharded cluster. Check your records before retrying.")
		return
	}
	var deletedCount int64
	if counts, ok := result.(map[string]int64); ok {
		for _, name := range names {
			count := counts[name]
			deletedCount += count
			trace.EventForCollection(name, database.LogLevelInfo, "tenant.records.deleted", "Tenant records deleted", map[string]any{
				"deletedCount": count,
			})
		}
	}
	trace.Success(map[string]any{
		"deletedCount": deletedCount, "affectedCollections": names,
	}, nil)
	writeJSON(w, 200, map[string]any{"success": true, "deletedCounts": result})
}

// Expense CSV previews use the same temporary, single-pod lifecycle as other imports.
type ExpenseImportData struct {
	Date        string `json:"date"`
	TaxYear     string `json:"taxYear"`
	Type        string `json:"type"`
	Amount      string `json:"amount"`
	Association string `json:"association"`
	Description string `json:"description"`
}
type ExpensePreviewRow struct {
	RowNumber int               `json:"rowNumber"`
	Valid     bool              `json:"valid"`
	Data      ExpenseImportData `json:"data"`
	Errors    []string          `json:"errors"`
}
type expensesImportPreview struct {
	TenantID  string
	SessionID string
	ExpiresAt time.Time
	Rows      []ExpensePreviewRow
}

var expensesImportStore = struct {
	sync.Mutex
	Items map[string]expensesImportPreview
}{Items: make(map[string]expensesImportPreview)}

// Serialize expense import commits so duplicate checks cover concurrent imports.
var expensesImportCommitMu sync.Mutex

func expenseImportValue(value string) (string, error) {
	value = strings.TrimPrefix(strings.TrimSpace(value), "$")
	if !regexp.MustCompile(`^[0-9]+(\.[0-9]{1,2})?$`).MatchString(value) {
		return "", fmt.Errorf("must be a nonnegative number with at most two decimal places")
	}
	parts := strings.SplitN(value, ".", 2)
	whole := strings.TrimLeft(parts[0], "0")
	if whole == "" {
		whole = "0"
	}
	fraction := "00"
	if len(parts) == 2 {
		fraction = (parts[1] + "00")[:2]
	}
	if _, err := strconv.ParseInt(whole+fraction, 10, 64); err != nil {
		return "", fmt.Errorf("value is too large")
	}
	return whole + "." + fraction, nil
}
func expenseImportExpense(data ExpenseImportData) (database.Expense, error) {
	dt, err := time.Parse("1/2/2006", data.Date)
	if err != nil {
		return database.Expense{}, err
	}
	// Existing storage conversion routes Amount by Type and multiplies by 100.
	value := strings.TrimPrefix(data.Amount, "$")
	return database.Expense{Date: dt.Format("2006-01-02"), Type: data.Type, Amount: value, Mileage: "0", Association: data.Association, Description: data.Description, TaxYear: data.TaxYear, GameId: "0"}, nil
}
func expenseImportID(data ExpenseImportData) string {
	expense, _ := expenseImportExpense(data)
	expense.Date = data.Date // GenerateExpenseId expects m/d/yyyy, as called by Add.
	var collection database.ExpensesCollection
	return collection.GenerateExpenseId(expense)
}
func validateExpenseImportRow(rowNumber int, record []string) ExpensePreviewRow {
	row := ExpensePreviewRow{RowNumber: rowNumber, Errors: []string{}}
	if len(record) != 6 {
		row.Errors = append(row.Errors, "Expected 6 columns: date,taxYear,type,amount,association,description.")
		return row
	}
	d := ExpenseImportData{Date: strings.TrimSpace(record[0]), TaxYear: strings.TrimSpace(record[1]), Type: strings.TrimSpace(record[2]), Amount: strings.TrimSpace(record[3]), Association: strings.TrimSpace(record[4]), Description: strings.TrimSpace(record[5])}
	dt, err := time.Parse("1/2/2006", d.Date)
	if err != nil {
		row.Errors = append(row.Errors, "A valid date in m/d/yyyy format is required.")
	} else {
		d.Date = dt.Format("1/2/2006")
		if d.TaxYear == "" {
			d.TaxYear = strconv.Itoa(dt.Year())
		}
	}
	year, err := strconv.Atoi(d.TaxYear)
	if err != nil || len(d.TaxYear) != 4 || year < utils.MinTaxYear || year > utils.MaxTaxYear {
		row.Errors = append(row.Errors, fmt.Sprintf("Tax year must be between %d and %d.", utils.MinTaxYear, utils.MaxTaxYear))
	}
	validType := false
	for _, t := range database.GetExpenseTypes() {
		if strings.EqualFold(d.Type, t.ExpenseType) {
			d.Type = t.ExpenseType
			validType = true
			break
		}
	}
	if !validType {
		row.Errors = append(row.Errors, "Select a supported expense type.")
	}
	if d.Type == "Mileage" {
		if !regexp.MustCompile(`^[0-9]+$`).MatchString(d.Amount) {
			row.Errors = append(row.Errors, "Mileage must be whole miles without a dollar sign or decimal places.")
		} else if normalized, err := expenseImportValue(d.Amount); err != nil {
			row.Errors = append(row.Errors, "Mileage "+err.Error()+".")
		} else {
			d.Amount = strings.SplitN(normalized, ".", 2)[0]
		}
	} else {
		if !regexp.MustCompile(`^\$[0-9]+\.[0-9]{2}$`).MatchString(d.Amount) {
			row.Errors = append(row.Errors, "Amount must include a dollar sign and two decimal places, for example $7.25.")
		} else if normalized, err := expenseImportValue(d.Amount); err != nil {
			row.Errors = append(row.Errors, "Amount "+err.Error()+".")
		} else {
			d.Amount = "$" + normalized
		}
	}
	if d.Association == "" {
		row.Errors = append(row.Errors, "Association is required.")
	}
	row.Data = d
	row.Valid = len(row.Errors) == 0
	return row
}
func expenseImportReference(ctx context.Context, tId, association string) error {
	err := database.Client.Database(database.GetMongoDbName()).Collection("associations").FindOne(ctx, bson.M{"tenantId": tId, "id": association}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return fmt.Errorf("Association %s does not exist in your account.", association)
	}
	if err != nil {
		return fmt.Errorf("Unable to verify association.")
	}
	return nil
}
func PreviewExpensesImportHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	tId, err := getTenantId(r)
	if err != nil {
		writeJSONError(w, 401, "Sign in to import expenses.")
		return
	}
	cookie, err := r.Cookie("rl_session")
	if err != nil {
		writeJSONError(w, 401, "Sign in to import expenses.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVSize+oneMB)
	if err = r.ParseMultipartForm(maxCSVSize); err != nil {
		writeJSONError(w, 400, "Invalid upload or file exceeds 5 MB.")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, 400, "Choose a CSV file.")
		return
	}
	defer file.Close()
	if err = validateCSVFile(header); err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1
	columns, err := reader.Read()
	if err != nil || len(columns) != 6 {
		writeJSONError(w, 400, "Expected header: date,taxYear,type,amount,association,description.")
		return
	}
	expected := []string{"date", "taxYear", "type", "amount", "association", "description"}
	for i, name := range expected {
		if normalizeHeaderName(columns[i]) != normalizeHeaderName(name) {
			writeJSONError(w, 400, "Expected header: date,taxYear,type,amount,association,description.")
			return
		}
	}
	rows := []ExpensePreviewRow{}
	valid := 0
	seen := map[string]bool{}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	for {
		record, e := reader.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			writeJSONError(w, 400, "Unable to read CSV. Check quotes and delimiters.")
			return
		}
		if isBlankCSVRecord(record) {
			continue
		}
		if len(rows) >= 10000 {
			writeJSONError(w, 400, "Import at most 10,000 expense records at a time.")
			return
		}
		line, _ := reader.FieldPos(0)
		row := validateExpenseImportRow(line, record)
		if row.Valid {
			if e = expenseImportReference(ctx, tId, row.Data.Association); e != nil {
				row.Errors = append(row.Errors, e.Error())
				row.Valid = false
			}
		}
		if row.Valid {
			id := expenseImportID(row.Data)
			if seen[id] {
				row.Errors = append(row.Errors, "Duplicate expense in this CSV file.")
				row.Valid = false
			} else {
				seen[id] = true
			}
		}
		if row.Valid {
			valid++
		}
		rows = append(rows, row)
	}
	token, err := generatePreviewToken()
	if err != nil {
		writeJSONError(w, 500, "Unable to create preview.")
		return
	}
	expensesImportStore.Lock()
	for key, p := range expensesImportStore.Items {
		if time.Now().After(p.ExpiresAt) {
			delete(expensesImportStore.Items, key)
		}
	}
	expensesImportStore.Items[token] = expensesImportPreview{TenantID: tId, SessionID: cookie.Value, ExpiresAt: time.Now().Add(previewExpiration), Rows: rows}
	expensesImportStore.Unlock()
	writeJSON(w, 200, map[string]any{"previewToken": token, "totalRows": len(rows), "validRows": valid, "invalidRows": len(rows) - valid, "rows": rows})
}
func CommitExpensesImportHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	tId, err := getTenantId(r)
	if err != nil {
		writeJSONError(w, 401, "Sign in to import expenses.")
		return
	}
	cookie, err := r.Cookie("rl_session")
	if err != nil {
		writeJSONError(w, 401, "Sign in to import expenses.")
		return
	}
	var request struct {
		PreviewToken    string `json:"previewToken"`
		DuplicateAction string `json:"duplicateAction"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil {
		writeJSONError(w, 400, "Invalid request.")
		return
	}
	if request.DuplicateAction == "" {
		request.DuplicateAction = "skip"
	}
	if request.DuplicateAction != "skip" && request.DuplicateAction != "stop" {
		writeJSONError(w, 400, "Duplicate action must be skip or stop.")
		return
	}
	expensesImportStore.Lock()
	preview, ok := expensesImportStore.Items[request.PreviewToken]
	if !ok || preview.TenantID != tId || preview.SessionID != cookie.Value || time.Now().After(preview.ExpiresAt) {
		expensesImportStore.Unlock()
		writeJSONError(w, 400, "Preview expired or unavailable. Preview the file again.")
		return
	}
	delete(expensesImportStore.Items, request.PreviewToken)
	expensesImportStore.Unlock()
	expensesImportCommitMu.Lock()
	defer expensesImportCommitMu.Unlock()
	var collection database.ExpensesCollection
	if err = collection.Init(database.Client); err != nil {
		writeJSONError(w, 500, "Unable to initialize expenses.")
		return
	}
	added, skipped, failed := 0, 0, 0
	trace := database.NewWriteTrace(r.Context(), "expenses.import", "expenses", tId, "", "", map[string]any{
		"expenseCount": int64(len(preview.Rows)), "affectedCollections": []string{"expenses"},
	})
	var writeErrors []error
	results := []map[string]any{}
	for _, row := range preview.Rows {
		state, message := "skipped", "Row contains validation errors."
		if !row.Valid {
			skipped++
			trace.EventForCollection("expenses", database.LogLevelInfo, "expense.import.item_skipped", "Expense import item skipped validation", map[string]any{
				"expenseId": expenseImportID(row.Data), "association": row.Data.Association, "date": row.Data.Date,
			})
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			err = expenseImportReference(ctx, tId, row.Data.Association)
			if err == nil {
				lookup := collection.Coll.FindOne(ctx, bson.M{"tenantId": tId, "association": row.Data.Association, "expenseId": expenseImportID(row.Data)}).Err()
				if lookup == nil {
					skipped++
					message = "Expense already exists."
					if request.DuplicateAction == "stop" {
						outcome := "no_op"
						if added > 0 {
							outcome = "partial"
						}
						trace.Complete(map[string]any{
							"insertedCount": int64(added), "skippedCount": int64(skipped + 1),
						}, nil, outcome)
						results = append(results, map[string]any{"rowNumber": row.RowNumber, "status": state, "message": message})
						cancel()
						writeJSON(w, 200, map[string]any{"added": added, "skipped": skipped, "failed": failed, "message": "Import stopped at a duplicate. Earlier rows may have been added.", "rows": results})
						return
					}
					trace.EventForCollection("expenses", database.LogLevelInfo, "expense.import.item_skipped", "Duplicate expense import item skipped", map[string]any{
						"expenseId": expenseImportID(row.Data), "association": row.Data.Association, "date": row.Data.Date,
					})
				} else if !errors.Is(lookup, mongo.ErrNoDocuments) {
					err = lookup
				} else {
					var expense database.Expense
					expense, err = expenseImportExpense(row.Data)
					if err == nil {
						err = collection.AddWithTrace(ctx, expense, tId, trace)
					}
					if err == nil {
						added++
						state = "added"
						message = "Expense added."
					}
				}
			}
			cancel()
			if err != nil {
				failed++
				writeErrors = append(writeErrors, err)
				trace.DiagnosticForCollection("expenses", "expense.import.item_failed", "Expense import item failed", err, map[string]any{
					"expenseId": expenseImportID(row.Data), "association": row.Data.Association, "date": row.Data.Date,
				})
				state = "failed"
				message = "Unable to import expense."
				log.Printf("expense import row %d failed: category=%s", row.RowNumber, database.SafeErrorCategory(err))
			}
		}
		results = append(results, map[string]any{"rowNumber": row.RowNumber, "status": state, "message": message})
	}
	attributes := map[string]any{
		"insertedCount": int64(added), "skippedCount": int64(skipped), "failedCount": int64(failed),
	}
	if failed > 0 {
		outcome := "failed"
		if added > 0 {
			outcome = "partial"
		}
		trace.Failure(errors.Join(writeErrors...), attributes, outcome)
	} else if skipped > 0 {
		outcome := "no_op"
		if added > 0 {
			outcome = "partial"
		}
		trace.Complete(attributes, nil, outcome)
	} else if added == 0 {
		trace.Complete(attributes, nil, "no_op")
	} else {
		trace.Success(attributes, nil)
	}
	writeJSON(w, 200, map[string]any{"added": added, "skipped": skipped, "failed": failed, "message": "Expenses import completed.", "rows": results})
}

type LevelImportData struct {
	Sport   string `json:"sport"`
	Name    string `json:"name"`
	GameFee string `json:"gameFee"`
	Active  bool   `json:"active"`
}
type LevelPreviewRow struct {
	RowNumber int             `json:"rowNumber"`
	Valid     bool            `json:"valid"`
	Data      LevelImportData `json:"data"`
	Errors    []string        `json:"errors"`
}
type levelsImportPreview struct {
	TenantID  string
	SessionID string
	ExpiresAt time.Time
	Rows      []LevelPreviewRow
}

var levelsImportStore = struct {
	sync.Mutex
	Items map[string]levelsImportPreview
}{Items: make(map[string]levelsImportPreview)}

// Serialize level import commits so duplicate checks cover concurrent imports.
var levelsImportCommitMu sync.Mutex

func levelImportValue(value string) (string, error) {
	value = strings.TrimPrefix(strings.TrimSpace(value), "$")
	if !regexp.MustCompile(`^[0-9]+(\.[0-9]{1,2})?$`).MatchString(value) {
		return "", fmt.Errorf("must be a nonnegative number with at most two decimal places")
	}
	parts := strings.SplitN(value, ".", 2)
	whole := strings.TrimLeft(parts[0], "0")
	if whole == "" {
		whole = "0"
	}
	fraction := "00"
	if len(parts) == 2 {
		fraction = (parts[1] + "00")[:2]
	}
	if _, err := strconv.ParseInt(whole+fraction, 10, 64); err != nil {
		return "", fmt.Errorf("value is too large")
	}
	return whole + "." + fraction, nil
}
func levelImportLevel(data LevelImportData, tenantID string) (database.Level, error) {
	normalized, err := levelImportValue(data.GameFee)
	if err != nil {
		return database.Level{}, err
	}
	cents, err := strconv.ParseInt(strings.ReplaceAll(normalized, ".", ""), 10, 64)
	if err != nil {
		return database.Level{}, err
	}
	return database.Level{ID: primitive.NewObjectID().Hex(), Sport: data.Sport, Name: data.Name, GameFee: cents, Active: data.Active, TenantID: tenantID}, nil
}
func levelImportID(data LevelImportData) string {
	encoded, _ := json.Marshal([]string{data.Sport, data.Name})
	return string(encoded)
}
func validateLevelImportRow(rowNumber int, record []string) LevelPreviewRow {
	row := LevelPreviewRow{RowNumber: rowNumber, Errors: []string{}}
	if len(record) != 4 {
		row.Errors = append(row.Errors, "Expected 4 columns: sport,name,gameFee,active.")
		return row
	}
	d := LevelImportData{Sport: strings.TrimSpace(record[0]), Name: strings.TrimSpace(record[1]), GameFee: strings.TrimSpace(record[2])}
	if d.Sport == "" {
		row.Errors = append(row.Errors, "Sport is required.")
	}
	if d.Name == "" || utf8.RuneCountInString(d.Name) > 50 {
		row.Errors = append(row.Errors, "Level name is required and must not exceed 50 characters.")
	}
	if !regexp.MustCompile(`^[0-9]+\.[0-9]{2}$`).MatchString(d.GameFee) {
		row.Errors = append(row.Errors, "Game fee must be a nonnegative amount with two decimal places, for example 75.00.")
	} else if normalized, err := levelImportValue(d.GameFee); err != nil {
		row.Errors = append(row.Errors, "Game fee "+err.Error()+".")
	} else {
		d.GameFee = normalized
	}
	switch strings.ToLower(strings.TrimSpace(record[3])) {
	case "true":
		d.Active = true
	case "false":
		d.Active = false
	default:
		row.Errors = append(row.Errors, "Active must be true or false.")
	}
	row.Data = d
	row.Valid = len(row.Errors) == 0
	return row
}
func levelImportReference(ctx context.Context, tId, sport string) error {
	// Sports catalog is shared, matching LevelsCollection.validateLevelSport.
	err := database.Client.Database(database.GetMongoDbName()).Collection("sports").FindOne(ctx, bson.M{"name": sport}).Err()
	if errors.Is(err, mongo.ErrNoDocuments) {
		return fmt.Errorf("Sport %s does not exist.", sport)
	}
	if err != nil {
		return fmt.Errorf("Unable to verify sport.")
	}
	return nil
}
func PreviewLevelsImportHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	tId, err := getTenantId(r)
	if err != nil {
		writeJSONError(w, 401, "Sign in to import levels.")
		return
	}
	cookie, err := r.Cookie("rl_session")
	if err != nil {
		writeJSONError(w, 401, "Sign in to import levels.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVSize+oneMB)
	if err = r.ParseMultipartForm(maxCSVSize); err != nil {
		writeJSONError(w, 400, "Invalid upload or file exceeds 5 MB.")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, 400, "Choose a CSV file.")
		return
	}
	defer file.Close()
	if err = validateCSVFile(header); err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1
	columns, err := reader.Read()
	if err != nil || len(columns) != 4 {
		writeJSONError(w, 400, "Expected header: sport,name,gameFee,active.")
		return
	}
	expected := []string{"sport", "name", "gameFee", "active"}
	for i, name := range expected {
		if normalizeHeaderName(columns[i]) != normalizeHeaderName(name) {
			writeJSONError(w, 400, "Expected header: sport,name,gameFee,active.")
			return
		}
	}
	rows := []LevelPreviewRow{}
	valid := 0
	seen := map[string]bool{}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	for {
		record, e := reader.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			writeJSONError(w, 400, "Unable to read CSV. Check quotes and delimiters.")
			return
		}
		if isBlankCSVRecord(record) {
			continue
		}
		if len(rows) >= 10000 {
			writeJSONError(w, 400, "Import at most 10,000 level records at a time.")
			return
		}
		line, _ := reader.FieldPos(0)
		row := validateLevelImportRow(line, record)
		if row.Valid {
			if e = levelImportReference(ctx, tId, row.Data.Sport); e != nil {
				row.Errors = append(row.Errors, e.Error())
				row.Valid = false
			}
		}
		if row.Valid {
			id := levelImportID(row.Data)
			if seen[id] {
				row.Errors = append(row.Errors, "Duplicate level in this CSV file.")
				row.Valid = false
			} else {
				seen[id] = true
			}
		}
		if row.Valid {
			valid++
		}
		rows = append(rows, row)
	}
	token, err := generatePreviewToken()
	if err != nil {
		writeJSONError(w, 500, "Unable to create preview.")
		return
	}
	levelsImportStore.Lock()
	for key, p := range levelsImportStore.Items {
		if time.Now().After(p.ExpiresAt) {
			delete(levelsImportStore.Items, key)
		}
	}
	levelsImportStore.Items[token] = levelsImportPreview{TenantID: tId, SessionID: cookie.Value, ExpiresAt: time.Now().Add(previewExpiration), Rows: rows}
	levelsImportStore.Unlock()
	writeJSON(w, 200, map[string]any{"previewToken": token, "totalRows": len(rows), "validRows": valid, "invalidRows": len(rows) - valid, "rows": rows})
}
func CommitLevelsImportHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	tId, err := getTenantId(r)
	if err != nil {
		writeJSONError(w, 401, "Sign in to import levels.")
		return
	}
	cookie, err := r.Cookie("rl_session")
	if err != nil {
		writeJSONError(w, 401, "Sign in to import levels.")
		return
	}
	var request struct {
		PreviewToken    string `json:"previewToken"`
		DuplicateAction string `json:"duplicateAction"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil {
		writeJSONError(w, 400, "Invalid request.")
		return
	}
	if request.DuplicateAction == "" {
		request.DuplicateAction = "skip"
	}
	if request.DuplicateAction != "skip" && request.DuplicateAction != "stop" {
		writeJSONError(w, 400, "Duplicate action must be skip or stop.")
		return
	}
	levelsImportStore.Lock()
	preview, ok := levelsImportStore.Items[request.PreviewToken]
	if !ok || preview.TenantID != tId || preview.SessionID != cookie.Value || time.Now().After(preview.ExpiresAt) {
		levelsImportStore.Unlock()
		writeJSONError(w, 400, "Preview expired or unavailable. Preview the file again.")
		return
	}
	delete(levelsImportStore.Items, request.PreviewToken)
	levelsImportStore.Unlock()
	levelsImportCommitMu.Lock()
	defer levelsImportCommitMu.Unlock()
	var collection database.LevelsCollection
	if err = collection.Init(database.Client); err != nil {
		writeJSONError(w, 500, "Unable to initialize levels.")
		return
	}
	added, skipped, failed := 0, 0, 0
	trace := database.NewWriteTrace(r.Context(), "levels.import", "levels", tId, "", "", map[string]any{
		"recordCount": int64(len(preview.Rows)), "affectedCollections": []string{"levels"},
	})
	var writeErrors []error
	results := []map[string]any{}
	for _, row := range preview.Rows {
		state, message := "skipped", "Row contains validation errors."
		if !row.Valid {
			skipped++
			trace.EventForCollection("levels", database.LogLevelInfo, "level.import.item_skipped", "Level import item skipped validation", map[string]any{
				"sport": row.Data.Sport, "level": row.Data.Name,
			})
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			err = levelImportReference(ctx, tId, row.Data.Sport)
			if err == nil {
				lookup := collection.Coll.FindOne(ctx, bson.M{"tenantId": tId, "sport": row.Data.Sport, "name": row.Data.Name}).Err()
				if lookup == nil {
					skipped++
					message = "Level already exists."
					if request.DuplicateAction == "stop" {
						outcome := "no_op"
						if added > 0 {
							outcome = "partial"
						}
						trace.Complete(map[string]any{
							"insertedCount": int64(added), "skippedCount": int64(skipped + 1),
						}, nil, outcome)
						results = append(results, map[string]any{"rowNumber": row.RowNumber, "status": state, "message": message})
						cancel()
						writeJSON(w, 200, map[string]any{"added": added, "skipped": skipped, "failed": failed, "message": "Import stopped at a duplicate. Earlier rows may have been added.", "rows": results})
						return
					}
					trace.EventForCollection("levels", database.LogLevelInfo, "level.import.item_skipped", "Duplicate level import item skipped", map[string]any{
						"sport": row.Data.Sport, "level": row.Data.Name,
					})
				} else if !errors.Is(lookup, mongo.ErrNoDocuments) {
					err = lookup
				} else {
					var level database.Level
					level, err = levelImportLevel(row.Data, tId)
					if err == nil {
						var result *mongo.InsertOneResult
						result, err = collection.Coll.InsertOne(ctx, level) // Preserve exported active=false; Add forces active=true.
						if err == nil {
							trace.EventForCollectionWithMongoID("levels", database.LogLevelInfo, "level.import.item_inserted", "Level import item inserted", map[string]any{
								"sport": level.Sport, "level": level.Name,
							}, result.InsertedID)
						}
					}
					if err == nil {
						added++
						state = "added"
						message = "Level added."
					}
				}
			}
			cancel()
			if err != nil {
				failed++
				writeErrors = append(writeErrors, err)
				trace.DiagnosticForCollection("levels", "level.import.item_failed", "Level import item failed", err, map[string]any{
					"sport": row.Data.Sport, "level": row.Data.Name,
				})
				state = "failed"
				message = "Unable to import level."
				log.Printf("level import row %d failed: category=%s", row.RowNumber, database.SafeErrorCategory(err))
			}
		}
		results = append(results, map[string]any{"rowNumber": row.RowNumber, "status": state, "message": message})
	}
	attributes := map[string]any{
		"insertedCount": int64(added), "skippedCount": int64(skipped), "failedCount": int64(failed),
	}
	if failed > 0 {
		outcome := "failed"
		if added > 0 {
			outcome = "partial"
		}
		trace.Failure(errors.Join(writeErrors...), attributes, outcome)
	} else if skipped > 0 {
		outcome := "no_op"
		if added > 0 {
			outcome = "partial"
		}
		trace.Complete(attributes, nil, outcome)
	} else if added == 0 {
		trace.Complete(attributes, nil, "no_op")
	} else {
		trace.Success(attributes, nil)
	}
	writeJSON(w, 200, map[string]any{"added": added, "skipped": skipped, "failed": failed, "message": "Levels import completed.", "rows": results})
}

type PaymentImportData struct {
	PaymentID       string `json:"paymentId"`
	PaymentDate     string `json:"paymentDate"`
	TaxYear         string `json:"taxYear"`
	PaymentAmt      string `json:"paymentAmt"`
	Association     string `json:"association"`
	GameIDs         string `json:"gameIds"`
	DeductionAmount string `json:"deductionAmount"`
	DeductionType   string `json:"deductionType"`
}
type PaymentPreviewRow struct {
	RowNumber int               `json:"rowNumber"`
	Valid     bool              `json:"valid"`
	Data      PaymentImportData `json:"data"`
	Errors    []string          `json:"errors"`
}
type paymentsImportPreview struct {
	TenantID  string
	SessionID string
	ExpiresAt time.Time
	Rows      []PaymentPreviewRow
}

var paymentsImportStore = struct {
	sync.Mutex
	Items map[string]paymentsImportPreview
}{Items: make(map[string]paymentsImportPreview)}

// Serialize payment import commits so duplicate checks cover concurrent imports.
var paymentsImportCommitMu sync.Mutex

func paymentImportValue(value string) (string, error) {
	value = strings.TrimPrefix(strings.TrimSpace(value), "$")
	if !regexp.MustCompile(`^[0-9]+(\.[0-9]{1,2})?$`).MatchString(value) {
		return "", fmt.Errorf("must be a nonnegative number with at most two decimal places")
	}
	parts := strings.SplitN(value, ".", 2)
	whole := strings.TrimLeft(parts[0], "0")
	if whole == "" {
		whole = "0"
	}
	fraction := "00"
	if len(parts) == 2 {
		fraction = (parts[1] + "00")[:2]
	}
	if _, err := strconv.ParseInt(whole+fraction, 10, 64); err != nil {
		return "", fmt.Errorf("value is too large")
	}
	return whole + "." + fraction, nil
}
func paymentImportDescriptor(data PaymentImportData) model.PaymentDescriptor {
	return model.PaymentDescriptor{PaymentId: data.PaymentID, PaymentDate: data.PaymentDate, TaxYear: data.TaxYear,
		PaymentAmt: strings.TrimPrefix(data.PaymentAmt, "$"), Association: data.Association, GameIds: strings.ReplaceAll(data.GameIDs, ",", ";"),
		DeductionAmount: strings.TrimPrefix(data.DeductionAmount, "$"), DeductionType: data.DeductionType}
}
func paymentImportID(data PaymentImportData) string {
	encoded, _ := json.Marshal([]string{data.Association, data.PaymentID})
	return string(encoded)
}
func paymentImportGameIDs(value string) ([]int64, error) {
	result := []int64{}
	seen := map[int64]bool{}
	for _, part := range strings.Split(value, ",") {
		id, err := strconv.ParseInt(strings.TrimSpace(part), 10, 64)
		if err != nil || id <= 0 || seen[id] {
			return nil, fmt.Errorf("Game IDs must be distinct positive integers separated by commas.")
		}
		seen[id] = true
		result = append(result, id)
	}
	return result, nil
}
func validatePaymentImportRow(rowNumber int, record []string) PaymentPreviewRow {
	row := PaymentPreviewRow{RowNumber: rowNumber, Errors: []string{}}
	if len(record) != 6 && len(record) != 8 {
		row.Errors = append(row.Errors, "Expected 6 legacy columns or 8 columns including deductionAmount and deductionType.")
		return row
	}
	d := PaymentImportData{PaymentID: strings.TrimSpace(record[0]), PaymentDate: strings.TrimSpace(record[1]), TaxYear: strings.TrimSpace(record[2]), PaymentAmt: strings.TrimSpace(record[3]), Association: strings.TrimSpace(record[4]), GameIDs: strings.TrimSpace(record[5])}
	if len(record) == 8 {
		d.DeductionAmount = strings.TrimSpace(record[6])
		d.DeductionType = strings.TrimSpace(record[7])
	}
	if d.PaymentID == "" {
		row.Errors = append(row.Errors, "Payment ID is required.")
	}
	dt, err := time.Parse("1/2/2006", d.PaymentDate)
	if err != nil {
		row.Errors = append(row.Errors, "A valid payment date in m/d/yyyy format is required.")
	} else {
		d.PaymentDate = dt.Format("1/2/2006")
		if d.TaxYear == "" {
			d.TaxYear = strconv.Itoa(dt.Year())
		}
	}
	year, err := strconv.Atoi(d.TaxYear)
	if err != nil || len(d.TaxYear) != 4 || year < utils.MinTaxYear || year > utils.MaxTaxYear {
		row.Errors = append(row.Errors, fmt.Sprintf("Tax year must be between %d and %d.", utils.MinTaxYear, utils.MaxTaxYear))
	}
	if !regexp.MustCompile(`^\$?[0-9]+\.[0-9]{2}$`).MatchString(d.PaymentAmt) {
		row.Errors = append(row.Errors, "Payment amount must have two decimal places, for example 92.00 or $92.00.")
	} else if amount, e := paymentImportValue(d.PaymentAmt); e != nil {
		row.Errors = append(row.Errors, "Payment amount "+e.Error()+".")
	} else {
		d.PaymentAmt = "$" + amount
	}
	if d.DeductionAmount != "" {
		if amount, e := paymentImportValue(d.DeductionAmount); e != nil {
			row.Errors = append(row.Errors, "Deduction amount "+e.Error()+".")
		} else {
			d.DeductionAmount = amount
		}
	}
	if cents, expenseType, e := database.NormalizePaymentDeduction(d.DeductionAmount, d.DeductionType); e != nil {
		row.Errors = append(row.Errors, e.Error()+".")
	} else if cents > 0 {
		d.DeductionAmount = utils.ConvertInt64ToAmtStr(cents)
		d.DeductionType = expenseType
	} else {
		d.DeductionAmount = ""
		d.DeductionType = ""
	}
	if d.Association == "" {
		row.Errors = append(row.Errors, "Association is required.")
	}
	ids, err := paymentImportGameIDs(d.GameIDs)
	if err != nil {
		row.Errors = append(row.Errors, err.Error())
	} else {
		parts := []string{}
		for _, id := range ids {
			parts = append(parts, strconv.FormatInt(id, 10))
		}
		d.GameIDs = strings.Join(parts, ",")
	}
	row.Data = d
	row.Valid = len(row.Errors) == 0
	return row
}
func paymentImportReference(ctx context.Context, tId string, data PaymentImportData) error {
	if err := expenseImportReference(ctx, tId, data.Association); err != nil {
		return err
	}
	ids, err := paymentImportGameIDs(data.GameIDs)
	if err != nil {
		return err
	}
	for _, id := range ids {
		var game struct {
			Status string `bson:"status"`
		}
		err = database.Client.Database(database.GetMongoDbName()).Collection("games").FindOne(ctx, bson.M{"tenantId": tId, "association": data.Association, "gameId": id}).Decode(&game)
		if errors.Is(err, mongo.ErrNoDocuments) {
			return fmt.Errorf("Game %d was not found for association %s.", id, data.Association)
		}
		if err != nil {
			return fmt.Errorf("Unable to verify game %d.", id)
		}
		if game.Status != "Completed" {
			return fmt.Errorf("Game %d must be Completed before importing a payment.", id)
		}
		n, e := database.Client.Database(database.GetMongoDbName()).Collection("payments").CountDocuments(ctx, bson.M{"tenantId": tId, "association": data.Association, "gameIds": id})
		if e != nil {
			return fmt.Errorf("Unable to check existing payments.")
		}
		if n > 0 {
			return fmt.Errorf("Game %d already belongs to a payment.", id)
		}
	}
	total, err := database.GetGameFee(ids, tId, "", data.Association)
	if err != nil {
		return fmt.Errorf("Unable to calculate game fees.")
	}
	amount, err := paymentImportValue(data.PaymentAmt)
	if err != nil {
		return err
	}
	cents, err := strconv.ParseInt(strings.ReplaceAll(amount, ".", ""), 10, 64)
	if err != nil {
		return err
	}
	deduction, _, err := database.NormalizePaymentDeduction(data.DeductionAmount, data.DeductionType)
	if err != nil {
		return err
	}
	if deduction > total {
		return fmt.Errorf("Payment deduction exceeds selected-game earnings.")
	}
	expectedDeposit := total - deduction
	if expectedDeposit < 0 || expectedDeposit != cents {
		return fmt.Errorf("Payment amount does not match expected deposit: expected %s.", utils.ConvertInt64ToAmtStr(expectedDeposit))
	}
	return nil
}
func PreviewPaymentsImportHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	tId, err := getTenantId(r)
	if err != nil {
		writeJSONError(w, 401, "Sign in to import payments.")
		return
	}
	cookie, err := r.Cookie("rl_session")
	if err != nil {
		writeJSONError(w, 401, "Sign in to import payments.")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxCSVSize+oneMB)
	if err = r.ParseMultipartForm(maxCSVSize); err != nil {
		writeJSONError(w, 400, "Invalid upload or file exceeds 5 MB.")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeJSONError(w, 400, "Choose a CSV file.")
		return
	}
	defer file.Close()
	if err = validateCSVFile(header); err != nil {
		writeJSONError(w, 400, err.Error())
		return
	}

	reader := csv.NewReader(file)
	reader.FieldsPerRecord = -1
	columns, err := reader.Read()
	if err != nil || (len(columns) != 6 && len(columns) != 8) {
		writeJSONError(w, 400, "Expected the legacy six-column payment header or the eight-column header including deductionAmount and deductionType.")
		return
	}
	expected := []string{"paymentId", "paymentDate", "taxYear", "paymentAmt", "association", "gameIds(comma-separated)"}
	if len(columns) == 8 {
		expected = append(expected, "deductionAmount", "deductionType")
	}
	for i, name := range expected {
		if normalizeHeaderName(columns[i]) != normalizeHeaderName(name) {
			writeJSONError(w, 400, "Payment CSV headers must match the six-column legacy format or the eight-column format including deductionAmount and deductionType.")
			return
		}
	}
	rows := []PaymentPreviewRow{}
	valid := 0
	seen := map[string]bool{}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	for {
		record, e := reader.Read()
		if e == io.EOF {
			break
		}
		if e != nil {
			writeJSONError(w, 400, "Unable to read CSV. Check quotes and delimiters.")
			return
		}
		if isBlankCSVRecord(record) {
			continue
		}
		if len(rows) >= 10000 {
			writeJSONError(w, 400, "Import at most 10,000 payment records at a time.")
			return
		}
		line, _ := reader.FieldPos(0)
		row := validatePaymentImportRow(line, record)
		if row.Valid {
			if e = paymentImportReference(ctx, tId, row.Data); e != nil {
				row.Errors = append(row.Errors, e.Error())
				row.Valid = false
			}
		}
		if row.Valid {
			id := paymentImportID(row.Data)
			if seen[id] {
				row.Errors = append(row.Errors, "Duplicate payment in this CSV file.")
				row.Valid = false
			} else {
				seen[id] = true
			}
		}
		if row.Valid {
			valid++
		}
		rows = append(rows, row)
	}
	token, err := generatePreviewToken()
	if err != nil {
		writeJSONError(w, 500, "Unable to create preview.")
		return
	}
	paymentsImportStore.Lock()
	for key, p := range paymentsImportStore.Items {
		if time.Now().After(p.ExpiresAt) {
			delete(paymentsImportStore.Items, key)
		}
	}
	paymentsImportStore.Items[token] = paymentsImportPreview{TenantID: tId, SessionID: cookie.Value, ExpiresAt: time.Now().Add(previewExpiration), Rows: rows}
	paymentsImportStore.Unlock()
	writeJSON(w, 200, map[string]any{"previewToken": token, "totalRows": len(rows), "validRows": valid, "invalidRows": len(rows) - valid, "rows": rows})
}
func CommitPaymentsImportHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeJSONError(w, 405, "Method not allowed.")
		return
	}
	tId, err := getTenantId(r)
	if err != nil {
		writeJSONError(w, 401, "Sign in to import payments.")
		return
	}
	cookie, err := r.Cookie("rl_session")
	if err != nil {
		writeJSONError(w, 401, "Sign in to import payments.")
		return
	}
	var request struct {
		PreviewToken    string `json:"previewToken"`
		DuplicateAction string `json:"duplicateAction"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil {
		writeJSONError(w, 400, "Invalid request.")
		return
	}
	if request.DuplicateAction == "" {
		request.DuplicateAction = "skip"
	}
	if request.DuplicateAction != "skip" && request.DuplicateAction != "stop" {
		writeJSONError(w, 400, "Duplicate action must be skip or stop.")
		return
	}
	paymentsImportStore.Lock()
	preview, ok := paymentsImportStore.Items[request.PreviewToken]
	if !ok || preview.TenantID != tId || preview.SessionID != cookie.Value || time.Now().After(preview.ExpiresAt) {
		paymentsImportStore.Unlock()
		writeJSONError(w, 400, "Preview expired or unavailable. Preview the file again.")
		return
	}
	delete(paymentsImportStore.Items, request.PreviewToken)
	paymentsImportStore.Unlock()
	paymentsImportCommitMu.Lock()
	defer paymentsImportCommitMu.Unlock()
	collection := database.Client.Database(database.GetMongoDbName()).Collection("payments")
	added, skipped, failed := 0, 0, 0
	results := []map[string]any{}
	for _, row := range preview.Rows {
		state, message := "skipped", "Row contains validation errors."
		if !row.Valid {
			skipped++
		} else {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			err = nil
			if err == nil {
				lookup := collection.FindOne(ctx, bson.M{"tenantId": tId, "association": row.Data.Association, "paymentId": row.Data.PaymentID}).Err()
				if lookup == nil {
					skipped++
					message = "Payment already exists."
					if request.DuplicateAction == "stop" {
						results = append(results, map[string]any{"rowNumber": row.RowNumber, "status": state, "message": message})
						cancel()
						writeJSON(w, 200, map[string]any{"added": added, "skipped": skipped, "failed": failed, "message": "Import stopped at a duplicate. Earlier rows may have been added.", "rows": results})
						return
					}
				} else if !errors.Is(lookup, mongo.ErrNoDocuments) {
					err = fmt.Errorf("Unable to check existing payments.")
				} else {
					err = paymentImportReference(ctx, tId, row.Data)
					if err != nil {
						cancel()
						failed++
						results = append(results, map[string]any{"rowNumber": row.RowNumber, "status": "failed", "message": err.Error()})
						continue
					}
					descriptor := paymentImportDescriptor(row.Data)
					saved, errorsCount, _, saveErrors := database.InsertPaymentDocs(ctx, []model.PaymentDescriptor{descriptor}, database.GetMongoDbName(), "payments", tId)
					added += saved
					if errorsCount > 0 || saved != 1 {
						err = fmt.Errorf("Payment could not be fully imported: %v", saveErrors)
						if saved > 0 {
							state = "failed"
							message = "Payment saved, but some game status updates failed. Check the payment and games before retrying."
						}
					} else {
						state = "added"
						message = "Payment added and games marked Paid."
					}

				}
			}
			cancel()
			if err != nil {
				failed++
				state = "failed"
				if message == "Row contains validation errors." {
					message = "Unable to import payment. Check the payment and games before retrying."
				}
				log.Printf("payment import row %d: %v", row.RowNumber, err)
			}
		}
		results = append(results, map[string]any{"rowNumber": row.RowNumber, "status": state, "message": message})
	}
	writeJSON(w, 200, map[string]any{"added": added, "skipped": skipped, "failed": failed, "message": "Payments import completed.", "rows": results})
}
