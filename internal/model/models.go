package model

import "time"

var ModelsVersion string = "ref-ledger-models-v2.1.0"

type User struct {
	// Missing means an existing account created before email confirmation.
	EmailVerified   *bool      `bson:"emailVerified,omitempty" json:"emailVerified,omitempty"`
	EmailVerifiedAt *time.Time `bson:"emailVerifiedAt,omitempty" json:"emailVerifiedAt,omitempty"`
	Username        string     `bson:"username" json:"username"`
	PasswordHash    string     `bson:"passwordHash" json:"-"`
	TenantID        string     `bson:"tenantId" json:"tenantId"`
	Role            string     `bson:"role" json:"role"`
	CreatedAt       time.Time  `bson:"createdAt" json:"createdAt"`
	Name            string     `bson:"name" json:"name"`
}

type Session struct {
	Client    string `bson:"client,omitempty" json:"-"`
	SessionID string `bson:"sessionId" json:"sessionId"`
	// TargetID is a random, non-secret ID used only to target announcements.
	TargetID          string    `bson:"targetId,omitempty" json:"-"`
	Username          string    `bson:"username" json:"username"`
	TenantID          string    `bson:"tenantId" json:"tenantId"`
	Role              string    `bson:"role" json:"role"`
	ExpiresAt         time.Time `bson:"expiresAt" json:"expiresAt"`
	CreatedAt         time.Time `bson:"createdAt,omitempty" json:"-"`
	LastActivityAt    time.Time `bson:"lastActivityAt,omitempty" json:"-"`
	IdleTimeoutMillis int64     `bson:"idleTimeoutMillis,omitempty" json:"-"`
}

type ExpenseDescriptor struct {
	Version     string `bson:"-" json:"version"`
	ExpenseId   string
	Date        string
	Type        string
	Amount      string
	Mileage     string
	Association string
	GameId      string
	Description string
	TaxYear     string
	Source      string
	PaymentRef  string
}

type ExpenseDoc struct {
	Version     string `bson:"-" json:"version"`
	ExpenseId   string `bson:"expenseId,omitempty"`
	Date        string `bson:"date,omitempty"`
	Type        string `bson:"type,omitempty"`
	Amount      int64  `bson:"amount,omitempty"`
	Mileage     int64  `bson:"mileage,omitempty"`
	Association string `bson:"association,omitempty"`
	GameId      int64  `bson:"gameId,omitempty"`
	Description string `bson:"description,omitempty"`
	TaxYear     string `bson:"taxYear,omitempty"`
	TenantId    string `bson:"tenantId,omitempty"`
	Source      string `bson:"source,omitempty"`
	PaymentRef  string `bson:"paymentRef,omitempty"`
}

type EFilters struct {
	Association string
	GameId      string
	ExpenseType string
	FromDate    string
	ToDate      string
	TaxYear     string
}

type ExpenseFilter struct {
	Association []string `json:"association,omitempty"`
	GameId      []int64  `json:"gameId,omitempty"`
	ExpenseType []string `json:"type,omitempty"`
	Date        *Date    `json:"date,omitempty"`
	TaxYear     string   `json:"taxYear,omitempty"`
}

type PaymentDescriptor struct {
	Version         string `bson:"-" json:"version"`
	PaymentId       string
	PaymentDate     string
	PaymentAmt      string
	Association     string
	GameIds         string
	TaxYear         string
	DeductionAmount string
	DeductionType   string
}

type PaymentDoc struct {
	Version         string  `bson:"-" json:"version"`
	PaymentId       string  `bson:"paymentId,omitempty"`
	PaymentDate     string  `bson:"paymentDate,omitempty"`
	PaymentAmt      int64   `bson:"paymentAmt,omitempty"`
	Association     string  `bson:"association,omitempty"`
	GameIds         []int64 `bson:"gameIds,omitempty"`
	TenantId        string  `bson:"tenantId,omitempty"`
	TaxYear         int     `bson:"taxYear,omitempty"`
	DeductionAmount int64   `bson:"deductionAmount,omitempty"`
	DeductionType   string  `bson:"deductionType,omitempty"`
}

type PaymentRegistryFilter struct {
	PaymentId   string
	Date        string
	Association string
	Amount      int64
	GameIds     []int64
	TenantId    string
	TaxYear     string
}

type ExpenseRegistryFilter struct {
	ExpenseId   string
	Date        string
	Type        string
	Association string
	Amount      int64
	Description string
	TenantId    string
	TaxYear     string
}

type OfficialDescriptor struct {
	OfficialId  int
	FirstName   string
	LastName    string
	Phone       string
	Association string
}

type OfficialDoc struct {
	OfficialId  int    `bson:"officialId,omitempty"`
	FirstName   string `bson:"firstName,omitempty"`
	LastName    string `bson:"lastName,omitempty"`
	Phone       string `bson:"phone,omitempty"`
	Association string `bson:"association,omitempty"`
}

// GameOfficialDoc is one assignment in a game's variable-length officials array.
// OfficialId is the decimal official ID; an empty string means Unassigned.
// Title, DisplayOrder, and Name are server-populated snapshots for historical games.

type GameOfficialDoc struct {
	AssociationOverride bool   `bson:"-" json:"associationOverride,omitempty"`
	RoleId              string `bson:"roleId" json:"roleId"`
	Title               string `bson:"title" json:"title"`
	DisplayOrder        int    `bson:"displayOrder" json:"displayOrder"`
	OfficialId          string `bson:"officialId" json:"officialId"`
	Name                string `bson:"name" json:"name"`
}

// GameOfficialFilter matches a role and official within the SAME array entry.
// Leave RoleId empty to match the official in any role; Title is an optional fallback.

type GameOfficialFilter struct {
	RoleId     string `json:"roleId,omitempty"`
	Title      string `json:"title,omitempty"`
	OfficialId string `json:"officialId,omitempty"`
}

type GameDescriptor struct {
	Version     string            `bson:"-" json:"version"`
	Officials   []GameOfficialDoc `json:"Officials"`
	GameId      string
	Date        string
	Time        string
	Sport       string
	Site        string
	Field       string
	NumOfGames  string
	Level       string
	Home        string
	Visitor     string
	GameFee     string
	TravelPay   string
	AssignorFee string
	Association string
	Status      string
	Assignor    string
	TaxYear     string
	Notes       string
}

type GameDoc struct {
	AlertAt      time.Time         `bson:"pendingAlertAt,omitempty" json:"-"`
	Version      string            `bson:"-" json:"version"`
	Officials    []GameOfficialDoc `bson:"officials" json:"officials"`
	GameId       int64             `bson:"gameId,omitempty"`
	Date         string            `bson:"date,omitempty"`
	Time         string            `bson:"time,omitempty"`
	GameDateTime time.Time         `bson:"gameDateTime,omitempty"`
	Sport        string            `bson:"sport,omitempty"`
	Site         string            `bson:"site,omitempty"`
	Field        string            `bson:"field,omitempty"`
	NumOfGames   int64             `bson:"numOfGames,omitempty"`
	Level        string            `bson:"level,omitempty"`
	Home         string            `bson:"home,omitempty"`
	Visitor      string            `bson:"visitor,omitempty"`
	GameFee      int64             `bson:"gameFee"`
	TravelPay    int64             `bson:"travelPay"`
	AssignorFee  int64             `bson:"assignorFee"`
	Deductions   int64             `bson:"deductions"`
	Association  string            `bson:"association,omitempty"`
	Status       string            `bson:"status,omitempty"`
	Assignor     string            `bson:"assignor,omitempty"`
	TenantId     string            `bson:"tenantId"`
	TaxYear      string            `bson:"taxYear,omitempty"`
	Notes        string            `bson:"notes"`
}

type JsonDoc struct {
	Officials   []GameOfficialDoc `json:"officials"`
	GameId      int64             `json:"gameId"`
	TaxYear     string            `json:"taxYear"`
	Date        string            `json:"date"`
	Time        string            `json:"time"`
	Sport       string            `json:"sport"`
	Site        string            `json:"site"`
	Field       string            `json:"field"`
	NumOfGames  int64             `json:"numOfGames"`
	Level       string            `json:"level"`
	Home        string            `json:"home"`
	Visitor     string            `json:"visitor"`
	GameFee     string            `json:"gameFee"`
	TravelPay   string            `json:"travelPay"`
	AssignorFee string            `json:"assignorFee"`
	Association string            `json:"association"`
	Status      string            `json:"status"`
	Assignor    string            `json:"assignor"`
	Notes       string            `json:"notes"`
}

type Filter struct {
	Field string
	Value []string
}

type Date struct {
	From string `json:"from,omitempty"`
	To   string `json:"to,omitempty"`
}

type GFilters struct {
	Status      string
	Association string
	GameId      string
	FromDate    string
	ToDate      string
	Official    string
	Site        string
	Sport       string
	Level       string
	Home        string
	Visitor     string
	GameFee     string
	TenantId    string
	TaxYear     string
}

type GameFilter struct {
	Officials   []GameOfficialFilter `json:"officials,omitempty"`
	Status      []string             `json:"status,omitempty"`
	Association []string             `json:"association,omitempty"`
	GameId      []int64              `json:"gameId,omitempty"`
	Date        *Date                `json:"date,omitempty"`
	Referee     string               `json:"referee,omitempty"`
	U1          string               `json:"u1,omitempty"`
	U2          string               `json:"u2,omitempty"`
	Site        []string             `json:"site,omitempty"`
	Sport       []string             `json:"sport,omitempty"`
	Level       []string             `json:"level,omitempty"`
	Home        string               `json:"home,omitempty"`
	Visitor     string               `json:"visitor,omitempty"`
	Assignor    []string             `json:"assignor,omitempty"`
	Official    []string             `json:"official,omitempty"`
	ECO         []string             `json:"eco,omitempty"`
	BeginDate   string               `json:"beginDate,omitempty"`
	EndDate     string               `json:"endDate,omitempty"`
	TenantId    string               `json:"tenantId"`
	TaxYear     string               `json:"taxYear,omitempty"`
}

type Config struct {
	AppName  string         `json:"appName"`
	Version  string         `json:"version"`
	UserName string         `json:"user"`
	Password string         `json:"pwd"`
	Features FeaturesConfig `json:"features"`
}

type FeaturesConfig struct {
	EnableDeleteOnCancel bool   `json:"enableDeleteOnCancel"`
	LogFile              string `json:"logFile"`
	DbUpdateLog          string `json:"dbUpdateLog"`
}

type HtmlResponse struct {
	Version     string            `bson:"-" json:"version"`
	Officials   []GameOfficialDoc `json:"officials" bson:"officials"`
	GameId      int64             `json:"gameId" bson:"gameId,omitempty"`
	Date        string            `json:"date" bson:"date,omitempty"`
	Time        string            `json:"time" bson:"time,omitempty"`
	Sport       string            `json:"sport" bson:"sport,omitempty"`
	Site        string            `json:"site" bson:"site,omitempty"`
	Field       string            `json:"field" bson:"field,omitempty"`
	NumOfGames  int64             `json:"numOfGames" bson:"numOfGames,omitempty"`
	Level       string            `json:"level" bson:"level,omitempty"`
	Home        string            `json:"home" bson:"home,omitempty"`
	Visitor     string            `json:"visitor" bson:"visitor,omitempty"`
	GameFee     int64             `json:"gameFee" bson:"gameFee,omitempty"`
	TravelPay   int64             `json:"travelPay" bson:"travelPay,omitempty"`
	AssignorFee int64             `json:"assignorFee" bson:"assignorFee,omitempty"`
	Association string            `json:"association" bson:"association,omitempty"`
	Status      string            `json:"status" bson:"status,omitempty"`
	Assignor    string            `json:"assignor" bson:"assignor,omitempty"`
	TaxYear     string            `json:"taxYear" bson:"taxYear,omitempty"`
	Notes       string            `json:"notes" bson:"notes"`
}

type OfficialDetailsView struct {
	OfficialId int64  `json:"OfficialId"`
	Name       string `json:"Name"`
	Phone      string `json:"Phone"`
	Email      string `json:"Email"`
}

type OfficialView struct {
	RoleId       string `json:"RoleId"`
	Title        string `json:"Title"`
	DisplayOrder int    `json:"DisplayOrder"`
	OfficialId   int64  `json:"OfficialId"`
	Name         string `json:"Name"`
}

type GameView struct {
	Version       string         `bson:"-" json:"version"`
	GameId        int64          `json:"GameId"`
	Date          string         `json:"Date"`
	Time          string         `json:"Time"`
	Sport         string         `json:"Sport"`
	Site          string         `json:"Site"`
	SiteAddress   string         `json:"SiteAddress,omitempty"`
	Field         string         `json:"Field"`
	NumOfGames    int64          `json:"NumOfGames"`
	Level         string         `json:"Level"`
	Home          string         `json:"Home"`
	Visitor       string         `json:"Visitor"`
	GameFee       string         `json:"GameFee"`
	Association   string         `json:"Association"`
	Status        string         `json:"Status"`
	Officials     []OfficialView `json:"Officials"`
	ECO           string         `json:"ECO"`
	Assignor      string         `json:"Assignor"`
	TravelPay     string         `json:"TravelPay"`
	AssignorFee   string         `json:"AssignorFee"`
	TotalEarnings string         `json:"TotalEarnings"`
	TaxYear       string         `json:"TaxYear"`
	Notes         string         `json:"Notes"`
}

type ExpenseReportRow struct {
	Date        string
	ExpenseId   string
	Association string
	Type        string
	Mileage     string
	Amount      string
	Description string
	TaxYear     string
}

type ExpenseReportData struct {
	Title         string
	SubTitle      string
	Rows          []ExpenseReportRow
	TotalMileage  string
	TotalExpenses string
}

type UserRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
	Name     string `json:"name"`
}

type FinancialReport struct {
	Association   string `json:"association"`
	GrossIncome   int64  `json:"grossIncome"`
	TotalExpenses int64  `json:"totalExpenses"`
	NetIncome     int64  `json:"netIncome"`
	TotalMileage  int64  `json:"totalMileage"`
	TaxYear       string `json:"taxYear"`
}

type FinancialReportResponse struct {
	Association   string `json:"association"`
	GrossIncome   string `json:"grossIncome"`
	TotalExpenses string `json:"totalExpenses"`
	NetIncome     string `json:"netIncome"`
	TotalMileage  string `json:"totalMileage"`
	TaxYear       string `json:"taxYear"`
}

type RevenueReport struct {
	Association       string `json:"association"`
	NumOfGames        int64  `json:"numOfGames"`
	TotGameFees       int64  `json:"totGameFees"`
	TotTravelPay      int64  `json:"totTravelPay"`
	GrossRevenue      int64  `json:"grossRevenue"`
	TotAssignorFees   int64  `json:"totAssignorFees"`
	PayrollDeductions int64  `json:"payrollDeductions"`
	NetRevenue        int64  `json:"netRevenue"`
	TaxYear           string `json:"taxYear"`
}

type RevenueReportResponse struct {
	Association       string `json:"association"`
	NumOfGames        string `json:"numOfGames"`
	TotGameFees       string `json:"totGameFees"`
	TotTravelPay      string `json:"totTravelPay"`
	GrossRevenue      string `json:"grossRevenue"`
	TotAssignorFees   string `json:"totAssignorFees"`
	PayrollDeductions string `json:"payrollDeductions"`
	NetRevenue        string `json:"netRevenue"`
	TaxYear           string `json:"taxYear"`
}

type ExpenseReport struct {
	Association   string `json:"association"`
	Food          int64  `json:"food"`
	Dues          int64  `json:"dues"`
	CampFees      int64  `json:"campFees"`
	Equipment     int64  `json:"equipment"`
	Mileage       int64  `json:"mileage"`
	TotalExpenses int64  `json:"totalExpenses"`
	TaxYear       string `json:"taxYear"`
}

type ExpenseReportResponse struct {
	Association   string `json:"association"`
	Food          string `json:"food"`
	Dues          string `json:"dues"`
	CampFees      string `json:"campFees"`
	Equipment     string `json:"equipment"`
	Mileage       string `json:"mileage"`
	TotalExpenses string `json:"totalExpenses"`
	TaxYear       string `json:"taxYear"`
}

type AccountsReceivableReport struct {
	Association        string  `json:"association"`
	AccountsReceivable int64   `json:"accountsReceivable"`
	GameIds            []int64 `json:"gameIds"`
}

type AccountsReceivableReportResponse struct {
	Association        string  `json:"association"`
	AccountsReceivable string  `json:"accountsReceivable"`
	GameIds            []int64 `json:"gameIds"`
}

type ReconciliationReport struct {
	Association    string  `json:"association"`
	PaymentId      string  `json:"paymentId"`
	PaymentAmt     int64   `json:"paymentAmt"`
	PaymentDate    string  `json:"paymentDate"`
	TaxYear        string  `json:"taxYear"`
	CalculatedAmt  int64   `json:"calculatedAmt"`
	Status         string  `json:"status"`
	PaymentGameIds []int64 `json:"paymentGameIds"`
}

type ReconciliationReportResponse struct {
	Association    string  `json:"association"`
	PaymentId      string  `json:"paymentId"`
	PaymentAmt     string  `json:"paymentAmt"`
	PaymentDate    string  `json:"paymentDate"`
	TaxYear        string  `json:"taxYear"`
	CalculatedAmt  string  `json:"calculatedAmt"`
	Status         string  `json:"status"`
	PaymentGameIds []int64 `json:"paymentGameIds"`
}

type OfficialRole struct {
	RoleId       string `bson:"roleId" json:"roleId"`
	Title        string `bson:"title" json:"title"`
	DisplayOrder int    `bson:"displayOrder" json:"displayOrder"`
	Active       bool   `bson:"active" json:"active"`
}

type OfficialRolesRequest struct {
	Sport string         `bson:"sport" json:"sport"`
	Roles []OfficialRole `bson:"roles" json:"roles"`
}

type Report1099 struct {
	Taxyear     int    `json:"taxYear"`
	Association string `json:"association"`
	Amount      int64  `json:"amount"`
}

type ReportResponse1099 struct {
	Taxyear     int    `json:"taxYear"`
	Association string `json:"association"`
	Amount      string `json:"amount"`
}
