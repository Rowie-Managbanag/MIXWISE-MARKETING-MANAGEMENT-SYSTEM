package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
	dbgen "mixwise/backend/internal/db"
)

type Server struct {
	db      *pgxpool.Pool
	queries dbgen.Querier
	secret  []byte
}

type User struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Username string `json:"username"`
	Role     string `json:"role"`
}

type Claims struct {
	UserID int64  `json:"user_id"`
	Role   string `json:"role"`
	jwt.RegisteredClaims
}

type transferRequestItem struct {
	ProductID int64 `json:"product_id"`
	Quantity  int   `json:"quantity"`
}

type stockTransferItem struct {
	ProductID int64  `json:"product_id"`
	Product   string `json:"product"`
	Quantity  int    `json:"quantity"`
}

type stockTransferRecord struct {
	ID              int64               `json:"id"`
	SourceLocation  string              `json:"source_location"`
	Destination     string              `json:"destination_location"`
	Status          string              `json:"status"`
	RequestedBy     string              `json:"requested_by"`
	ReleasedBy      string              `json:"released_by"`
	ReceivedBy      string              `json:"received_by"`
	RejectedBy      string              `json:"rejected_by"`
	RejectionReason string              `json:"rejection_reason"`
	RequestedAt     time.Time           `json:"requested_at"`
	ReleasedAt      *time.Time          `json:"released_at"`
	ReceivedAt      *time.Time          `json:"received_at"`
	RejectedAt      *time.Time          `json:"rejected_at"`
	Items           []stockTransferItem `json:"items"`
}

func optionalTimestamp(value pgtype.Timestamptz) *time.Time {
	if !value.Valid {
		return nil
	}
	timestamp := value.Time
	return &timestamp
}

func validTransferItems(items []transferRequestItem) bool {
	if len(items) == 0 {
		return false
	}
	seen := make(map[int64]struct{}, len(items))
	for _, item := range items {
		if item.ProductID <= 0 || item.Quantity <= 0 {
			return false
		}
		if _, exists := seen[item.ProductID]; exists {
			return false
		}
		seen[item.ProductID] = struct{}{}
	}
	return true
}

func transferRoleAllowed(role, action string) bool {
	switch action {
	case "request":
		return role == "owner" || role == "store_cashier"
	case "release", "reject":
		return role == "owner" || role == "warehouse_cashier"
	case "receive":
		return role == "owner" || role == "store_cashier"
	default:
		return false
	}
}

func advanceRoleAllowed(role, action string) bool {
	switch action {
	case "request", "disburse":
		return role == "owner" || role == "warehouse_cashier" || role == "store_cashier"
	case "approve", "reject":
		return role == "owner"
	default:
		return false
	}
}

func parseCents(value string) (int64, error) {
	if value == "" || strings.TrimSpace(value) != value {
		return 0, fmt.Errorf("invalid amount")
	}
	negative := strings.HasPrefix(value, "-")
	if negative {
		value = value[1:]
	}
	parts := strings.Split(value, ".")
	if len(parts) > 2 || parts[0] == "" || len(parts[0]) > 10 {
		return 0, fmt.Errorf("invalid amount")
	}
	for _, digit := range parts[0] {
		if digit < '0' || digit > '9' {
			return 0, fmt.Errorf("invalid amount")
		}
	}
	whole, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount")
	}
	fraction := "00"
	if len(parts) == 2 {
		if len(parts[1]) == 0 || len(parts[1]) > 2 {
			return 0, fmt.Errorf("invalid amount")
		}
		for _, digit := range parts[1] {
			if digit < '0' || digit > '9' {
				return 0, fmt.Errorf("invalid amount")
			}
		}
		fraction = parts[1] + strings.Repeat("0", 2-len(parts[1]))
	}
	minor, err := strconv.ParseInt(fraction, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid amount")
	}
	cents := whole*100 + minor
	if negative {
		cents = -cents
	}
	return cents, nil
}

func formatCents(amount int64) string {
	sign := ""
	if amount < 0 {
		sign = "-"
		amount = -amount
	}
	return fmt.Sprintf("%s%d.%02d", sign, amount/100, amount%100)
}

func calculatePayrollCents(gross, wageBalance, outstandingAdvances int64) (int64, int64, int64, error) {
	if gross <= 0 || outstandingAdvances < 0 {
		return 0, 0, 0, fmt.Errorf("invalid payroll amounts")
	}
	availableGross := wageBalance + outstandingAdvances
	if gross > availableGross {
		return 0, 0, 0, fmt.Errorf("gross payout exceeds available wages")
	}
	deduction := gross
	if deduction > outstandingAdvances {
		deduction = outstandingAdvances
	}
	net := gross - deduction
	return deduction, net, wageBalance - net, nil
}

func validBottleReturnQuantity(requested, sold, alreadyReturned int) bool {
	return requested > 0 && sold >= 0 && alreadyReturned >= 0 &&
		alreadyReturned <= sold && requested <= sold-alreadyReturned
}

func calculateBottleRefundCents(depositPerBottle int64, quantity int) (int64, error) {
	if depositPerBottle <= 0 || quantity <= 0 ||
		int64(quantity) > (1<<63-1)/depositPerBottle {
		return 0, fmt.Errorf("invalid bottle refund amounts")
	}
	return depositPerBottle * int64(quantity), nil
}

var cashDenominationCents = map[string]int64{
	"1000": 100000, "500": 50000, "200": 20000, "100": 10000,
	"50": 5000, "20": 2000, "10": 1000, "5": 500, "1": 100,
	"0.25": 25, "0.10": 10, "0.05": 5, "0.01": 1,
}

func calculateCashCountCents(counts map[string]int64) (int64, error) {
	const maxMoneyCents int64 = 999999999999
	var total int64
	for denomination, count := range counts {
		value, ok := cashDenominationCents[denomination]
		if !ok || count < 0 || count > (maxMoneyCents-total)/value {
			return 0, fmt.Errorf("invalid cash denomination count")
		}
		total += count * value
	}
	return total, nil
}

func normalizeEmployeeAcknowledgment(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if value == "" || len([]rune(value)) > 100 {
		return "", false
	}
	return value, true
}

func legacyHTTPHandler(handler http.HandlerFunc) gin.HandlerFunc {
	return func(c *gin.Context) {
		for _, param := range c.Params {
			c.Request.SetPathValue(param.Key, param.Value)
		}
		handler(c.Writer, c.Request)
	}
}

type reportFilters struct {
	StartDate *time.Time
	EndDate   *time.Time
	Location  string
}

func parseReportFilters(startText, endText, location string, now time.Time) (reportFilters, error) {
	if location == "" {
		location = "all"
	}
	if location != "all" && location != "store" && location != "warehouse" {
		return reportFilters{}, fmt.Errorf("location must be all, store, or warehouse")
	}

	filters := reportFilters{Location: location}
	parseDate := func(value string) (*time.Time, error) {
		if value == "" {
			return nil, nil
		}
		date, err := time.Parse("2006-01-02", value)
		if err != nil || date.Format("2006-01-02") != value {
			return nil, fmt.Errorf("dates must use YYYY-MM-DD format")
		}
		return &date, nil
	}
	var err error
	filters.StartDate, err = parseDate(startText)
	if err != nil {
		return reportFilters{}, err
	}
	filters.EndDate, err = parseDate(endText)
	if err != nil {
		return reportFilters{}, err
	}
	if filters.StartDate == nil && filters.EndDate == nil {
		start := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, now.Location())
		end := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
		filters.StartDate = &start
		filters.EndDate = &end
	}
	if filters.StartDate != nil && filters.EndDate != nil && filters.EndDate.Before(*filters.StartDate) {
		return reportFilters{}, fmt.Errorf("end date cannot be before start date")
	}
	return filters, nil
}

func main() {
	databaseURL := env("DATABASE_URL", "postgres://mixwise:mixwise@localhost:5432/mixwise?sslmode=disable")
	db, err := pgxpool.New(context.Background(), databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()

	for i := 0; i < 20; i++ {
		if err := db.Ping(context.Background()); err == nil {
			break
		}
		time.Sleep(time.Second)
	}

	s := &Server{
		db:      db,
		queries: dbgen.New(db),
		secret:  []byte(env("JWT_SECRET", "development-secret")),
	}
	s.ensureOwner()

	router := gin.New()
	router.Use(gin.Logger(), gin.Recovery())
	register := func(path string, handler http.HandlerFunc) {
		router.Any(path, legacyHTTPHandler(handler))
	}
	register("/api/health", s.cors(s.health))
	register("/api/auth/login", s.cors(s.login))
	register("/api/me", s.cors(s.requireAuth(s.me)))
	register("/api/dashboard", s.cors(s.requireAuth(s.dashboard)))
	register("/api/products", s.cors(s.requireAuth(s.products)))
	register("/api/inventory", s.cors(s.requireAuth(s.inventory)))
	register("/api/stock-transactions", s.cors(s.requireAuth(s.requireRole("owner", s.stockTransactions))))
	register("/api/inventory-counts", s.cors(s.requireAuth(s.requireRole("owner", s.inventoryCounts))))
	register("/api/sales", s.cors(s.requireAuth(s.sales)))
	register("/api/transfers", s.cors(s.requireAuth(s.transfers)))
	register("/api/transfers/:id/release", s.cors(s.requireAuth(s.releaseTransfer)))
	register("/api/transfers/:id/receive", s.cors(s.requireAuth(s.receiveTransfer)))
	register("/api/transfers/:id/reject", s.cors(s.requireAuth(s.rejectTransfer)))
	register("/api/employees", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.employees))))
	register("/api/attendance", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.attendance))))
	register("/api/expenses", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.expenses))))
	register("/api/users", s.cors(s.requireAuth(s.requireRole("owner", s.users))))
	register("/api/customers", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier"}, s.customers))))
	register("/api/suppliers", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier"}, s.suppliers))))
	register("/api/supplier-prices", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier"}, s.supplierPrices))))
	register("/api/purchases", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier"}, s.purchases))))
	register("/api/purchase-order-approvals", s.cors(s.requireAuth(s.requireRole("owner", s.approvePurchaseOrder))))
	register("/api/bottle-returns", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.bottleReturns))))
	register("/api/damaged-stock", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.damagedStock))))
	register("/api/deliveries", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier"}, s.deliveries))))
	register("/api/shifts", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.shifts))))
	register("/api/shifts/audit", s.cors(s.requireAuth(s.requireRole("owner", s.auditShiftCash))))
	register("/api/cash-audits", s.cors(s.requireAuth(s.requireRole("owner", s.cashDrawerAudits))))
	register("/api/advances", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.advances))))
	register("/api/advances/:id/approve", s.cors(s.requireAuth(s.approveAdvance)))
	register("/api/advances/:id/reject", s.cors(s.requireAuth(s.rejectAdvance)))
	register("/api/advances/:id/disburse", s.cors(s.requireAuth(s.disburseAdvance)))
	register("/api/payroll", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.payroll))))
	register("/api/reports", s.cors(s.requireAuth(s.requireRole("owner", s.reports))))

	port := env("PORT", "8080")
	log.Printf("Mixwise API listening on :%s", port)
	log.Fatal(router.Run(":" + port))
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func (s *Server) ensureOwner() {
	hash, _ := bcrypt.GenerateFromPassword([]byte("owner123"), bcrypt.DefaultCost)
	err := s.queries.EnsureOwner(context.Background(), string(hash))
	if err != nil {
		log.Printf("could not ensure owner account: %v", err)
	}
}

func (s *Server) cors(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", env("FRONTEND_URL", "*"))
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var input struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}

	record, err := s.queries.GetUserForLogin(r.Context(), input.Username)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(record.PasswordHash), []byte(input.Password)) != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid username or password"})
		return
	}
	user := User{ID: record.ID, Name: record.Name, Username: record.Username, Role: record.Role}

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		UserID: user.ID,
		Role:   user.Role,
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(12 * time.Hour)),
		},
	})
	signed, err := token.SignedString(s.secret)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create token"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"token": signed, "user": user})
}

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		if len(auth) < 8 || auth[:7] != "Bearer " {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		token, err := jwt.ParseWithClaims(auth[7:], &Claims{}, func(token *jwt.Token) (any, error) {
			if token.Method != jwt.SigningMethodHS256 {
				return nil, fmt.Errorf("unexpected signing method")
			}
			return s.secret, nil
		})
		if err != nil || !token.Valid {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func (s *Server) requireRole(roles string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if claims.Role != roles {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "insufficient role"})
			return
		}
		next(w, r)
	}
}

func (s *Server) requireOneOfRoles(allowedRoles []string, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		for _, role := range allowedRoles {
			if claims.Role == role {
				next(w, r)
				return
			}
		}
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "insufficient role"})
	}
}

func (s *Server) audit(r *http.Request, action, entityType string, entityID int64, details string) {
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		return
	}
	if err := s.queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: action, EntityType: entityType,
		EntityID: entityID, Details: details,
	}); err != nil {
		log.Printf("could not write audit log: %v", err)
	}
}

func (s *Server) recordStockTransaction(r *http.Request, queries dbgen.Querier, location string, productID int64, transactionType string, quantity int, reference string, unitCost *float64) error {
	claims, ok := claimsFromRequest(r, s.secret)
	var cashierID pgtype.Int8
	if ok {
		cashierID = pgtype.Int8{Int64: claims.UserID, Valid: true}
	}
	var unitCostValue pgtype.Float8
	if unitCost != nil {
		unitCostValue = pgtype.Float8{Float64: *unitCost, Valid: true}
	}
	return queries.CreateStockTransaction(r.Context(), dbgen.CreateStockTransactionParams{
		Location: location, ProductID: productID, TransactionType: transactionType,
		Quantity: int64(quantity), Reference: reference, UnitCost: unitCostValue,
		CreatedBy: cashierID,
	})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	record, err := s.queries.GetActiveUser(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	user := User{ID: record.ID, Name: record.Name, Username: record.Username, Role: record.Role}
	writeJSON(w, http.StatusOK, user)
}

func claimsFromRequest(r *http.Request, secret []byte) (*Claims, bool) {
	auth := r.Header.Get("Authorization")
	if len(auth) < 8 {
		return nil, false
	}
	token, err := jwt.ParseWithClaims(auth[7:], &Claims{}, func(token *jwt.Token) (any, error) { return secret, nil })
	if err != nil || !token.Valid {
		return nil, false
	}
	claims, ok := token.Claims.(*Claims)
	return claims, ok
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	todaySales, err := s.queries.GetTodaySales(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	monthSales, err := s.queries.GetMonthSales(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	stockUnits, err := s.queries.GetInventoryUnits(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	advanceTotal, err := s.queries.GetActiveAdvanceBalance(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"today_sales": todaySales, "month_sales": monthSales,
		"stock_units": stockUnits, "active_advances": advanceTotal,
	})
}

func (s *Server) products(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListActiveProducts(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, product := range rows {
			items = append(items, map[string]any{
				"id": product.ID, "name": product.Name, "category": product.Category,
				"retail_price": product.RetailPrice, "wholesale_price": product.WholesalePrice,
				"bottle_deposit": product.BottleDeposit, "reorder_level": product.ReorderLevel,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok || claims.Role != "owner" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can create products"})
			return
		}
		var p struct {
			Name, Category                             string
			RetailPrice, WholesalePrice, BottleDeposit float64
			ReorderLevel                               int
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		err := s.queries.CreateProduct(r.Context(), dbgen.CreateProductParams{
			Name: p.Name, Category: p.Category, RetailPrice: p.RetailPrice,
			WholesalePrice: p.WholesalePrice, BottleDeposit: p.BottleDeposit,
			ReorderLevel: int64(p.ReorderLevel),
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]string{"message": "product created"})
		return
	}
	if r.Method == http.MethodPut {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok || claims.Role != "owner" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can update products"})
			return
		}
		var p struct {
			ID             int64   `json:"id"`
			RetailPrice    float64 `json:"retail_price"`
			WholesalePrice float64 `json:"wholesale_price"`
			BottleDeposit  float64 `json:"bottle_deposit"`
			ReorderLevel   int     `json:"reorder_level"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		err := s.queries.UpdateProductPrices(r.Context(), dbgen.UpdateProductPricesParams{
			RetailPrice: p.RetailPrice, WholesalePrice: p.WholesalePrice,
			BottleDeposit: p.BottleDeposit, ReorderLevel: int64(p.ReorderLevel), ID: p.ID,
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "updated", "product", p.ID, "selling prices or deposit updated")
		writeJSON(w, 200, map[string]string{"message": "product updated"})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) inventory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
		return
	}
	rows, err := s.queries.ListInventory(r.Context())
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, item := range rows {
		items = append(items, map[string]any{
			"location": item.Location, "product": item.Name, "quantity": item.Quantity,
			"empty_bottles": item.EmptyBottles, "reorder_level": item.ReorderLevel,
		})
	}
	writeJSON(w, 200, items)
}

func (s *Server) stockTransactions(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	rows, err := s.queries.ListRecentStockTransactions(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load stock movement ledger"})
		return
	}
	items := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		items = append(items, map[string]any{
			"id": row.ID, "location": row.Location, "product": row.Product,
			"transaction_type": row.TransactionType, "quantity": row.Quantity,
			"reference": row.Reference, "unit_cost": row.UnitCost,
			"has_unit_cost": row.HasUnitCost, "recorded_by": row.RecordedBy,
			"created_at": row.CreatedAt.Time.Format(time.RFC3339),
		})
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) inventoryCounts(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListInventoryCountAudits(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load inventory count audits"})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			items = append(items, map[string]any{
				"id": row.ID, "location": row.Location, "product": row.Product,
				"system_quantity": row.SystemQuantity, "physical_quantity": row.PhysicalQuantity,
				"discrepancy": row.Discrepancy, "recorded_by": row.RecordedBy,
				"created_at": row.CreatedAt,
			})
		}
		writeJSON(w, http.StatusOK, items)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var input struct {
		Location         string `json:"location"`
		ProductID        int64  `json:"product_id"`
		PhysicalQuantity int64  `json:"physical_quantity"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil ||
		(input.Location != "store" && input.Location != "warehouse") ||
		input.ProductID <= 0 || input.PhysicalQuantity < 0 || input.PhysicalQuantity > math.MaxInt32 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid location, product, and physical quantity are required"})
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start inventory count"})
		return
	}
	defer tx.Rollback(r.Context())
	queries := dbgen.New(tx)
	if _, err = queries.GetActiveProductForInventoryCount(r.Context(), input.ProductID); errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "active product not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not validate product"})
		return
	}
	if err = queries.EnsureInventoryCountRow(r.Context(), dbgen.EnsureInventoryCountRowParams{
		Location: input.Location, ProductID: input.ProductID,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not prepare inventory count"})
		return
	}
	systemQuantity, err := queries.LockInventoryCountQuantity(r.Context(), dbgen.LockInventoryCountQuantityParams{
		Location: input.Location, ProductID: input.ProductID,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load recorded stock quantity"})
		return
	}
	discrepancy := input.PhysicalQuantity - int64(systemQuantity)
	id, err := queries.CreateInventoryCountAudit(r.Context(), dbgen.CreateInventoryCountAuditParams{
		Location: input.Location, ProductID: input.ProductID,
		SystemQuantity: int64(systemQuantity), PhysicalQuantity: input.PhysicalQuantity,
		Discrepancy: discrepancy, RecordedBy: claims.UserID,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save inventory count"})
		return
	}
	details := fmt.Sprintf("%s stock count for product %d: system %d, physical %d, discrepancy %+d",
		input.Location, input.ProductID, systemQuantity, input.PhysicalQuantity, discrepancy)
	if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: "counted", EntityType: "inventory_count",
		EntityID: id, Details: details,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record inventory count audit"})
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save inventory count"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": id, "system_quantity": systemQuantity,
		"physical_quantity": input.PhysicalQuantity, "discrepancy": discrepancy,
	})
}

func validAuthorizedSukiPrice(basePrice, discountPercent, requestedPrice float64) bool {
	if discountPercent <= 0 || requestedPrice <= 0 ||
		math.Round(requestedPrice*100)/100 != requestedPrice {
		return false
	}
	minimumPrice := math.Round(basePrice*(1-discountPercent/100)*100) / 100
	return requestedPrice >= minimumPrice && requestedPrice <= basePrice
}

func (s *Server) sales(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListRecentSales(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, sale := range rows {
			items = append(items, map[string]any{
				"id": sale.ID, "sale_type": sale.SaleType, "location": sale.Location,
				"subtotal": sale.Subtotal, "discount": sale.Discount,
				"bottle_deposit": sale.BottleDeposit, "total": sale.Total,
				"status": sale.Status, "created_at": sale.CreatedAt,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			SaleType   string `json:"sale_type"`
			Location   string `json:"location"`
			CustomerID *int64 `json:"customer_id"`
			Items      []struct {
				ProductID       int64    `json:"product_id"`
				Quantity        int      `json:"quantity"`
				ReturnedBottles int      `json:"returned_bottles"`
				UnitPrice       *float64 `json:"unit_price"`
			} `json:"items"`
			Paid bool `json:"paid"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.Items) == 0 || !input.Paid {
			writeJSON(w, 400, map[string]string{"error": "sale requires items and completed payment"})
			return
		}
		if input.SaleType != "retail" && input.SaleType != "wholesale" {
			writeJSON(w, 400, map[string]string{"error": "invalid sale type"})
			return
		}
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		if input.Location == "store" && claims.Role == "warehouse_cashier" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "warehouse cashier cannot process store sales"})
			return
		}
		if input.Location == "warehouse" && claims.Role == "store_cashier" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "store cashier cannot process warehouse sales"})
			return
		}

		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer tx.Rollback(r.Context())
		queries := dbgen.New(tx)
		var subtotal, discount, bottleDeposit float64
		type saleItem struct {
			name        string
			id          int64
			quantity    int
			price       float64
			basePrice   float64
			discount    float64
			manualPrice bool
			deposit     float64
			returned    int
		}
		items := make([]saleItem, 0, len(input.Items))
		for _, item := range input.Items {
			var stock, available int
			var price, deposit float64
			var productName string
			if input.Location == "store" {
				product, queryErr := queries.GetStoreSaleProduct(r.Context(), item.ProductID)
				err = queryErr
				stock, price, deposit, productName = int(product.Quantity), product.UnitPrice, product.BottleDeposit, product.Name
			} else {
				product, queryErr := queries.GetWarehouseSaleProduct(r.Context(), item.ProductID)
				err = queryErr
				stock, price, deposit, productName = int(product.Quantity), product.UnitPrice, product.BottleDeposit, product.Name
			}
			if err != nil {
				if !errors.Is(err, pgx.ErrNoRows) {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load product stock"})
					return
				}
				writeJSON(w, 400, map[string]string{"error": "product or stock location not found"})
				return
			}
			if item.Quantity > stock {
				writeJSON(w, http.StatusBadRequest, map[string]any{
					"error":              fmt.Sprintf("requested quantity exceeds available stock; %d available", stock),
					"available_quantity": stock,
				})
				return
			}
			if item.ReturnedBottles < 0 || item.ReturnedBottles > item.Quantity {
				writeJSON(w, 400, map[string]string{"error": "returned bottle count must be between zero and quantity"})
				return
			}
			basePrice := price
			line := basePrice * float64(item.Quantity)
			subtotal += line
			sukiDiscount := 0.0
			if input.SaleType == "wholesale" && input.CustomerID != nil {
				sukiDiscount, err = queries.GetActiveCustomerDiscount(r.Context(), *input.CustomerID)
				if err == nil {
					price = math.Round(basePrice*(1-sukiDiscount/100)*100) / 100
				} else if !errors.Is(err, pgx.ErrNoRows) {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load customer discount"})
					return
				}
			}
			if item.UnitPrice != nil {
				if input.SaleType != "wholesale" || input.Location != "warehouse" ||
					input.CustomerID == nil || !validAuthorizedSukiPrice(basePrice, sukiDiscount, *item.UnitPrice) {
					writeJSON(w, http.StatusBadRequest, map[string]string{"error": "unit price override must be within the approved Suki discount"})
					return
				}
				price = *item.UnitPrice
			}
			lineDiscount := (basePrice - price) * float64(item.Quantity)
			discount += lineDiscount
			bottleDeposit += deposit * float64(item.Quantity-item.ReturnedBottles)
			available = stock - item.Quantity
			if err = queries.UpdateInventoryForSale(r.Context(), dbgen.UpdateInventoryForSaleParams{
				Quantity: int64(available), ReturnedBottles: int64(item.ReturnedBottles),
				Location: input.Location, ProductID: item.ProductID,
			}); err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			items = append(items, saleItem{
				name: productName, id: item.ProductID, quantity: item.Quantity,
				price: price, basePrice: basePrice, discount: lineDiscount,
				manualPrice: item.UnitPrice != nil, deposit: deposit, returned: item.ReturnedBottles,
			})
		}
		total := subtotal - discount + bottleDeposit
		var customerID pgtype.Int8
		if input.CustomerID != nil {
			customerID = pgtype.Int8{Int64: *input.CustomerID, Valid: true}
		}
		saleRecord, err := queries.CreateSale(r.Context(), dbgen.CreateSaleParams{
			SaleType: input.SaleType, Location: input.Location, CustomerID: customerID,
			CashierID: claims.UserID, Subtotal: subtotal, Discount: discount,
			BottleDeposit: bottleDeposit, Total: total,
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		saleID := saleRecord.ID
		for _, item := range items {
			err = queries.CreateSaleItem(r.Context(), dbgen.CreateSaleItemParams{
				SaleID: saleID, ProductID: item.id, Quantity: int64(item.quantity),
				UnitPrice: item.price, LineTotal: item.price * float64(item.quantity),
				ReturnedBottles: int64(item.returned), BottleDeposit: item.deposit,
			})
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			if err = s.recordStockTransaction(r, queries, input.Location, item.id, "sale", -item.quantity, fmt.Sprintf("sale:%d", saleID), nil); err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			if item.returned > 0 {
				if err = s.recordStockTransaction(r, queries, input.Location, item.id, "bottle_exchange", item.returned, fmt.Sprintf("sale:%d", saleID), nil); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record exchanged bottle movement"})
					return
				}
			}
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		receiptItems := make([]map[string]any, 0, len(items))
		for _, item := range items {
			receiptItems = append(receiptItems, map[string]any{
				"product": item.name, "quantity": item.quantity,
				"unit_price": item.price, "base_unit_price": item.basePrice,
				"line_total": item.price * float64(item.quantity),
				"discount":   item.discount, "manual_price_override": item.manualPrice,
				"returned_bottles":  item.returned,
				"deposit_collected": item.deposit * float64(item.quantity-item.returned),
			})
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"id": saleID, "sale_type": input.SaleType, "location": input.Location,
			"subtotal": subtotal, "discount": discount, "bottle_deposit": bottleDeposit,
			"total": total, "items": receiptItems,
			"issued_at": saleRecord.CreatedAt.Time.Format(time.RFC3339),
		})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) transfers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rows, err := s.queries.ListStockTransferItems(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfers"})
			return
		}
		transfers := make([]*stockTransferRecord, 0)
		byID := make(map[int64]*stockTransferRecord)
		for _, row := range rows {
			item := stockTransferItem{
				ProductID: row.ProductID,
				Product:   row.Product,
				Quantity:  int(row.Quantity),
			}
			record, exists := byID[row.ID]
			if !exists {
				record = &stockTransferRecord{
					ID:              row.ID,
					SourceLocation:  row.SourceLocation,
					Destination:     row.DestinationLocation,
					Status:          row.Status,
					RequestedBy:     row.RequestedBy,
					ReleasedBy:      row.ReleasedBy,
					ReceivedBy:      row.ReceivedBy,
					RejectedBy:      row.RejectedBy,
					RejectionReason: row.RejectionReason,
					RequestedAt:     row.RequestedAt.Time,
					ReleasedAt:      optionalTimestamp(row.ReleasedAt),
					ReceivedAt:      optionalTimestamp(row.ReceivedAt),
					RejectedAt:      optionalTimestamp(row.RejectedAt),
					Items:           make([]stockTransferItem, 0),
				}
				byID[row.ID] = record
				transfers = append(transfers, record)
			}
			record.Items = append(record.Items, item)
		}
		writeJSON(w, http.StatusOK, transfers)
	case http.MethodPost:
		s.requestTransfer(w, r)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) requestTransfer(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Items []transferRequestItem `json:"items"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&input); err != nil || !validTransferItems(input.Items) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "transfer requires unique products and positive quantities"})
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !transferRoleAllowed(claims.Role, "request") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner or store cashier can request transfers"})
		return
	}

	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start transfer request"})
		return
	}
	defer tx.Rollback(r.Context())
	queries := dbgen.New(tx)

	transferID, err := queries.CreateStockTransfer(r.Context(), claims.UserID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create transfer request"})
		return
	}
	for _, item := range input.Items {
		_, err := queries.AddStockTransferItem(r.Context(), dbgen.AddStockTransferItemParams{
			TransferID: transferID, ProductID: item.ProductID, Quantity: int64(item.Quantity),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "transfer product not found or inactive"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not add transfer item"})
			return
		}
	}
	if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: "requested", EntityType: "stock_transfer",
		EntityID: transferID, Details: "stock transfer requested",
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record transfer audit"})
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save transfer request"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": transferID, "status": "requested"})
}

func transferIDFromRequest(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid transfer id"})
		return 0, false
	}
	return id, true
}

func transferStatus(queries dbgen.Querier, ctx context.Context, id int64) (string, bool, error) {
	status, err := queries.GetStockTransferStatusForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return status, true, nil
}

func loadTransferItems(queries dbgen.Querier, ctx context.Context, id int64) ([]transferRequestItem, error) {
	rows, err := queries.LoadStockTransferItems(ctx, id)
	if err != nil {
		return nil, err
	}
	items := make([]transferRequestItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, transferRequestItem{ProductID: row.ProductID, Quantity: int(row.Quantity)})
	}
	return items, nil
}

func (s *Server) releaseTransfer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	id, ok := transferIDFromRequest(w, r)
	if !ok {
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !transferRoleAllowed(claims.Role, "release") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner or warehouse cashier can release transfers"})
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start transfer release"})
		return
	}
	defer tx.Rollback(r.Context())
	queries := dbgen.New(tx)
	status, exists, err := transferStatus(queries, r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfer"})
		return
	}
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "transfer not found"})
		return
	}
	if status != "requested" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "only requested transfers can be released"})
		return
	}
	items, err := loadTransferItems(queries, r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfer items"})
		return
	}
	reference := fmt.Sprintf("transfer:%d", id)
	for _, item := range items {
		_, err = queries.ReleaseWarehouseInventory(r.Context(), dbgen.ReleaseWarehouseInventoryParams{
			Quantity: int64(item.Quantity), ProductID: item.ProductID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "insufficient warehouse stock for transfer"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update warehouse inventory"})
			return
		}
		if err = s.recordStockTransaction(r, queries, "warehouse", item.ProductID, "transfer_out", -item.Quantity, reference, nil); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record warehouse movement"})
			return
		}
	}
	if err = queries.MarkStockTransferReleased(r.Context(), dbgen.MarkStockTransferReleasedParams{
		ActorID: claims.UserID, ID: id,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not release transfer"})
		return
	}
	if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: "released", EntityType: "stock_transfer",
		EntityID: id, Details: "warehouse stock released",
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record transfer audit"})
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save transfer release"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "released"})
}

func (s *Server) receiveTransfer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	id, ok := transferIDFromRequest(w, r)
	if !ok {
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !transferRoleAllowed(claims.Role, "receive") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner or store cashier can receive transfers"})
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start transfer receipt"})
		return
	}
	defer tx.Rollback(r.Context())
	queries := dbgen.New(tx)
	status, exists, err := transferStatus(queries, r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfer"})
		return
	}
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "transfer not found"})
		return
	}
	if status != "released" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "only released transfers can be received"})
		return
	}
	items, err := loadTransferItems(queries, r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfer items"})
		return
	}
	reference := fmt.Sprintf("transfer:%d", id)
	for _, item := range items {
		err = queries.AddStoreInventory(r.Context(), dbgen.AddStoreInventoryParams{
			ProductID: item.ProductID, Quantity: int64(item.Quantity),
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update store inventory"})
			return
		}
		if err = s.recordStockTransaction(r, queries, "store", item.ProductID, "transfer_in", item.Quantity, reference, nil); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record store movement"})
			return
		}
	}
	if err = queries.MarkStockTransferReceived(r.Context(), dbgen.MarkStockTransferReceivedParams{
		ActorID: claims.UserID, ID: id,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not complete transfer"})
		return
	}
	if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: "received", EntityType: "stock_transfer",
		EntityID: id, Details: "store receipt confirmed",
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record transfer audit"})
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save transfer receipt"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "completed"})
}

func (s *Server) rejectTransfer(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	id, ok := transferIDFromRequest(w, r)
	if !ok {
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !transferRoleAllowed(claims.Role, "reject") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner or warehouse cashier can reject transfers"})
		return
	}
	var input struct {
		Reason string `json:"reason"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid rejection reason"})
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start transfer rejection"})
		return
	}
	defer tx.Rollback(r.Context())
	queries := dbgen.New(tx)
	status, exists, err := transferStatus(queries, r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfer"})
		return
	}
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "transfer not found"})
		return
	}
	if status != "requested" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "only requested transfers can be rejected"})
		return
	}
	if err = queries.RejectStockTransfer(r.Context(), dbgen.RejectStockTransferParams{
		ActorID: claims.UserID, Reason: input.Reason, ID: id,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not reject transfer"})
		return
	}
	if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: "rejected", EntityType: "stock_transfer",
		EntityID: id, Details: input.Reason,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record transfer audit"})
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save transfer rejection"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "rejected"})
}

func (s *Server) employees(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListEmployees(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, employee := range rows {
			items = append(items, map[string]any{
				"id": employee.ID, "name": employee.Name, "role": employee.Role,
				"daily_rate": employee.DailyRate, "wage_balance": employee.WageBalance,
				"active": employee.Active,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if claims.Role != "owner" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can create employee profiles"})
			return
		}
		var body struct {
			Name      string  `json:"name"`
			Role      string  `json:"role"`
			DailyRate float64 `json:"daily_rate"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil ||
			strings.TrimSpace(body.Name) == "" ||
			(body.Role != "laborer" && body.Role != "driver" && body.Role != "saleslady" && body.Role != "cashier") ||
			body.DailyRate < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid employee name, role, and non-negative daily wage are required"})
			return
		}
		err := s.queries.CreateEmployee(r.Context(), dbgen.CreateEmployeeParams{
			Name: strings.TrimSpace(body.Name), Role: body.Role, DailyRate: body.DailyRate,
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]string{"message": "employee created"})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) attendance(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListAttendance(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load attendance history"})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, row := range rows {
			var timeIn, timeOut any
			var hoursWorked any
			if row.TimeIn.Valid {
				timeIn = row.TimeIn.Time.Format(time.RFC3339)
			}
			if row.TimeOut.Valid {
				timeOut = row.TimeOut.Time.Format(time.RFC3339)
			}
			if row.TimeIn.Valid && row.TimeOut.Valid {
				hoursWorked = math.Round(row.TimeOut.Time.Sub(row.TimeIn.Time).Hours()*100) / 100
			}
			items = append(items, map[string]any{
				"id": row.ID, "employee": row.Employee, "work_date": row.WorkDate,
				"time_in": timeIn, "time_out": timeOut, "hours_worked": hoursWorked,
				"half_day": row.HalfDay, "net_wage": row.NetWage,
			})
		}
		writeJSON(w, http.StatusOK, items)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
		return
	}
	var input struct {
		EmployeeID int64 `json:"employee_id"`
		HalfDay    bool  `json:"half_day"`
		Out        bool  `json:"out"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid request"})
		return
	}
	if input.Out {
		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer tx.Rollback(r.Context())
		queries := dbgen.New(tx)
		netWage, err := queries.CloseAttendance(r.Context(), dbgen.CloseAttendanceParams{
			HalfDay: input.HalfDay, EmployeeID: input.EmployeeID,
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "no attendance time-in found for today"})
			return
		}
		netWageCents, err := parseCents(netWage)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "attendance wage is invalid"})
			return
		}
		if err = queries.AddAttendanceWageBalance(r.Context(), dbgen.AddAttendanceWageBalanceParams{
			AmountCents: netWageCents, EmployeeID: input.EmployeeID,
		}); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	} else {
		err := s.queries.RecordAttendance(r.Context(), input.EmployeeID)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, 200, map[string]string{"message": "attendance recorded"})
}

func (s *Server) expenses(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListRecentExpenses(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, expense := range rows {
			items = append(items, map[string]any{
				"id": expense.ID, "location": expense.Location, "amount": expense.Amount,
				"purpose": expense.Purpose, "created_at": expense.CreatedAt,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			Location string  `json:"location"`
			Purpose  string  `json:"purpose"`
			Amount   float64 `json:"amount"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Amount <= 0 {
			writeJSON(w, 400, map[string]string{"error": "invalid expense"})
			return
		}
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		err := s.queries.CreatePettyExpense(r.Context(), dbgen.CreatePettyExpenseParams{
			Location: input.Location, Amount: input.Amount, Purpose: input.Purpose,
			CashierID: claims.UserID,
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]string{"message": "expense recorded"})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) users(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rows, err := s.queries.ListUsers(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, user := range rows {
			items = append(items, map[string]any{
				"id": user.ID, "name": user.Name, "username": user.Username,
				"role": user.Role, "active": user.Active,
			})
		}
		writeJSON(w, 200, items)
	case http.MethodPost:
		var input struct {
			Name, Username, Password, Role string
		}
		input.Name = ""
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		if input.Role != "owner" && input.Role != "warehouse_cashier" && input.Role != "store_cashier" {
			writeJSON(w, 400, map[string]string{"error": "invalid role"})
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(input.Password), bcrypt.DefaultCost)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": "could not secure password"})
			return
		}
		var id int64
		id, err = s.queries.CreateUser(r.Context(), dbgen.CreateUserParams{
			Name: input.Name, Username: input.Username, PasswordHash: string(hash), Role: input.Role,
		})
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "created", "user", id, "employee account created")
		writeJSON(w, 201, map[string]any{"id": id})
	case http.MethodPut:
		var input struct {
			ID     int64  `json:"id"`
			Role   string `json:"role"`
			Active *bool  `json:"active"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		if input.Role != "" {
			if err := s.queries.UpdateUserRole(r.Context(), dbgen.UpdateUserRoleParams{
				Role: input.Role, ID: input.ID,
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		if input.Active != nil {
			if err := s.queries.UpdateUserActive(r.Context(), dbgen.UpdateUserActiveParams{
				Active: *input.Active, ID: input.ID,
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
				return
			}
		}
		s.audit(r, "updated", "user", input.ID, "role or account status updated")
		writeJSON(w, 200, map[string]string{"message": "account updated"})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

func customerSukiStatus(role string, discount float64) string {
	if discount == 0 {
		return "standard"
	}
	if role == "owner" {
		return "approved"
	}
	return "pending"
}

func (s *Server) customers(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListActiveCustomers(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, customer := range rows {
			items = append(items, map[string]any{
				"id": customer.ID, "name": customer.Name, "phone": customer.Phone,
				"suki_discount": customer.SukiDiscount, "suki_status": customer.SukiStatus,
				"active": customer.Active,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			Name         string  `json:"name"`
			Phone        string  `json:"phone"`
			SukiDiscount float64 `json:"suki_discount"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil ||
			strings.TrimSpace(input.Name) == "" || input.SukiDiscount < 0 || input.SukiDiscount > 100 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name and a Suki discount from 0 to 100 are required"})
			return
		}
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		status := customerSukiStatus(claims.Role, input.SukiDiscount)
		var id int64
		id, err := s.queries.CreateCustomer(r.Context(), dbgen.CreateCustomerParams{
			Name: strings.TrimSpace(input.Name), Phone: strings.TrimSpace(input.Phone),
			SukiDiscount: input.SukiDiscount, SukiStatus: status,
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "created", "customer", id, "customer profile created with Suki status "+status)
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "suki_status": status})
		return
	}
	if r.Method == http.MethodPut {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok || claims.Role != "owner" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can approve Suki pricing"})
			return
		}
		var input struct {
			ID           int64   `json:"id"`
			SukiDiscount float64 `json:"suki_discount"`
			SukiStatus   string  `json:"suki_status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil ||
			input.ID <= 0 || input.SukiDiscount < 0 || input.SukiDiscount > 100 ||
			(input.SukiStatus != "approved" && input.SukiStatus != "standard") ||
			(input.SukiStatus == "approved" && input.SukiDiscount == 0) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid customer, Suki status, and discount are required"})
			return
		}
		if input.SukiStatus == "standard" {
			input.SukiDiscount = 0
		}
		id, err := s.queries.UpdateCustomerSuki(r.Context(), dbgen.UpdateCustomerSukiParams{
			ID: input.ID, SukiDiscount: input.SukiDiscount, SukiStatus: input.SukiStatus,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "customer not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update Suki pricing"})
			return
		}
		s.audit(r, "updated", "customer", id, "Suki pricing set to "+input.SukiStatus)
		writeJSON(w, http.StatusOK, map[string]string{"message": "Suki pricing updated"})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) suppliers(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListSuppliers(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, supplier := range rows {
			items = append(items, map[string]any{
				"id": supplier.ID, "name": supplier.Name, "contact": supplier.Contact,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			Name    string `json:"name"`
			Contact string `json:"contact"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Name == "" {
			writeJSON(w, 400, map[string]string{"error": "name is required"})
			return
		}
		var id int64
		id, err := s.queries.CreateSupplier(r.Context(), dbgen.CreateSupplierParams{
			Name: input.Name, Contact: input.Contact,
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"id": id})
		return
	}
	if r.Method == http.MethodPut {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok || claims.Role != "owner" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can update suppliers"})
			return
		}
		var input struct {
			ID      int64  `json:"id"`
			Name    string `json:"name"`
			Contact string `json:"contact"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ID <= 0 || input.Name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "supplier ID and name are required"})
			return
		}
		rowsAffected, err := s.queries.UpdateSupplier(r.Context(), dbgen.UpdateSupplierParams{
			Name: input.Name, Contact: input.Contact, ID: input.ID,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if rowsAffected == 0 {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "supplier not found"})
			return
		}
		s.audit(r, "updated", "supplier", input.ID, "supplier details updated")
		writeJSON(w, http.StatusOK, map[string]string{"message": "supplier updated"})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) supplierPrices(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListSupplierProductPrices(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load supplier capital prices"})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, price := range rows {
			items = append(items, map[string]any{
				"supplier_id": price.SupplierID, "supplier": price.Supplier,
				"product_id": price.ProductID, "product": price.Product,
				"unit_cost": price.UnitCost, "updated_by": price.UpdatedBy,
				"updated_at": price.UpdatedAt.Time.Format(time.RFC3339),
			})
		}
		writeJSON(w, http.StatusOK, items)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok || claims.Role != "owner" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can update supplier capital prices"})
		return
	}
	var input struct {
		SupplierID int64   `json:"supplier_id"`
		ProductID  int64   `json:"product_id"`
		UnitCost   float64 `json:"unit_cost"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil ||
		input.SupplierID <= 0 || input.ProductID <= 0 || input.UnitCost < 0 || input.UnitCost > maxPostgresMoney {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid supplier, product, and capital price within the supported range are required"})
		return
	}
	if _, err := s.queries.UpsertSupplierProductPrice(r.Context(), dbgen.UpsertSupplierProductPriceParams{
		SupplierID: input.SupplierID, ProductID: input.ProductID,
		UnitCost: input.UnitCost, UpdatedBy: claims.UserID,
	}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "supplier or product not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save supplier capital price"})
		return
	}
	s.audit(r, "updated", "supplier_product_price", input.ProductID,
		fmt.Sprintf("supplier %d capital price set to %.2f", input.SupplierID, input.UnitCost))
	writeJSON(w, http.StatusOK, map[string]string{"message": "supplier capital price saved"})
}

type purchaseStockInItem struct {
	ProductID       int64   `json:"product_id"`
	OrderedQuantity *int    `json:"-"`
	ReceiptQuantity *int    `json:"receipt_quantity"`
	CountedQuantity int     `json:"counted_quantity"`
	DamagedQuantity int     `json:"damaged_quantity"`
	UnitCost        float64 `json:"unit_cost"`
}

type purchaseOrderItemInput struct {
	ProductID       int64   `json:"product_id"`
	OrderedQuantity int     `json:"ordered_quantity"`
	UnitCost        float64 `json:"unit_cost"`
}

type purchaseReceiptItemInput struct {
	PurchaseOrderItemID int64   `json:"purchase_order_item_id"`
	ReceiptQuantity     int     `json:"receipt_quantity"`
	CountedQuantity     int     `json:"counted_quantity"`
	DamagedQuantity     int     `json:"damaged_quantity"`
	UnitCost            float64 `json:"unit_cost"`
}

const maxPostgresInteger = 1<<31 - 1
const maxPostgresMoney = 9999999999.99

func validatePurchaseOrder(supplierID int64, items []purchaseOrderItemInput) error {
	if supplierID <= 0 || len(items) == 0 {
		return errors.New("supplier and at least one item are required")
	}
	for _, item := range items {
		if item.ProductID <= 0 || item.OrderedQuantity <= 0 || item.OrderedQuantity > maxPostgresInteger ||
			math.IsNaN(item.UnitCost) || math.IsInf(item.UnitCost, 0) || item.UnitCost < 0 || item.UnitCost > maxPostgresMoney {
			return errors.New("each purchase order item requires a product, positive quantity, and valid unit cost")
		}
	}
	return nil
}

func validatePurchaseStockIn(supplierID int64, receiptReference string, items []purchaseStockInItem, discrepancyConfirmed bool) (float64, string, error) {
	receiptReference = strings.TrimSpace(receiptReference)
	if supplierID <= 0 || receiptReference == "" || len(receiptReference) > 200 || len(items) == 0 {
		return 0, "", errors.New("supplier, receipt reference, and at least one item are required")
	}

	var totalCost float64
	var discrepancies []string
	for _, item := range items {
		receiptQuantity := item.CountedQuantity
		if item.ReceiptQuantity != nil {
			receiptQuantity = *item.ReceiptQuantity
		}
		if item.ProductID <= 0 || receiptQuantity < 0 || receiptQuantity > maxPostgresInteger ||
			item.CountedQuantity < 0 || item.CountedQuantity > maxPostgresInteger ||
			item.DamagedQuantity < 0 || item.DamagedQuantity > item.CountedQuantity ||
			(item.OrderedQuantity != nil && *item.OrderedQuantity < 0) ||
			(item.OrderedQuantity != nil && *item.OrderedQuantity > maxPostgresInteger) ||
			(item.OrderedQuantity == nil && receiptQuantity == 0 && item.CountedQuantity == 0) ||
			math.IsNaN(item.UnitCost) || math.IsInf(item.UnitCost, 0) ||
			item.UnitCost < 0 || item.UnitCost > maxPostgresMoney {
			return 0, "", errors.New("each item requires valid quantities, product, and unit cost")
		}

		totalCost += float64(item.CountedQuantity) * item.UnitCost
		if math.IsNaN(totalCost) || math.IsInf(totalCost, 0) || totalCost > maxPostgresMoney {
			return 0, "", errors.New("purchase total is outside the supported range")
		}
		if item.OrderedQuantity != nil && *item.OrderedQuantity != receiptQuantity {
			discrepancies = append(discrepancies, fmt.Sprintf(
				"product %d: ordered quantity %d, supplier receipt quantity %d",
				item.ProductID, *item.OrderedQuantity, receiptQuantity,
			))
		}
		if receiptQuantity != item.CountedQuantity {
			discrepancies = append(discrepancies, fmt.Sprintf(
				"product %d: supplier receipt quantity %d, counted quantity %d",
				item.ProductID, receiptQuantity, item.CountedQuantity,
			))
		}
	}
	if len(discrepancies) > 0 && !discrepancyConfirmed {
		return 0, "", errors.New("confirm that receipt quantity differences have been flagged")
	}
	return totalCost, strings.Join(discrepancies, "; "), nil
}

func (s *Server) approvePurchaseOrder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var input struct {
		ID int64 `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "purchase order ID is required"})
		return
	}
	rowsAffected, err := s.queries.ApprovePurchaseOrder(r.Context(), input.ID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not approve purchase order"})
		return
	}
	if rowsAffected != 1 {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "purchase order is not awaiting approval"})
		return
	}
	s.audit(r, "approved", "purchase_order", input.ID, "restocking approved by owner")
	writeJSON(w, http.StatusOK, map[string]string{"status": "approved"})
}

func (s *Server) purchases(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListPurchaseOrders(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		purchaseItems, err := s.queries.ListPurchaseOrderItems(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load purchase order items"})
			return
		}
		itemsByOrder := make(map[int64][]map[string]any)
		for _, item := range purchaseItems {
			itemsByOrder[item.PurchaseOrderID] = append(itemsByOrder[item.PurchaseOrderID], map[string]any{
				"id": item.ID, "product_id": item.ProductID, "product": item.Product,
				"ordered_quantity": item.OrderedQuantity, "receipt_quantity": item.ReceiptQuantity,
				"received_quantity": item.ReceivedQuantity,
				"damaged_quantity":  item.DamagedQuantity, "unit_cost": item.UnitCost,
			})
		}
		items := make([]map[string]any, 0, len(rows))
		for _, order := range rows {
			receiptDate := ""
			if order.SupplierReceiptDate.Valid {
				receiptDate = order.SupplierReceiptDate.Time.Format("2006-01-02")
			}
			items = append(items, map[string]any{
				"id": order.ID, "supplier": order.Supplier, "receipt_reference": order.ReceiptReference,
				"supplier_receipt_date": receiptDate,
				"status":                order.Status, "total_cost": order.TotalCost, "discrepancy": order.Discrepancy,
				"created_at": order.CreatedAt, "items": itemsByOrder[order.ID],
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			SupplierID int64                    `json:"supplier_id"`
			Items      []purchaseOrderItemInput `json:"items"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid purchase order"})
			return
		}
		if err := validatePurchaseOrder(input.SupplierID, input.Items); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer tx.Rollback(r.Context())
		queries := dbgen.New(tx)
		claims, _ := claimsFromRequest(r, s.secret)
		purchaseID, err := queries.CreatePurchaseOrder(r.Context(), dbgen.CreatePurchaseOrderParams{
			SupplierID: input.SupplierID, CreatedBy: claims.UserID,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create purchase order"})
			return
		}
		for _, item := range input.Items {
			err = queries.CreatePurchaseOrderItem(r.Context(), dbgen.CreatePurchaseOrderItemParams{
				PurchaseOrderID: purchaseID, ProductID: item.ProductID,
				OrderedQuantity: int64(item.OrderedQuantity), ReceivedQuantity: 0,
				DamagedQuantity: 0, UnitCost: item.UnitCost,
			})
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save purchase order items"})
				return
			}
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save purchase order"})
			return
		}
		s.audit(r, "created", "purchase_order", purchaseID, "purchase order recorded")
		writeJSON(w, http.StatusCreated, map[string]any{"id": purchaseID, "status": "awaiting_approval"})
		return
	}
	if r.Method == http.MethodPut {
		var input struct {
			ID                   int64                      `json:"id"`
			ReceiptReference     string                     `json:"receipt_reference"`
			ReceiptDate          string                     `json:"receipt_date"`
			DiscrepancyConfirmed bool                       `json:"discrepancy_confirmed"`
			Items                []purchaseReceiptItemInput `json:"items"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ID <= 0 || len(input.Items) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "purchase order and receipt items are required"})
			return
		}
		input.ReceiptReference = strings.TrimSpace(input.ReceiptReference)
		input.ReceiptDate = strings.TrimSpace(input.ReceiptDate)
		receiptDate, err := time.Parse("2006-01-02", input.ReceiptDate)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "supplier receipt date must be a valid calendar date"})
			return
		}
		input.ReceiptDate = receiptDate.Format("2006-01-02")
		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not begin stock-in"})
			return
		}
		defer tx.Rollback(r.Context())
		queries := dbgen.New(tx)
		order, err := queries.GetPurchaseOrderForUpdate(r.Context(), input.ID)
		if err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				writeJSON(w, http.StatusNotFound, map[string]string{"error": "purchase order not found"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load purchase order"})
			return
		}
		if order.Status != "approved" {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "purchase order must be approved before stock-in"})
			return
		}
		orderItems, err := queries.GetPurchaseOrderItemsByID(r.Context(), input.ID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load purchase order items"})
			return
		}
		if input.ReceiptReference == "" || len(input.ReceiptReference) > 200 || len(orderItems) != len(input.Items) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt reference and every ordered item are required"})
			return
		}
		orderItemsByID := make(map[int64]dbgen.GetPurchaseOrderItemsByIDRow, len(orderItems))
		for _, item := range orderItems {
			orderItemsByID[item.ID] = item
		}
		seenItems := make(map[int64]bool, len(input.Items))
		stockInItems := make([]purchaseStockInItem, 0, len(input.Items))
		for _, item := range input.Items {
			orderItem, exists := orderItemsByID[item.PurchaseOrderItemID]
			if !exists || seenItems[item.PurchaseOrderItemID] {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt contains an invalid or repeated purchase order item"})
				return
			}
			seenItems[item.PurchaseOrderItemID] = true
			orderedQuantity := int(orderItem.OrderedQuantity)
			receiptQuantity := item.ReceiptQuantity
			stockInItems = append(stockInItems, purchaseStockInItem{
				ProductID: orderItem.ProductID, OrderedQuantity: &orderedQuantity,
				ReceiptQuantity: &receiptQuantity,
				CountedQuantity: item.CountedQuantity, DamagedQuantity: item.DamagedQuantity,
				UnitCost: item.UnitCost,
			})
		}
		total, discrepancy, err := validatePurchaseStockIn(order.SupplierID, input.ReceiptReference, stockInItems, input.DiscrepancyConfirmed)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		if err = queries.LockPurchaseReceiptReference(r.Context(), input.ReceiptReference); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not validate receipt reference"})
			return
		}
		exists, err := queries.PurchaseReceiptReferenceExists(r.Context(), input.ReceiptReference)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not validate receipt reference"})
			return
		}
		if exists {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "receipt reference has already been recorded"})
			return
		}
		claims, _ := claimsFromRequest(r, s.secret)
		for index, item := range input.Items {
			orderItem := orderItemsByID[item.PurchaseOrderItemID]
			rowsAffected, err := queries.UpdatePurchaseOrderItemReceipt(r.Context(), dbgen.UpdatePurchaseOrderItemReceiptParams{
				ReceiptQuantity: int64(item.ReceiptQuantity), ReceivedQuantity: int64(item.CountedQuantity), DamagedQuantity: int64(item.DamagedQuantity),
				UnitCost: item.UnitCost, ID: item.PurchaseOrderItemID, PurchaseOrderID: input.ID,
			})
			if err != nil || rowsAffected != 1 {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update purchase order item"})
				return
			}
			sellable := item.CountedQuantity - item.DamagedQuantity
			if err = queries.AddWarehouseInventory(r.Context(), dbgen.AddWarehouseInventoryParams{
				ProductID: orderItem.ProductID, Quantity: int64(sellable),
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update warehouse stock"})
				return
			}
			cost := stockInItems[index].UnitCost
			reference := fmt.Sprintf("purchase:%d", input.ID)
			if err = s.recordStockTransaction(r, queries, "warehouse", orderItem.ProductID, "stock_in", item.CountedQuantity, reference, &cost); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record incoming stock"})
				return
			}
			if item.DamagedQuantity > 0 {
				if err = queries.CreatePurchaseDamageRecord(r.Context(), dbgen.CreatePurchaseDamageRecordParams{
					ProductID: orderItem.ProductID, Quantity: int64(item.DamagedQuantity),
					AbsorbedCost: float64(item.DamagedQuantity) * cost, RecordedBy: claims.UserID,
				}); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record delivery damage"})
					return
				}
				if err = s.recordStockTransaction(r, queries, "warehouse", orderItem.ProductID, "damage", -item.DamagedQuantity, reference, &cost); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record damaged stock"})
					return
				}
			}
		}
		rowsAffected, err := queries.CompletePurchaseOrder(r.Context(), dbgen.CompletePurchaseOrderParams{
			ReceiptReference: input.ReceiptReference, ReceiptDate: input.ReceiptDate,
			TotalCost: total, Discrepancy: discrepancy, ID: input.ID,
		})
		if err != nil || rowsAffected != 1 {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not complete supplier stock-in"})
			return
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save supplier stock-in"})
			return
		}
		s.audit(r, "completed", "purchase_order", input.ID, "supplier stock-in completed")
		writeJSON(w, http.StatusOK, map[string]any{"id": input.ID, "total_cost": total, "discrepancy": discrepancy})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) bottleReturns(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListBottleReturns(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load bottle returns"})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, bottleReturn := range rows {
			items = append(items, map[string]any{
				"id": bottleReturn.ID, "location": bottleReturn.Location,
				"product": bottleReturn.Product, "quantity": bottleReturn.Quantity,
				"deposit_amount":    json.Number(bottleReturn.DepositAmount),
				"refund_amount":     json.Number(bottleReturn.RefundAmount),
				"receipt_reference": bottleReturn.ReceiptReference, "created_at": bottleReturn.CreatedAt,
			})
		}
		writeJSON(w, http.StatusOK, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			ProductID        int64  `json:"product_id"`
			Quantity         int    `json:"quantity"`
			ReceiptReference string `json:"receipt_reference"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid bottle return request"})
			return
		}
		saleID, err := strconv.ParseInt(strings.TrimSpace(input.ReceiptReference), 10, 64)
		if err != nil || saleID <= 0 || input.ProductID <= 0 || input.Quantity <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt ID, product, and positive quantity are required"})
			return
		}
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start bottle return"})
			return
		}
		defer tx.Rollback(r.Context())
		queries := dbgen.New(tx)
		receipt, err := queries.LockSaleReceipt(r.Context(), saleID)
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not validate receipt"})
			return
		}
		if receipt.Status != "completed" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt is not for a completed sale"})
			return
		}
		if receipt.Location == "store" && claims.Role == "warehouse_cashier" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "warehouse cashier cannot refund store sales"})
			return
		}
		if receipt.Location == "warehouse" && claims.Role == "store_cashier" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "store cashier cannot refund warehouse sales"})
			return
		}
		product, err := queries.GetSaleReceiptProduct(r.Context(), dbgen.GetSaleReceiptProductParams{
			SaleID: saleID, ProductID: input.ProductID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "product is not on this receipt"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not validate receipt items"})
			return
		}
		depositPerBottleCents, err := parseCents(product.DepositPerBottle)
		if err != nil || depositPerBottleCents <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt has no refundable bottle deposit for this product"})
			return
		}
		alreadyReturned, err := queries.GetReturnedBottleQuantity(r.Context(), dbgen.GetReturnedBottleQuantityParams{
			SaleID: saleID, ProductID: input.ProductID,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not check previous bottle returns"})
			return
		}
		if !validBottleReturnQuantity(input.Quantity, int(product.UnreturnedQuantity), int(alreadyReturned)) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "return quantity exceeds the unreturned bottles on this receipt"})
			return
		}
		refundCents, err := calculateBottleRefundCents(depositPerBottleCents, input.Quantity)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid bottle refund amount"})
			return
		}
		id, err := queries.CreateBottleReturn(r.Context(), dbgen.CreateBottleReturnParams{
			SaleID: saleID, ProductID: input.ProductID, Location: receipt.Location,
			Quantity: int64(input.Quantity), RefundCents: refundCents,
			ReceiptReference: strconv.FormatInt(saleID, 10), ProcessedBy: claims.UserID,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record bottle return"})
			return
		}
		if err = queries.AddEmptyBottleInventory(r.Context(), dbgen.AddEmptyBottleInventoryParams{
			Location: receipt.Location, ProductID: input.ProductID, Quantity: int64(input.Quantity),
		}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update empty bottle inventory"})
			return
		}
		if err = s.recordStockTransaction(r, queries, receipt.Location, input.ProductID, "bottle_return", input.Quantity, fmt.Sprintf("bottle_return:%d", id), nil); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record returned bottle movement"})
			return
		}
		if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
			ActorID: claims.UserID, Action: "processed", EntityType: "bottle_return",
			EntityID: id, Details: "receipt-validated bottle deposit refund",
		}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record bottle return audit"})
			return
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save bottle return"})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"id": id, "refund_amount": json.Number(formatCents(refundCents)),
		})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) damagedStock(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListDamagedStock(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, damaged := range rows {
			items = append(items, map[string]any{
				"id": damaged.ID, "location": damaged.Location, "product": damaged.Product,
				"quantity": damaged.Quantity, "reason": damaged.Reason,
				"absorbed_cost": damaged.AbsorbedCost, "created_at": damaged.CreatedAt,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			Location, Reason string
			ProductID        int64   `json:"product_id"`
			Quantity         int     `json:"quantity"`
			UnitCost         float64 `json:"unit_cost"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Quantity <= 0 {
			writeJSON(w, 400, map[string]string{"error": "invalid damaged stock entry"})
			return
		}
		claims, _ := claimsFromRequest(r, s.secret)
		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer tx.Rollback(r.Context())
		queries := dbgen.New(tx)
		affected, err := queries.AdjustInventoryForDamage(r.Context(), dbgen.AdjustInventoryForDamageParams{
			Quantity: int64(input.Quantity), Location: input.Location, ProductID: input.ProductID,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		if affected == 0 {
			writeJSON(w, 400, map[string]string{"error": "inventory location or product not found"})
			return
		}
		cost := float64(input.Quantity) * input.UnitCost
		id, err := queries.CreateDamagedStock(r.Context(), dbgen.CreateDamagedStockParams{
			Location: input.Location, ProductID: input.ProductID,
			Quantity: int64(input.Quantity), Reason: input.Reason,
			AbsorbedCost: cost, RecordedBy: claims.UserID,
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		unitCost := input.UnitCost
		if err = s.recordStockTransaction(r, queries, input.Location, input.ProductID, "damage", -input.Quantity, fmt.Sprintf("damage:%d", id), &unitCost); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "adjusted", "damaged_stock", id, "damaged stock removed")
		writeJSON(w, 201, map[string]any{"id": id, "absorbed_cost": cost})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) deliveries(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListDeliveries(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, delivery := range rows {
			items = append(items, map[string]any{
				"id": delivery.ID, "sale_id": delivery.SaleID, "customer_name": delivery.CustomerName,
				"destination": delivery.Destination, "driver_name": delivery.DriverName,
				"status": delivery.Status, "dispatched_at": delivery.DispatchedAt,
				"confirmed_at": delivery.ConfirmedAt,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			SaleID       int64  `json:"sale_id"`
			CustomerName string `json:"customer_name"`
			Destination  string `json:"destination"`
			DriverName   string `json:"driver_name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil ||
			input.SaleID <= 0 || strings.TrimSpace(input.CustomerName) == "" ||
			strings.TrimSpace(input.Destination) == "" || strings.TrimSpace(input.DriverName) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "sale, customer, destination, and driver details are required"})
			return
		}
		var id int64
		id, err := s.queries.CreateDelivery(r.Context(), dbgen.CreateDeliveryParams{
			SaleID: input.SaleID, CustomerName: strings.TrimSpace(input.CustomerName),
			Destination: strings.TrimSpace(input.Destination), DriverName: strings.TrimSpace(input.DriverName),
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "completed sale not found"})
			return
		}
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "created", "delivery", id, "delivery scheduled")
		writeJSON(w, http.StatusCreated, map[string]any{"id": id, "status": "pending"})
		return
	}
	if r.Method == http.MethodPut {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok || (claims.Role != "owner" && claims.Role != "warehouse_cashier") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only warehouse staff can update deliveries"})
			return
		}
		var input struct {
			ID     int64  `json:"id"`
			Status string `json:"status"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil ||
			input.ID <= 0 || (input.Status != "dispatched" && input.Status != "completed") {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "valid delivery and next status are required"})
			return
		}
		id, err := s.queries.UpdateDeliveryStatus(r.Context(), dbgen.UpdateDeliveryStatusParams{
			ID: input.ID, Status: input.Status, ConfirmedBy: claims.UserID,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "delivery is missing or cannot transition to that status"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update delivery status"})
			return
		}
		s.audit(r, input.Status, "delivery", id, "delivery status updated")
		writeJSON(w, http.StatusOK, map[string]string{"status": input.Status})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) auditShiftCash(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var input struct {
		ShiftID    int64            `json:"shift_id"`
		CashCounts map[string]int64 `json:"cash_counts"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.ShiftID <= 0 || input.CashCounts == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "closed shift ID and denomination counts are required"})
		return
	}
	actualCents, err := calculateCashCountCents(input.CashCounts)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cash denomination counts are invalid"})
		return
	}
	cashCounts, err := json.Marshal(input.CashCounts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not encode owner cash audit"})
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok || claims.Role != "owner" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can audit closed shifts"})
		return
	}
	actualCash := float64(actualCents) / 100
	audit, err := s.queries.RecordOwnerShiftCashAudit(r.Context(), dbgen.RecordOwnerShiftCashAuditParams{
		OwnerActualCash: actualCash, OwnerCashCounts: cashCounts,
		OwnerAuditedBy: claims.UserID, ID: input.ShiftID,
	})
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "only a closed shift can be audited"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save owner cash audit"})
		return
	}
	details := fmt.Sprintf(
		"owner counted %.2f against expected %.2f; discrepancy %.2f; denomination counts %s",
		audit.ActualCash, audit.ExpectedCash, audit.Discrepancy, cashCounts,
	)
	s.audit(r, "audited", "shift", input.ShiftID, details)
	writeJSON(w, http.StatusOK, map[string]any{
		"shift_id": input.ShiftID, "expected_cash": audit.ExpectedCash,
		"actual_cash": audit.ActualCash, "cash_discrepancy": audit.Discrepancy,
		"cash_counts": json.RawMessage(cashCounts),
	})
}

func (s *Server) cashDrawerAudits(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListRecentCashDrawerAudits(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load cash drawer audits"})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, audit := range rows {
			var auditedAt any
			if audit.AuditedAt.Valid {
				auditedAt = audit.AuditedAt.Time.Format(time.RFC3339)
			}
			items = append(items, map[string]any{
				"id": audit.ID, "location": audit.Location,
				"expected_cash": audit.ExpectedCash, "actual_cash": audit.ActualCash,
				"cash_discrepancy": audit.CashDiscrepancy,
				"cash_counts":      json.RawMessage(audit.CashCounts),
				"audited_by":       audit.AuditedBy, "audited_at": auditedAt,
			})
		}
		writeJSON(w, http.StatusOK, items)
		return
	}
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	var input struct {
		Location   string           `json:"location"`
		CashCounts map[string]int64 `json:"cash_counts"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil ||
		(input.Location != "store" && input.Location != "warehouse") || input.CashCounts == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "location and denomination counts are required"})
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok || claims.Role != "owner" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can audit an active cash drawer"})
		return
	}
	actualCents, err := calculateCashCountCents(input.CashCounts)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cash denomination counts are invalid"})
		return
	}
	expected, err := s.queries.GetTodayExpectedCash(r.Context(), input.Location)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate expected cash"})
		return
	}
	expectedCents, err := parseCents(strconv.FormatFloat(expected, 'f', 2, 64))
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "expected cash total is invalid"})
		return
	}
	cashCounts, err := json.Marshal(input.CashCounts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not encode cash counts"})
		return
	}
	actualCash := float64(actualCents) / 100
	expectedCash := float64(expectedCents) / 100
	discrepancy := actualCash - expectedCash
	id, err := s.queries.CreateCashDrawerAudit(r.Context(), dbgen.CreateCashDrawerAuditParams{
		Location: input.Location, ExpectedCash: expectedCash, ActualCash: actualCash,
		CashDiscrepancy: discrepancy, CashCounts: cashCounts, AuditedBy: claims.UserID,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save cash drawer audit"})
		return
	}
	details := fmt.Sprintf(
		"active drawer count at %s: actual %.2f against expected %.2f; discrepancy %.2f; denomination counts %s",
		input.Location, actualCash, expectedCash, discrepancy, cashCounts,
	)
	s.audit(r, "audited", "cash_drawer", id, details)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": id, "location": input.Location, "expected_cash": expectedCash,
		"actual_cash": actualCash, "cash_discrepancy": discrepancy,
		"cash_counts": json.RawMessage(cashCounts),
	})
}

func (s *Server) shifts(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListRecentShifts(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, shift := range rows {
			var ownerAuditedAt any
			if shift.OwnerAuditedAt.Valid {
				ownerAuditedAt = shift.OwnerAuditedAt.Time.Format(time.RFC3339)
			}
			items = append(items, map[string]any{
				"id": shift.ID, "location": shift.Location, "expected_cash": shift.ExpectedCash,
				"actual_cash": shift.ActualCash, "status": shift.Status,
				"cash_discrepancy":       shift.CashDiscrepancy,
				"inventory_discrepancy":  shift.InventoryDiscrepancy,
				"cash_counts":            json.RawMessage(shift.CashCounts),
				"owner_actual_cash":      shift.OwnerActualCash,
				"owner_cash_discrepancy": shift.OwnerCashDiscrepancy,
				"owner_cash_counts":      json.RawMessage(shift.OwnerCashCounts),
				"owner_audited_by":       shift.OwnerAuditedBy,
				"cashier":                shift.Cashier,
				"owner_audited_at":       ownerAuditedAt,
				"opened_at":              shift.OpenedAt, "closed_at": shift.ClosedAt,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			Location          string           `json:"location"`
			ActualCash        *float64         `json:"actual_cash"`
			CashCounts        map[string]int64 `json:"cash_counts"`
			InventoryMismatch float64          `json:"inventory_mismatch"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		if input.Location != "store" && input.Location != "warehouse" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid shift location"})
			return
		}
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if (claims.Role == "warehouse_cashier" && input.Location != "warehouse") ||
			(claims.Role == "store_cashier" && input.Location != "store") {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "cashiers can only close their assigned location"})
			return
		}
		expected, err := s.queries.GetTodayExpectedCash(r.Context(), input.Location)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate expected cash"})
			return
		}
		var actualCashCents int64
		if input.CashCounts != nil {
			actualCashCents, err = calculateCashCountCents(input.CashCounts)
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cash denomination counts are invalid"})
				return
			}
		} else {
			if input.ActualCash == nil || math.IsNaN(*input.ActualCash) || math.IsInf(*input.ActualCash, 0) || *input.ActualCash < 0 {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "actual cash or denomination counts are required"})
				return
			}
			actualCashCents, err = parseCents(strconv.FormatFloat(*input.ActualCash, 'f', 2, 64))
			if err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "actual cash is invalid"})
				return
			}
		}
		actualCash := float64(actualCashCents) / 100
		cashCounts := []byte("{}")
		if input.CashCounts != nil {
			cashCounts, err = json.Marshal(input.CashCounts)
			if err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not encode cash counts"})
				return
			}
		}
		cashDiff := actualCash - expected
		status := "matched"
		if cashDiff != 0 || input.InventoryMismatch != 0 {
			status = "discrepancy"
		}
		id, err := s.queries.CreateShiftRecord(r.Context(), dbgen.CreateShiftRecordParams{
			Location: input.Location, CashierID: claims.UserID, ExpectedCash: expected,
			ActualCash: actualCash, Status: status, CashDiscrepancy: cashDiff,
			InventoryDiscrepancy: input.InventoryMismatch,
			CashCounts:           cashCounts,
		})
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "closed", "shift", id, "shift reconciliation completed")
		writeJSON(w, 201, map[string]any{
			"id": id, "expected_cash": expected, "actual_cash": actualCash,
			"cash_counts": json.RawMessage(cashCounts), "cash_discrepancy": cashDiff,
			"inventory_discrepancy": input.InventoryMismatch, "status": status,
		})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) advances(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rows, err := s.queries.ListCashAdvances(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load cash advances"})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, advance := range rows {
			items = append(items, map[string]any{
				"id": advance.ID, "employee": advance.Employee,
				"amount": json.Number(advance.Amount), "status": advance.Status,
				"repaid_amount": json.Number(advance.RepaidAmount),
				"requested_by":  advance.RequestedBy, "approved_by": advance.ApprovedBy,
				"disbursed_by": advance.DisbursedBy, "rejected_by": advance.RejectedBy,
				"disbursement_location": advance.DisbursementLocation,
				"requested_at":          advance.RequestedAt, "approved_at": advance.ApprovedAt,
				"disbursed_at": advance.DisbursedAt, "rejected_at": advance.RejectedAt,
				"rejection_reason": advance.RejectionReason,
			})
		}
		writeJSON(w, http.StatusOK, items)
	case http.MethodPost:
		s.requestAdvance(w, r)
	default:
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

func advanceIDFromRequest(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid cash advance id"})
		return 0, false
	}
	return id, true
}

func (s *Server) requestAdvance(w http.ResponseWriter, r *http.Request) {
	var input struct {
		EmployeeID int64       `json:"employee_id"`
		Amount     json.Number `json:"amount"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid cash advance request"})
		return
	}
	amountCents, err := parseCents(input.Amount.String())
	if err != nil || amountCents <= 0 || input.EmployeeID <= 0 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "employee and positive amount are required"})
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !advanceRoleAllowed(claims.Role, "request") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "not allowed to request cash advances"})
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start cash advance request"})
		return
	}
	defer tx.Rollback(r.Context())
	queries := dbgen.New(tx)
	id, err := queries.CreateAdvanceRequest(r.Context(), dbgen.CreateAdvanceRequestParams{
		AmountCents: amountCents, RequestedBy: claims.UserID, EmployeeID: input.EmployeeID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "active employee not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create cash advance request"})
		return
	}
	if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: "requested", EntityType: "cash_advance",
		EntityID: id, Details: "cash advance approval requested",
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record cash advance audit"})
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save cash advance request"})
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "status": "pending"})
}

func (s *Server) approveAdvance(w http.ResponseWriter, r *http.Request) {
	s.decideAdvance(w, r, true)
}

func (s *Server) rejectAdvance(w http.ResponseWriter, r *http.Request) {
	s.decideAdvance(w, r, false)
}

func (s *Server) decideAdvance(w http.ResponseWriter, r *http.Request, approve bool) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	id, ok := advanceIDFromRequest(w, r)
	if !ok {
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	action := "reject"
	status := "rejected"
	if approve {
		action = "approve"
		status = "approved"
	}
	if !advanceRoleAllowed(claims.Role, action) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can approve or reject advances"})
		return
	}
	var reason string
	if !approve {
		var input struct {
			Reason string `json:"reason"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid rejection reason"})
			return
		}
		reason = input.Reason
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start advance decision"})
		return
	}
	defer tx.Rollback(r.Context())
	queries := dbgen.New(tx)
	currentStatus, err := queries.LockAdvanceStatus(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cash advance not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load cash advance"})
		return
	}
	if currentStatus != "pending" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "only pending advances can be approved or rejected"})
		return
	}
	if approve {
		err = queries.ApproveAdvance(r.Context(), dbgen.ApproveAdvanceParams{
			ActorID: claims.UserID, ID: id,
		})
	} else {
		err = queries.RejectAdvance(r.Context(), dbgen.RejectAdvanceParams{
			ActorID: claims.UserID, Reason: reason, ID: id,
		})
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update cash advance"})
		return
	}
	details := "cash advance approved"
	if !approve {
		details = reason
	}
	if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: status, EntityType: "cash_advance",
		EntityID: id, Details: details,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record cash advance audit"})
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save cash advance decision"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": status})
}

func (s *Server) disburseAdvance(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	id, ok := advanceIDFromRequest(w, r)
	if !ok {
		return
	}
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	if !advanceRoleAllowed(claims.Role, "disburse") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "not allowed to disburse cash advances"})
		return
	}
	var input struct {
		Location string `json:"location"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil ||
		(input.Location != "store" && input.Location != "warehouse") {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "cash disbursement location is required"})
		return
	}
	if (claims.Role == "warehouse_cashier" && input.Location != "warehouse") ||
		(claims.Role == "store_cashier" && input.Location != "store") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "cashiers can only disburse advances from their assigned location"})
		return
	}
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start advance disbursement"})
		return
	}
	defer tx.Rollback(r.Context())
	queries := dbgen.New(tx)
	employeeID, err := queries.GetAdvanceEmployee(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cash advance not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load cash advance"})
		return
	}
	wageBalance, err := queries.LockEmployeeWageBalance(r.Context(), employeeID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not lock employee wage balance"})
		return
	}
	advance, err := queries.LockAdvanceAmountStatus(r.Context(), id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not lock cash advance"})
		return
	}
	if advance.Status != "approved" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "only approved advances can be disbursed"})
		return
	}
	advanceAmountCents, err := parseCents(advance.Amount)
	if err != nil || advanceAmountCents <= 0 {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cash advance amount is invalid"})
		return
	}
	if _, err = parseCents(wageBalance); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "employee wage balance is invalid"})
		return
	}
	if err = queries.DeductAdvanceFromWageBalance(r.Context(), dbgen.DeductAdvanceFromWageBalanceParams{
		AmountCents: advanceAmountCents, EmployeeID: employeeID,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update employee wage balance"})
		return
	}
	if err = queries.MarkAdvanceDisbursed(r.Context(), dbgen.MarkAdvanceDisbursedParams{
		ActorID: claims.UserID, Location: input.Location, ID: id,
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record advance disbursement"})
		return
	}
	if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
		ActorID: claims.UserID, Action: "disbursed", EntityType: "cash_advance",
		EntityID: id, Details: "cash advance disbursed and applied to wage balance",
	}); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record cash advance audit"})
		return
	}
	if err = tx.Commit(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save cash advance disbursement"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "disbursed"})
}

func (s *Server) payroll(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.queries.ListPayrollPayouts(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		items := make([]map[string]any, 0, len(rows))
		for _, payout := range rows {
			items = append(items, map[string]any{
				"id": payout.ID, "employee": payout.Employee,
				"gross_amount":            json.Number(payout.GrossAmount),
				"advance_deduction":       json.Number(payout.AdvanceDeduction),
				"net_amount":              json.Number(payout.NetAmount),
				"remaining_balance":       json.Number(payout.RemainingBalance),
				"location":                payout.Location,
				"employee_acknowledgment": payout.EmployeeAcknowledgment,
				"paid_at":                 payout.PaidAt,
			})
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		claims, ok := claimsFromRequest(r, s.secret)
		if !ok {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
			return
		}
		if claims.Role != "owner" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "only the owner can record salary payouts"})
			return
		}
		var input struct {
			EmployeeID             int64       `json:"employee_id"`
			Gross                  json.Number `json:"gross_amount"`
			Location               string      `json:"location"`
			EmployeeAcknowledgment string      `json:"employee_acknowledgment"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil || input.EmployeeID <= 0 {
			writeJSON(w, 400, map[string]string{"error": "invalid payout"})
			return
		}
		acknowledgment, validAcknowledgment := normalizeEmployeeAcknowledgment(input.EmployeeAcknowledgment)
		if !validAcknowledgment {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "employee initials or acknowledgment are required (maximum 100 characters)"})
			return
		}
		grossCents, err := parseCents(input.Gross.String())
		if err != nil || grossCents <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "gross payout must be a positive amount with at most two decimal places"})
			return
		}
		if input.Location != "store" && input.Location != "warehouse" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "salary payout location is required"})
			return
		}
		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start payroll payout"})
			return
		}
		defer tx.Rollback(r.Context())
		queries := dbgen.New(tx)
		wageBalanceText, err := queries.LockEmployeeWageBalance(r.Context(), input.EmployeeID)
		if errors.Is(err, pgx.ErrNoRows) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "employee not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load employee wage balance"})
			return
		}
		wageBalanceCents, err := parseCents(wageBalanceText)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "employee wage balance is invalid"})
			return
		}
		type advanceBalance struct {
			id     int64
			amount int64
			repaid int64
		}
		openAdvances := make([]advanceBalance, 0)
		rows, err := queries.LockOutstandingAdvances(r.Context(), input.EmployeeID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load outstanding advances"})
			return
		}
		var outstandingCents int64
		for _, row := range rows {
			amountCents, amountErr := parseCents(row.Amount)
			repaidCents, repaidErr := parseCents(row.RepaidAmount)
			if amountErr != nil || repaidErr != nil || repaidCents > amountCents {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "outstanding advance amount is invalid"})
				return
			}
			openAdvances = append(openAdvances, advanceBalance{id: row.ID, amount: amountCents, repaid: repaidCents})
			outstandingCents += amountCents - repaidCents
		}
		deductionCents, netCents, remainingCents, err := calculatePayrollCents(grossCents, wageBalanceCents, outstandingCents)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "gross payout exceeds the employee's available wage balance"})
			return
		}
		id, err := queries.CreatePayrollPayout(r.Context(), dbgen.CreatePayrollPayoutParams{
			EmployeeID: input.EmployeeID, GrossCents: grossCents, DeductionCents: deductionCents,
			NetCents: netCents, RemainingCents: remainingCents, ActorID: claims.UserID,
			Location: input.Location, EmployeeAcknowledgment: acknowledgment,
		})
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create payroll payout"})
			return
		}
		toRepayCents := deductionCents
		for _, advance := range openAdvances {
			openAmount := advance.amount - advance.repaid
			applied := openAmount
			if applied > toRepayCents {
				applied = toRepayCents
			}
			if applied == 0 {
				continue
			}
			repaid := advance.repaid + applied
			status := "disbursed"
			if repaid >= advance.amount {
				repaid = advance.amount
				status = "deducted"
			}
			if err = queries.UpdateAdvanceRepayment(r.Context(), dbgen.UpdateAdvanceRepaymentParams{
				RepaidCents: repaid, Status: status, ID: advance.id,
			}); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update advance repayment"})
				return
			}
			toRepayCents -= applied
		}
		if toRepayCents != 0 {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "advance repayment allocation did not balance"})
			return
		}
		if err = queries.SetEmployeeWageBalance(r.Context(), dbgen.SetEmployeeWageBalanceParams{
			RemainingCents: remainingCents, EmployeeID: input.EmployeeID,
		}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update employee wage balance"})
			return
		}
		if err = queries.CreateAuditLog(r.Context(), dbgen.CreateAuditLogParams{
			ActorID: claims.UserID, Action: "paid", EntityType: "payroll_payout",
			EntityID: id, Details: "salary payout disbursed",
		}); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record payroll audit"})
			return
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not save payroll payout"})
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{
			"id": id, "gross_amount": json.Number(formatCents(grossCents)),
			"advance_deduction": json.Number(formatCents(deductionCents)),
			"net_amount":        json.Number(formatCents(netCents)),
			"remaining_balance": json.Number(formatCents(remainingCents)),
		})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func calculateEstimatedProfit(productRevenue, purchaseCost, payrollCost, expenses float64) float64 {
	return productRevenue - purchaseCost - payrollCost - expenses
}

func (s *Server) reports(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	filters, err := parseReportFilters(
		r.URL.Query().Get("start_date"),
		r.URL.Query().Get("end_date"),
		r.URL.Query().Get("location"),
		time.Now(),
	)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	startDate, endDate := "", ""
	if filters.StartDate != nil {
		startDate = filters.StartDate.Format("2006-01-02")
	}
	if filters.EndDate != nil {
		endDate = filters.EndDate.Format("2006-01-02")
	}
	salesTotal, err := s.queries.GetReportSales(r.Context(), dbgen.GetReportSalesParams{
		StartDate: startDate, EndDate: endDate, Location: filters.Location,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered sales"})
		return
	}
	productRevenue, err := s.queries.GetReportProductRevenue(r.Context(), dbgen.GetReportProductRevenueParams{
		StartDate: startDate, EndDate: endDate, Location: filters.Location,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered product revenue"})
		return
	}
	bottleDeposits, err := s.queries.GetReportBottleDeposits(r.Context(), dbgen.GetReportBottleDepositsParams{
		StartDate: startDate, EndDate: endDate, Location: filters.Location,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered bottle deposits"})
		return
	}
	bottleRefunds, err := s.queries.GetReportBottleRefunds(r.Context(), dbgen.GetReportBottleRefundsParams{
		StartDate: startDate, EndDate: endDate, Location: filters.Location,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered bottle refunds"})
		return
	}
	expensesTotal, err := s.queries.GetReportExpenses(r.Context(), dbgen.GetReportExpensesParams{
		StartDate: startDate, EndDate: endDate, Location: filters.Location,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered expenses"})
		return
	}
	purchaseCost, err := s.queries.GetReportPurchaseCost(r.Context(), dbgen.GetReportPurchaseCostParams{
		StartDate: startDate, EndDate: endDate, Location: filters.Location,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered purchase costs"})
		return
	}
	payrollCost, err := s.queries.GetReportPayrollCost(r.Context(), dbgen.GetReportPayrollCostParams{
		StartDate: startDate, EndDate: endDate,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered payroll costs"})
		return
	}
	rows, err := s.queries.GetReportProductMovement(r.Context(), dbgen.GetReportProductMovementParams{
		StartDate: startDate, EndDate: endDate, Location: filters.Location,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load filtered product movement"})
		return
	}
	movement := make([]map[string]any, 0)
	fastMoving := make([]map[string]any, 0)
	for _, row := range rows {
		item := map[string]any{"product": row.Product, "units_sold": row.UnitsSold}
		movement = append(movement, item)
		if row.UnitsSold > 0 {
			fastMoving = append(fastMoving, item)
		}
	}
	slowRows := append([]dbgen.GetReportProductMovementRow(nil), rows...)
	sort.Slice(slowRows, func(i, j int) bool {
		if slowRows[i].UnitsSold == slowRows[j].UnitsSold {
			return slowRows[i].Product < slowRows[j].Product
		}
		return slowRows[i].UnitsSold < slowRows[j].UnitsSold
	})
	slowMoving := make([]map[string]any, 0, len(slowRows))
	for _, row := range slowRows {
		slowMoving = append(slowMoving, map[string]any{"product": row.Product, "units_sold": row.UnitsSold})
	}
	var estimatedProfit any
	if filters.Location == "all" {
		estimatedProfit = calculateEstimatedProfit(productRevenue, purchaseCost, payrollCost, expensesTotal)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"filters": map[string]any{
			"start_date": startDate,
			"end_date":   endDate,
			"location":   filters.Location,
		},
		"sales_total":       salesTotal,
		"product_revenue":   productRevenue,
		"bottle_deposits":   bottleDeposits,
		"bottle_refunds":    bottleRefunds,
		"expenses_total":    expensesTotal,
		"purchase_cost":     purchaseCost,
		"payroll_cost":      payrollCost,
		"estimated_profit":  estimatedProfit,
		"product_movement":  movement,
		"fast_moving_items": fastMoving,
		"slow_moving_items": slowMoving,
	})
}

var _ pgx.Rows
