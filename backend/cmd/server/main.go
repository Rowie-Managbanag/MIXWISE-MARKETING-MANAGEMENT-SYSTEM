package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5"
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
	register("/api/purchases", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier"}, s.purchases))))
	register("/api/bottle-returns", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.bottleReturns))))
	register("/api/damaged-stock", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.damagedStock))))
	register("/api/deliveries", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier"}, s.deliveries))))
	register("/api/shifts", s.cors(s.requireAuth(s.requireOneOfRoles([]string{"owner", "warehouse_cashier", "store_cashier"}, s.shifts))))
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
	_, err := s.db.Exec(context.Background(), `
		INSERT INTO users (name, username, password_hash, role)
		VALUES ('System Owner', 'owner', $1, 'owner')
		ON CONFLICT (username) DO UPDATE SET password_hash = EXCLUDED.password_hash
	`, string(hash))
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

	var user User
	var hash string
	err := s.db.QueryRow(r.Context(), `SELECT id, name, username, role, password_hash FROM users WHERE username=$1 AND active=true`, input.Username).
		Scan(&user.ID, &user.Name, &user.Username, &user.Role, &hash)
	if err != nil || bcrypt.CompareHashAndPassword([]byte(hash), []byte(input.Password)) != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid username or password"})
		return
	}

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
	_, _ = s.db.Exec(r.Context(), `INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details) VALUES($1,$2,$3,$4,$5)`,
		claims.UserID, action, entityType, entityID, details)
}

func (s *Server) recordStockTransaction(r *http.Request, tx pgx.Tx, location string, productID int64, transactionType string, quantity int, reference string, unitCost *float64) error {
	claims, ok := claimsFromRequest(r, s.secret)
	var cashierID any
	if ok {
		cashierID = claims.UserID
	}
	_, err := tx.Exec(r.Context(), `INSERT INTO stock_transactions(location,product_id,type,quantity,reference,unit_cost,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		location, productID, transactionType, quantity, reference, unitCost, cashierID)
	return err
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	claims, ok := claimsFromRequest(r, s.secret)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	var user User
	err := s.db.QueryRow(r.Context(), `SELECT id,name,username,role FROM users WHERE id=$1 AND active=true`, claims.UserID).
		Scan(&user.ID, &user.Name, &user.Username, &user.Role)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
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
	rows, err := s.db.Query(r.Context(), `SELECT i.location,p.name,i.quantity,i.empty_bottles,p.reorder_level FROM inventory i JOIN products p ON p.id=i.product_id ORDER BY i.location,p.name`)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var location, name string
		var quantity, empty, reorder int
		if err := rows.Scan(&location, &name, &quantity, &empty, &reorder); err == nil {
			items = append(items, map[string]any{"location": location, "product": name, "quantity": quantity, "empty_bottles": empty, "reorder_level": reorder})
		}
	}
	writeJSON(w, 200, items)
}

func (s *Server) sales(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `SELECT id,sale_type,location,subtotal,discount,bottle_deposit,total,status,created_at FROM sales ORDER BY created_at DESC LIMIT 100`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var saleType, location, status string
			var subtotal, discount, deposit, total float64
			var created time.Time
			if err := rows.Scan(&id, &saleType, &location, &subtotal, &discount, &deposit, &total, &status, &created); err == nil {
				items = append(items, map[string]any{"id": id, "sale_type": saleType, "location": location, "subtotal": subtotal, "discount": discount, "bottle_deposit": deposit, "total": total, "status": status, "created_at": created})
			}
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
				ProductID       int64 `json:"product_id"`
				Quantity        int   `json:"quantity"`
				ReturnedBottles int   `json:"returned_bottles"`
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
		var subtotal, discount, bottleDeposit float64
		type saleItem struct {
			id       int64
			quantity int
			price    float64
			deposit  float64
			returned int
		}
		items := make([]saleItem, 0, len(input.Items))
		for _, item := range input.Items {
			var stock, available int
			var price, deposit float64
			if input.Location == "store" {
				err = tx.QueryRow(r.Context(), `SELECT i.quantity,p.retail_price,p.bottle_deposit FROM inventory i JOIN products p ON p.id=i.product_id WHERE i.location='store' AND i.product_id=$1`, item.ProductID).Scan(&stock, &price, &deposit)
			} else {
				err = tx.QueryRow(r.Context(), `SELECT i.quantity,p.wholesale_price,p.bottle_deposit FROM inventory i JOIN products p ON p.id=i.product_id WHERE i.location='warehouse' AND i.product_id=$1`, item.ProductID).Scan(&stock, &price, &deposit)
			}
			if err != nil {
				writeJSON(w, 400, map[string]string{"error": "product or stock location not found"})
				return
			}
			if item.Quantity > stock {
				writeJSON(w, 400, map[string]string{"error": "requested quantity exceeds available stock"})
				return
			}
			if item.ReturnedBottles < 0 || item.ReturnedBottles > item.Quantity {
				writeJSON(w, 400, map[string]string{"error": "returned bottle count must be between zero and quantity"})
				return
			}
			line := price * float64(item.Quantity)
			subtotal += line
			if input.SaleType == "wholesale" && input.CustomerID != nil {
				var sukiDiscount float64
				if err := tx.QueryRow(r.Context(), `SELECT suki_discount FROM customers WHERE id=$1 AND active=true`, *input.CustomerID).Scan(&sukiDiscount); err == nil {
					discount += line * sukiDiscount / 100
				}
			}
			bottleDeposit += deposit * float64(item.Quantity-item.ReturnedBottles)
			available = stock - item.Quantity
			if _, err = tx.Exec(r.Context(), `UPDATE inventory SET quantity=$1,empty_bottles=empty_bottles+$2 WHERE location=$3 AND product_id=$4`, available, item.ReturnedBottles, input.Location, item.ProductID); err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			items = append(items, saleItem{id: item.ProductID, quantity: item.Quantity, price: price, deposit: deposit, returned: item.ReturnedBottles})
		}
		total := subtotal - discount + bottleDeposit
		var saleID int64
		err = tx.QueryRow(r.Context(), `INSERT INTO sales(sale_type,location,customer_id,cashier_id,subtotal,discount,bottle_deposit,total,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'completed') RETURNING id`, input.SaleType, input.Location, input.CustomerID, claims.UserID, subtotal, discount, bottleDeposit, total).Scan(&saleID)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		for _, item := range items {
			_, err = tx.Exec(r.Context(), `INSERT INTO sale_items(sale_id,product_id,quantity,unit_price,line_total,returned_bottles,bottle_deposit) VALUES($1,$2,$3,$4,$5,$6,$7)`, saleID, item.id, item.quantity, item.price, item.price*float64(item.quantity), item.returned, item.deposit)
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			if err = s.recordStockTransaction(r, tx, input.Location, item.id, "sale", -item.quantity, fmt.Sprintf("sale:%d", saleID), nil); err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"id": saleID, "subtotal": subtotal, "discount": discount, "bottle_deposit": bottleDeposit, "total": total})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) transfers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rows, err := s.db.Query(r.Context(), `
			SELECT t.id,t.source_location,t.destination_location,t.status,
			       requester.name,COALESCE(releaser.name,''),COALESCE(receiver.name,''),
			       COALESCE(rejecter.name,''),t.rejection_reason,t.requested_at,
			       t.released_at,t.received_at,t.rejected_at,
			       i.product_id,p.name,i.quantity
			FROM stock_transfers t
			JOIN users requester ON requester.id=t.requested_by
			LEFT JOIN users releaser ON releaser.id=t.released_by
			LEFT JOIN users receiver ON receiver.id=t.received_by
			LEFT JOIN users rejecter ON rejecter.id=t.rejected_by
			JOIN stock_transfer_items i ON i.transfer_id=t.id
			JOIN products p ON p.id=i.product_id
			ORDER BY t.requested_at DESC,t.id DESC,i.id
		`)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfers"})
			return
		}
		defer rows.Close()
		transfers := make([]*stockTransferRecord, 0)
		byID := make(map[int64]*stockTransferRecord)
		for rows.Next() {
			var transfer stockTransferRecord
			var item stockTransferItem
			if err := rows.Scan(
				&transfer.ID, &transfer.SourceLocation, &transfer.Destination, &transfer.Status,
				&transfer.RequestedBy, &transfer.ReleasedBy, &transfer.ReceivedBy, &transfer.RejectedBy,
				&transfer.RejectionReason, &transfer.RequestedAt, &transfer.ReleasedAt,
				&transfer.ReceivedAt, &transfer.RejectedAt, &item.ProductID, &item.Product, &item.Quantity,
			); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read transfers"})
				return
			}
			record, exists := byID[transfer.ID]
			if !exists {
				transfer.Items = make([]stockTransferItem, 0)
				record = &transfer
				byID[transfer.ID] = record
				transfers = append(transfers, record)
			}
			record.Items = append(record.Items, item)
		}
		if err := rows.Err(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read transfers"})
			return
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

	var transferID int64
	err = tx.QueryRow(r.Context(), `
		INSERT INTO stock_transfers(source_location,destination_location,status,requested_by)
		VALUES('warehouse','store','requested',$1)
		RETURNING id
	`, claims.UserID).Scan(&transferID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create transfer request"})
		return
	}
	for _, item := range input.Items {
		tag, err := tx.Exec(r.Context(), `
			INSERT INTO stock_transfer_items(transfer_id,product_id,quantity)
			SELECT $1,id,$3 FROM products WHERE id=$2 AND active=true
		`, transferID, item.ProductID, item.Quantity)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not add transfer item"})
			return
		}
		if tag.RowsAffected() == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "transfer product not found or inactive"})
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `
		INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
		VALUES($1,'requested','stock_transfer',$2,'stock transfer requested')
	`, claims.UserID, transferID); err != nil {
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

func transferStatus(tx pgx.Tx, r *http.Request, id int64) (string, bool, error) {
	var status string
	err := tx.QueryRow(r.Context(), `SELECT status FROM stock_transfers WHERE id=$1 FOR UPDATE`, id).Scan(&status)
	if err == pgx.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return status, true, nil
}

func loadTransferItems(tx pgx.Tx, r *http.Request, id int64) ([]transferRequestItem, error) {
	rows, err := tx.Query(r.Context(), `SELECT product_id,quantity FROM stock_transfer_items WHERE transfer_id=$1 ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]transferRequestItem, 0)
	for rows.Next() {
		var item transferRequestItem
		if err := rows.Scan(&item.ProductID, &item.Quantity); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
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
	status, exists, err := transferStatus(tx, r, id)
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
	items, err := loadTransferItems(tx, r, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfer items"})
		return
	}
	reference := fmt.Sprintf("transfer:%d", id)
	for _, item := range items {
		var remaining int
		err = tx.QueryRow(r.Context(), `
			UPDATE inventory SET quantity=quantity-$1
			WHERE location='warehouse' AND product_id=$2 AND quantity >= $1
			RETURNING quantity
		`, item.Quantity, item.ProductID).Scan(&remaining)
		if err == pgx.ErrNoRows {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "insufficient warehouse stock for transfer"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update warehouse inventory"})
			return
		}
		if err = s.recordStockTransaction(r, tx, "warehouse", item.ProductID, "transfer_out", -item.Quantity, reference, nil); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record warehouse movement"})
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `
		UPDATE stock_transfers SET status='released',released_by=$1,released_at=NOW()
		WHERE id=$2 AND status='requested'
	`, claims.UserID, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not release transfer"})
		return
	}
	if _, err = tx.Exec(r.Context(), `
		INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
		VALUES($1,'released','stock_transfer',$2,'warehouse stock released')
	`, claims.UserID, id); err != nil {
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
	status, exists, err := transferStatus(tx, r, id)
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
	items, err := loadTransferItems(tx, r, id)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load transfer items"})
		return
	}
	reference := fmt.Sprintf("transfer:%d", id)
	for _, item := range items {
		_, err = tx.Exec(r.Context(), `
			INSERT INTO inventory(location,product_id,quantity,empty_bottles)
			VALUES('store',$1,$2,0)
			ON CONFLICT(location,product_id)
			DO UPDATE SET quantity=inventory.quantity+EXCLUDED.quantity
		`, item.ProductID, item.Quantity)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update store inventory"})
			return
		}
		if err = s.recordStockTransaction(r, tx, "store", item.ProductID, "transfer_in", item.Quantity, reference, nil); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record store movement"})
			return
		}
	}
	if _, err = tx.Exec(r.Context(), `
		UPDATE stock_transfers SET status='completed',received_by=$1,received_at=NOW()
		WHERE id=$2 AND status='released'
	`, claims.UserID, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not complete transfer"})
		return
	}
	if _, err = tx.Exec(r.Context(), `
		INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
		VALUES($1,'received','stock_transfer',$2,'store receipt confirmed')
	`, claims.UserID, id); err != nil {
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
	status, exists, err := transferStatus(tx, r, id)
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
	if _, err = tx.Exec(r.Context(), `
		UPDATE stock_transfers SET status='rejected',rejected_by=$1,rejected_at=NOW(),rejection_reason=$2
		WHERE id=$3 AND status='requested'
	`, claims.UserID, input.Reason, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not reject transfer"})
		return
	}
	if _, err = tx.Exec(r.Context(), `
		INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
		VALUES($1,'rejected','stock_transfer',$2,$3)
	`, claims.UserID, id, input.Reason); err != nil {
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
		rows, err := s.db.Query(r.Context(), `SELECT id,name,role,daily_rate,wage_balance,active FROM employees ORDER BY name`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var name, role string
			var rate, balance float64
			var active bool
			if err := rows.Scan(&id, &name, &role, &rate, &balance, &active); err == nil {
				items = append(items, map[string]any{"id": id, "name": name, "role": role, "daily_rate": rate, "wage_balance": balance, "active": active})
			}
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var body struct {
			Name      string  `json:"name"`
			Role      string  `json:"role"`
			DailyRate float64 `json:"daily_rate"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		_, err := s.db.Exec(r.Context(), `INSERT INTO employees(name,role,daily_rate) VALUES($1,$2,$3)`, body.Name, body.Role, body.DailyRate)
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
		var netWage float64
		err = tx.QueryRow(r.Context(), `
			UPDATE attendance a
			SET time_out=NOW(), half_day=$1,
			    net_wage=e.daily_rate * CASE WHEN $1 THEN 0.5 ELSE 1 END
			FROM employees e
			WHERE a.employee_id=e.id AND a.employee_id=$2 AND a.work_date=CURRENT_DATE AND a.time_out IS NULL
			RETURNING a.net_wage
		`, input.HalfDay, input.EmployeeID).Scan(&netWage)
		if err != nil {
			writeJSON(w, 400, map[string]string{"error": "no attendance time-in found for today"})
			return
		}
		_, err = tx.Exec(r.Context(), `UPDATE employees SET wage_balance=wage_balance+$1 WHERE id=$2`, netWage, input.EmployeeID)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	} else {
		_, err := s.db.Exec(r.Context(), `INSERT INTO attendance(employee_id,work_date,time_in) VALUES($1,CURRENT_DATE,NOW()) ON CONFLICT(employee_id,work_date) DO UPDATE SET time_in=COALESCE(attendance.time_in,EXCLUDED.time_in)`, input.EmployeeID)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
	}
	writeJSON(w, 200, map[string]string{"message": "attendance recorded"})
}

func (s *Server) expenses(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `SELECT id,location,amount,purpose,created_at FROM petty_expenses ORDER BY created_at DESC LIMIT 100`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var location, purpose string
			var amount float64
			var created time.Time
			if err := rows.Scan(&id, &location, &amount, &purpose, &created); err == nil {
				items = append(items, map[string]any{"id": id, "location": location, "amount": amount, "purpose": purpose, "created_at": created})
			}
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
		_, err := s.db.Exec(r.Context(), `INSERT INTO petty_expenses(location,amount,purpose,cashier_id) VALUES($1,$2,$3,$4)`, input.Location, input.Amount, input.Purpose, claims.UserID)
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
		rows, err := s.db.Query(r.Context(), `SELECT id,name,username,role,active FROM users ORDER BY name`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var name, username, role string
			var active bool
			if err := rows.Scan(&id, &name, &username, &role, &active); err == nil {
				items = append(items, map[string]any{"id": id, "name": name, "username": username, "role": role, "active": active})
			}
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
		err = s.db.QueryRow(r.Context(), `INSERT INTO users(name,username,password_hash,role) VALUES($1,$2,$3,$4) RETURNING id`,
			input.Name, input.Username, string(hash), input.Role).Scan(&id)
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
			_, _ = s.db.Exec(r.Context(), `UPDATE users SET role=$1 WHERE id=$2`, input.Role, input.ID)
		}
		if input.Active != nil {
			_, _ = s.db.Exec(r.Context(), `UPDATE users SET active=$1 WHERE id=$2`, *input.Active, input.ID)
		}
		s.audit(r, "updated", "user", input.ID, "role or account status updated")
		writeJSON(w, 200, map[string]string{"message": "account updated"})
	default:
		writeJSON(w, 405, map[string]string{"error": "method not allowed"})
	}
}

func (s *Server) customers(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `SELECT id,name,COALESCE(phone,''),suki_discount,active FROM customers WHERE active=true ORDER BY name`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var name, phone string
			var discount float64
			var active bool
			if err := rows.Scan(&id, &name, &phone, &discount, &active); err == nil {
				items = append(items, map[string]any{"id": id, "name": name, "phone": phone, "suki_discount": discount, "active": active})
			}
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
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Name == "" {
			writeJSON(w, 400, map[string]string{"error": "name is required"})
			return
		}
		var id int64
		err := s.db.QueryRow(r.Context(), `INSERT INTO customers(name,phone,suki_discount) VALUES($1,$2,$3) RETURNING id`,
			input.Name, input.Phone, input.SukiDiscount).Scan(&id)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "created", "customer", id, "suki customer profile created")
		writeJSON(w, 201, map[string]any{"id": id})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) suppliers(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `SELECT id,name,COALESCE(contact,'') FROM suppliers ORDER BY name`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var name, contact string
			if err := rows.Scan(&id, &name, &contact); err == nil {
				items = append(items, map[string]any{"id": id, "name": name, "contact": contact})
			}
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			Name, Contact string
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.Name == "" {
			writeJSON(w, 400, map[string]string{"error": "name is required"})
			return
		}
		var id int64
		err := s.db.QueryRow(r.Context(), `INSERT INTO suppliers(name,contact) VALUES($1,$2) RETURNING id`, input.Name, input.Contact).Scan(&id)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 201, map[string]any{"id": id})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) purchases(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `SELECT po.id,COALESCE(s.name,''),po.receipt_reference,po.status,po.total_cost,COALESCE(po.discrepancy,''),po.created_at FROM purchase_orders po LEFT JOIN suppliers s ON s.id=po.supplier_id ORDER BY po.created_at DESC`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var supplier, reference, status, discrepancy string
			var total float64
			var created time.Time
			if err := rows.Scan(&id, &supplier, &reference, &status, &total, &discrepancy, &created); err == nil {
				items = append(items, map[string]any{"id": id, "supplier": supplier, "receipt_reference": reference, "status": status, "total_cost": total, "discrepancy": discrepancy, "created_at": created})
			}
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			SupplierID       int64  `json:"supplier_id"`
			ReceiptReference string `json:"receipt_reference"`
			Items            []struct {
				ProductID       int64   `json:"product_id"`
				CountedQuantity int     `json:"counted_quantity"`
				DamagedQuantity int     `json:"damaged_quantity"`
				UnitCost        float64 `json:"unit_cost"`
			} `json:"items"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || len(input.Items) == 0 {
			writeJSON(w, 400, map[string]string{"error": "items are required"})
			return
		}
		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer tx.Rollback(r.Context())
		claims, _ := claimsFromRequest(r, s.secret)
		var total float64
		for _, item := range input.Items {
			total += float64(item.CountedQuantity-item.DamagedQuantity) * item.UnitCost
		}
		var purchaseID int64
		err = tx.QueryRow(r.Context(), `INSERT INTO purchase_orders(supplier_id,receipt_reference,status,total_cost,received_at,created_by) VALUES($1,$2,'completed',$3,NOW(),$4) RETURNING id`,
			input.SupplierID, input.ReceiptReference, total, claims.UserID).Scan(&purchaseID)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		for _, item := range input.Items {
			sellable := item.CountedQuantity - item.DamagedQuantity
			if sellable < 0 {
				sellable = 0
			}
			_, err = tx.Exec(r.Context(), `INSERT INTO purchase_order_items(purchase_order_id,product_id,ordered_quantity,received_quantity,damaged_quantity,unit_cost) VALUES($1,$2,$3,$4,$5,$6)`,
				purchaseID, item.ProductID, item.CountedQuantity, item.CountedQuantity, item.DamagedQuantity, item.UnitCost)
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			_, err = tx.Exec(r.Context(), `INSERT INTO inventory(location,product_id,quantity,empty_bottles) VALUES('warehouse',$1,$2,0) ON CONFLICT(location,product_id) DO UPDATE SET quantity=inventory.quantity+EXCLUDED.quantity`,
				item.ProductID, sellable)
			if err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			cost := item.UnitCost
			if err = s.recordStockTransaction(r, tx, "warehouse", item.ProductID, "stock_in", sellable, fmt.Sprintf("purchase:%d", purchaseID), &cost); err != nil {
				writeJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			if item.DamagedQuantity > 0 {
				_, err = tx.Exec(r.Context(), `INSERT INTO damaged_stock(location,product_id,quantity,reason,absorbed_cost,recorded_by) VALUES('warehouse',$1,$2,'delivery damage',$3,$4)`,
					item.ProductID, item.DamagedQuantity, float64(item.DamagedQuantity)*item.UnitCost, claims.UserID)
				if err != nil {
					writeJSON(w, 500, map[string]string{"error": err.Error()})
					return
				}
			}
		}
		if err = tx.Commit(r.Context()); err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "completed", "purchase_order", purchaseID, "supplier stock-in completed")
		writeJSON(w, 201, map[string]any{"id": purchaseID, "total_cost": total})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) bottleReturns(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `
			SELECT br.id,br.location,COALESCE(p.name,''),br.quantity,
			       br.deposit_amount::text,br.refund_amount::text,
			       COALESCE(br.receipt_reference,''),br.created_at
			FROM bottle_returns br
			LEFT JOIN products p ON p.id=br.product_id
			ORDER BY br.created_at DESC LIMIT 100
		`)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load bottle returns"})
			return
		}
		defer rows.Close()
		items := make([]map[string]any, 0)
		for rows.Next() {
			var id int64
			var location, product, deposit, refund, reference string
			var quantity int
			var created time.Time
			if err := rows.Scan(&id, &location, &product, &quantity, &deposit, &refund, &reference, &created); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read bottle returns"})
				return
			}
			items = append(items, map[string]any{
				"id": id, "location": location, "product": product, "quantity": quantity,
				"deposit_amount": json.Number(deposit), "refund_amount": json.Number(refund),
				"receipt_reference": reference, "created_at": created,
			})
		}
		if err := rows.Err(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read bottle returns"})
			return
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
		var location, status string
		err = tx.QueryRow(r.Context(), `SELECT location,status FROM sales WHERE id=$1 FOR UPDATE`, saleID).Scan(&location, &status)
		if err == pgx.ErrNoRows {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt not found"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not validate receipt"})
			return
		}
		if status != "completed" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt is not for a completed sale"})
			return
		}
		if location == "store" && claims.Role == "warehouse_cashier" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "warehouse cashier cannot refund store sales"})
			return
		}
		if location == "warehouse" && claims.Role == "store_cashier" {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "store cashier cannot refund warehouse sales"})
			return
		}
		var sold int
		var depositText string
		err = tx.QueryRow(r.Context(), `
			SELECT SUM(si.quantity-si.returned_bottles),MAX(si.bottle_deposit)::text
			FROM sale_items si
			WHERE si.sale_id=$1 AND si.product_id=$2
			GROUP BY si.product_id
		`, saleID, input.ProductID).Scan(&sold, &depositText)
		if err == pgx.ErrNoRows {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "product is not on this receipt"})
			return
		}
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not validate receipt items"})
			return
		}
		depositPerBottleCents, err := parseCents(depositText)
		if err != nil || depositPerBottleCents <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "receipt has no refundable bottle deposit for this product"})
			return
		}
		var alreadyReturned int
		err = tx.QueryRow(r.Context(), `
			SELECT COALESCE(SUM(quantity),0)
			FROM bottle_returns
			WHERE sale_id=$1 AND (product_id=$2 OR product_id IS NULL)
		`, saleID, input.ProductID).Scan(&alreadyReturned)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not check previous bottle returns"})
			return
		}
		if !validBottleReturnQuantity(input.Quantity, sold, alreadyReturned) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "return quantity exceeds the unreturned bottles on this receipt"})
			return
		}
		refundCents, err := calculateBottleRefundCents(depositPerBottleCents, input.Quantity)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid bottle refund amount"})
			return
		}
		var id int64
		err = tx.QueryRow(r.Context(), `
			INSERT INTO bottle_returns(sale_id,product_id,location,quantity,deposit_amount,refund_amount,receipt_reference,processed_by)
			VALUES($1,$2,$3,$4,$5::numeric/100,$5::numeric/100,$6,$7)
			RETURNING id
		`, saleID, input.ProductID, location, input.Quantity, refundCents, strconv.FormatInt(saleID, 10), claims.UserID).Scan(&id)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record bottle return"})
			return
		}
		if _, err = tx.Exec(r.Context(), `
			INSERT INTO inventory(location,product_id,quantity,empty_bottles)
			VALUES($1,$2,0,$3)
			ON CONFLICT(location,product_id)
			DO UPDATE SET empty_bottles=inventory.empty_bottles+EXCLUDED.empty_bottles
		`, location, input.ProductID, input.Quantity); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update empty bottle inventory"})
			return
		}
		if _, err = tx.Exec(r.Context(), `
			INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
			VALUES($1,'processed','bottle_return',$2,'receipt-validated bottle deposit refund')
		`, claims.UserID, id); err != nil {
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
		rows, err := s.db.Query(r.Context(), `SELECT d.id,d.location,p.name,d.quantity,d.reason,d.absorbed_cost,d.created_at FROM damaged_stock d JOIN products p ON p.id=d.product_id ORDER BY d.created_at DESC`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var location, product, reason string
			var quantity int
			var cost float64
			var created time.Time
			if err := rows.Scan(&id, &location, &product, &quantity, &reason, &cost, &created); err == nil {
				items = append(items, map[string]any{"id": id, "location": location, "product": product, "quantity": quantity, "reason": reason, "absorbed_cost": cost, "created_at": created})
			}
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
		tag, err := tx.Exec(r.Context(), `UPDATE inventory SET quantity=GREATEST(quantity-$1,0) WHERE location=$2 AND product_id=$3`, input.Quantity, input.Location, input.ProductID)
		if err != nil || tag.RowsAffected() == 0 {
			writeJSON(w, 400, map[string]string{"error": "inventory location or product not found"})
			return
		}
		cost := float64(input.Quantity) * input.UnitCost
		var id int64
		err = tx.QueryRow(r.Context(), `INSERT INTO damaged_stock(location,product_id,quantity,reason,absorbed_cost,recorded_by) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`,
			input.Location, input.ProductID, input.Quantity, input.Reason, cost, claims.UserID).Scan(&id)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		unitCost := input.UnitCost
		if err = s.recordStockTransaction(r, tx, input.Location, input.ProductID, "damage", -input.Quantity, fmt.Sprintf("damage:%d", id), &unitCost); err != nil {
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
		rows, err := s.db.Query(r.Context(), `SELECT id,COALESCE(sale_id,0),COALESCE(customer_name,''),COALESCE(destination,''),COALESCE(driver_name,''),status,dispatched_at,confirmed_at FROM deliveries ORDER BY id DESC`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id, saleID int64
			var customer, destination, driver, status string
			var dispatched, confirmed *time.Time
			if err := rows.Scan(&id, &saleID, &customer, &destination, &driver, &status, &dispatched, &confirmed); err == nil {
				items = append(items, map[string]any{"id": id, "sale_id": saleID, "customer_name": customer, "destination": destination, "driver_name": driver, "status": status, "dispatched_at": dispatched, "confirmed_at": confirmed})
			}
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
			Confirm      bool   `json:"confirm"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		claims, _ := claimsFromRequest(r, s.secret)
		status := "pending"
		if input.Confirm {
			status = "completed"
		}
		var id int64
		err := s.db.QueryRow(r.Context(), `INSERT INTO deliveries(sale_id,customer_name,destination,driver_name,status,dispatched_at,confirmed_at,confirmed_by) VALUES($1,$2,$3,$4,$5,NOW(),CASE WHEN $5='completed' THEN NOW() ELSE NULL END,$6) RETURNING id`,
			input.SaleID, input.CustomerName, input.Destination, input.DriverName, status, claims.UserID).Scan(&id)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, status, "delivery", id, "delivery record updated")
		writeJSON(w, 201, map[string]any{"id": id, "status": status})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) shifts(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		rows, err := s.db.Query(r.Context(), `SELECT id,location,expected_cash,actual_cash,status,cash_discrepancy,inventory_discrepancy,opened_at,closed_at FROM shift_records ORDER BY opened_at DESC LIMIT 100`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var location, status string
			var expected, actual, cashDiff, inventoryDiff float64
			var opened time.Time
			var closed *time.Time
			if err := rows.Scan(&id, &location, &expected, &actual, &status, &cashDiff, &inventoryDiff, &opened, &closed); err == nil {
				items = append(items, map[string]any{"id": id, "location": location, "expected_cash": expected, "actual_cash": actual, "status": status, "cash_discrepancy": cashDiff, "inventory_discrepancy": inventoryDiff, "opened_at": opened, "closed_at": closed})
			}
		}
		writeJSON(w, 200, items)
		return
	}
	if r.Method == http.MethodPost {
		var input struct {
			Location          string  `json:"location"`
			ActualCash        float64 `json:"actual_cash"`
			InventoryMismatch float64 `json:"inventory_mismatch"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			writeJSON(w, 400, map[string]string{"error": "invalid request"})
			return
		}
		var salesTotal, expenses float64
		_ = s.db.QueryRow(r.Context(), `SELECT COALESCE(SUM(total),0) FROM sales WHERE location=$1 AND created_at::date=CURRENT_DATE`, input.Location).Scan(&salesTotal)
		_ = s.db.QueryRow(r.Context(), `SELECT COALESCE(SUM(amount),0) FROM petty_expenses WHERE location=$1 AND created_at::date=CURRENT_DATE`, input.Location).Scan(&expenses)
		expected := salesTotal - expenses
		cashDiff := input.ActualCash - expected
		claims, _ := claimsFromRequest(r, s.secret)
		var id int64
		status := "matched"
		if cashDiff != 0 || input.InventoryMismatch != 0 {
			status = "discrepancy"
		}
		err := s.db.QueryRow(r.Context(), `INSERT INTO shift_records(location,cashier_id,expected_cash,actual_cash,status,cash_discrepancy,inventory_discrepancy,closed_at) VALUES($1,$2,$3,$4,$5,$6,$7,NOW()) RETURNING id`,
			input.Location, claims.UserID, expected, input.ActualCash, status, cashDiff, input.InventoryMismatch).Scan(&id)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		s.audit(r, "closed", "shift", id, "shift reconciliation completed")
		writeJSON(w, 201, map[string]any{"id": id, "expected_cash": expected, "actual_cash": input.ActualCash, "cash_discrepancy": cashDiff, "inventory_discrepancy": input.InventoryMismatch, "status": status})
		return
	}
	writeJSON(w, 405, map[string]string{"error": "method not allowed"})
}

func (s *Server) advances(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		rows, err := s.db.Query(r.Context(), `
			SELECT a.id,e.name,a.amount::text,a.status,a.repaid_amount::text,
			       COALESCE(requester.name,''),COALESCE(approver.name,''),
			       COALESCE(disburser.name,''),COALESCE(rejecter.name,''),
			       COALESCE(a.requested_at,a.created_at),a.approved_at,a.disbursed_at,a.rejected_at,
			       a.rejection_reason
			FROM advances a
			JOIN employees e ON e.id=a.employee_id
			LEFT JOIN users requester ON requester.id=a.requested_by
			LEFT JOIN users approver ON approver.id=a.approved_by
			LEFT JOIN users disburser ON disburser.id=a.disbursed_by
			LEFT JOIN users rejecter ON rejecter.id=a.rejected_by
			ORDER BY a.created_at DESC,a.id DESC
		`)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load cash advances"})
			return
		}
		defer rows.Close()
		items := make([]map[string]any, 0)
		for rows.Next() {
			var id int64
			var name, status, requestedBy, approvedBy, disbursedBy, rejectedBy, rejectionReason string
			var amount, repaid string
			var requestedAt time.Time
			var approvedAt, disbursedAt, rejectedAt *time.Time
			if err := rows.Scan(
				&id, &name, &amount, &status, &repaid, &requestedBy, &approvedBy,
				&disbursedBy, &rejectedBy, &requestedAt, &approvedAt, &disbursedAt,
				&rejectedAt, &rejectionReason,
			); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read cash advances"})
				return
			}
			items = append(items, map[string]any{
				"id": id, "employee": name, "amount": json.Number(amount), "status": status,
				"repaid_amount": json.Number(repaid), "requested_by": requestedBy, "approved_by": approvedBy,
				"disbursed_by": disbursedBy, "rejected_by": rejectedBy,
				"requested_at": requestedAt, "approved_at": approvedAt, "disbursed_at": disbursedAt,
				"rejected_at": rejectedAt, "rejection_reason": rejectionReason,
			})
		}
		if err := rows.Err(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read cash advances"})
			return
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
	var id int64
	err = tx.QueryRow(r.Context(), `
		INSERT INTO advances(employee_id,amount,status,requested_by,requested_at)
		SELECT id,$2::numeric/100,'pending',$3,NOW() FROM employees
		WHERE id=$1 AND active=true
		RETURNING id
	`, input.EmployeeID, amountCents, claims.UserID).Scan(&id)
	if err == pgx.ErrNoRows {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "active employee not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create cash advance request"})
		return
	}
	if _, err = tx.Exec(r.Context(), `
		INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
		VALUES($1,'requested','cash_advance',$2,'cash advance approval requested')
	`, claims.UserID, id); err != nil {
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
	var currentStatus string
	err = tx.QueryRow(r.Context(), `SELECT status FROM advances WHERE id=$1 FOR UPDATE`, id).Scan(&currentStatus)
	if err == pgx.ErrNoRows {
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
		_, err = tx.Exec(r.Context(), `
			UPDATE advances SET status='approved',approved_by=$1,approved_at=NOW()
			WHERE id=$2 AND status='pending'
		`, claims.UserID, id)
	} else {
		_, err = tx.Exec(r.Context(), `
			UPDATE advances SET status='rejected',rejected_by=$1,rejected_at=NOW(),rejection_reason=$2
			WHERE id=$3 AND status='pending'
		`, claims.UserID, reason, id)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update cash advance"})
		return
	}
	details := "cash advance approved"
	if !approve {
		details = reason
	}
	if _, err = tx.Exec(r.Context(), `
		INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
		VALUES($1,$2,'cash_advance',$3,$4)
	`, claims.UserID, status, id, details); err != nil {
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
	tx, err := s.db.Begin(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start advance disbursement"})
		return
	}
	defer tx.Rollback(r.Context())
	var employeeID int64
	err = tx.QueryRow(r.Context(), `SELECT employee_id FROM advances WHERE id=$1`, id).Scan(&employeeID)
	if err == pgx.ErrNoRows {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "cash advance not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load cash advance"})
		return
	}
	var wageBalance string
	err = tx.QueryRow(r.Context(), `SELECT wage_balance::text FROM employees WHERE id=$1 FOR UPDATE`, employeeID).Scan(&wageBalance)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not lock employee wage balance"})
		return
	}
	var advanceAmountText, status string
	err = tx.QueryRow(r.Context(), `SELECT amount::text,status FROM advances WHERE id=$1 FOR UPDATE`, id).Scan(&advanceAmountText, &status)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not lock cash advance"})
		return
	}
	if status != "approved" {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "only approved advances can be disbursed"})
		return
	}
	advanceAmountCents, err := parseCents(advanceAmountText)
	if err != nil || advanceAmountCents <= 0 {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "cash advance amount is invalid"})
		return
	}
	if _, err = parseCents(wageBalance); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "employee wage balance is invalid"})
		return
	}
	if _, err = tx.Exec(r.Context(), `
		UPDATE employees SET wage_balance=wage_balance-$1::numeric/100 WHERE id=$2
	`, advanceAmountCents, employeeID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update employee wage balance"})
		return
	}
	if _, err = tx.Exec(r.Context(), `
		UPDATE advances SET status='disbursed',disbursed_by=$1,disbursed_at=NOW()
		WHERE id=$2 AND status='approved'
	`, claims.UserID, id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not record advance disbursement"})
		return
	}
	if _, err = tx.Exec(r.Context(), `
		INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
		VALUES($1,'disbursed','cash_advance',$2,'cash advance disbursed and applied to wage balance')
	`, claims.UserID, id); err != nil {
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
		rows, err := s.db.Query(r.Context(), `SELECT pp.id,e.name,pp.gross_amount::text,pp.advance_deduction::text,pp.net_amount::text,pp.remaining_balance::text,pp.paid_at FROM payroll_payouts pp JOIN employees e ON e.id=pp.employee_id ORDER BY pp.paid_at DESC`)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		defer rows.Close()
		items := []map[string]any{}
		for rows.Next() {
			var id int64
			var name string
			var gross, deduction, net, remaining string
			var paid time.Time
			if err := rows.Scan(&id, &name, &gross, &deduction, &net, &remaining, &paid); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read payroll payouts"})
				return
			}
			items = append(items, map[string]any{
				"id": id, "employee": name, "gross_amount": json.Number(gross),
				"advance_deduction": json.Number(deduction), "net_amount": json.Number(net),
				"remaining_balance": json.Number(remaining), "paid_at": paid,
			})
		}
		if err := rows.Err(); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read payroll payouts"})
			return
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
			EmployeeID int64       `json:"employee_id"`
			Gross      json.Number `json:"gross_amount"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&input); err != nil || input.EmployeeID <= 0 {
			writeJSON(w, 400, map[string]string{"error": "invalid payout"})
			return
		}
		grossCents, err := parseCents(input.Gross.String())
		if err != nil || grossCents <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "gross payout must be a positive amount with at most two decimal places"})
			return
		}
		tx, err := s.db.Begin(r.Context())
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not start payroll payout"})
			return
		}
		defer tx.Rollback(r.Context())
		var wageBalanceText string
		err = tx.QueryRow(r.Context(), `SELECT wage_balance::text FROM employees WHERE id=$1 FOR UPDATE`, input.EmployeeID).Scan(&wageBalanceText)
		if err == pgx.ErrNoRows {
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
		rows, err := tx.Query(r.Context(), `
			SELECT id,amount::text,repaid_amount::text
			FROM advances
			WHERE employee_id=$1 AND status='disbursed'
			ORDER BY created_at,id
			FOR UPDATE
		`, input.EmployeeID)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load outstanding advances"})
			return
		}
		var outstandingCents int64
		for rows.Next() {
			var advanceID int64
			var amountText, repaidText string
			if err = rows.Scan(&advanceID, &amountText, &repaidText); err != nil {
				rows.Close()
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read outstanding advances"})
				return
			}
			amountCents, amountErr := parseCents(amountText)
			repaidCents, repaidErr := parseCents(repaidText)
			if amountErr != nil || repaidErr != nil || repaidCents > amountCents {
				rows.Close()
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "outstanding advance amount is invalid"})
				return
			}
			openAdvances = append(openAdvances, advanceBalance{id: advanceID, amount: amountCents, repaid: repaidCents})
			outstandingCents += amountCents - repaidCents
		}
		if err = rows.Err(); err != nil {
			rows.Close()
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read outstanding advances"})
			return
		}
		rows.Close()
		deductionCents, netCents, remainingCents, err := calculatePayrollCents(grossCents, wageBalanceCents, outstandingCents)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "gross payout exceeds the employee's available wage balance"})
			return
		}
		var id int64
		err = tx.QueryRow(r.Context(), `
			INSERT INTO payroll_payouts(employee_id,gross_amount,advance_deduction,net_amount,remaining_balance,approved_by)
			VALUES($1,$2::numeric/100,$3::numeric/100,$4::numeric/100,$5::numeric/100,$6)
			RETURNING id
		`, input.EmployeeID, grossCents, deductionCents, netCents, remainingCents, claims.UserID).Scan(&id)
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
			if _, err = tx.Exec(r.Context(), `
				UPDATE advances SET repaid_amount=$1::numeric/100,status=$2
				WHERE id=$3 AND status='disbursed'
			`, repaid, status, advance.id); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update advance repayment"})
				return
			}
			toRepayCents -= applied
		}
		if toRepayCents != 0 {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "advance repayment allocation did not balance"})
			return
		}
		if _, err = tx.Exec(r.Context(), `UPDATE employees SET wage_balance=$1::numeric/100 WHERE id=$2`, remainingCents, input.EmployeeID); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not update employee wage balance"})
			return
		}
		if _, err = tx.Exec(r.Context(), `
			INSERT INTO audit_logs(actor_id,action,entity_type,entity_id,details)
			VALUES($1,'paid','payroll_payout',$2,'salary payout disbursed')
		`, claims.UserID, id); err != nil {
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
	var startParam, endParam any
	if filters.StartDate != nil {
		startParam = *filters.StartDate
	}
	if filters.EndDate != nil {
		endParam = *filters.EndDate
	}
	var salesTotal, purchaseCost, payrollCost float64
	if err := s.db.QueryRow(r.Context(), `
		SELECT COALESCE(SUM(total),0)
		FROM sales
		WHERE status='completed'
		  AND ($1::date IS NULL OR created_at >= $1::date)
		  AND ($2::date IS NULL OR created_at < $2::date + INTERVAL '1 day')
		  AND ($3::text='all' OR location=$3)
	`, startParam, endParam, filters.Location).Scan(&salesTotal); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered sales"})
		return
	}
	if err := s.db.QueryRow(r.Context(), `
		SELECT COALESCE(SUM(total_cost),0)
		FROM purchase_orders
		WHERE status='completed'
		  AND ($1::date IS NULL OR COALESCE(received_at,created_at) >= $1::date)
		  AND ($2::date IS NULL OR COALESCE(received_at,created_at) < $2::date + INTERVAL '1 day')
		  AND ($3::text='all' OR $3='warehouse')
	`, startParam, endParam, filters.Location).Scan(&purchaseCost); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered purchase costs"})
		return
	}
	if err := s.db.QueryRow(r.Context(), `
		SELECT COALESCE(SUM(net_amount),0)
		FROM payroll_payouts
		WHERE ($1::date IS NULL OR paid_at >= $1::date)
		  AND ($2::date IS NULL OR paid_at < $2::date + INTERVAL '1 day')
	`, startParam, endParam).Scan(&payrollCost); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not calculate filtered payroll costs"})
		return
	}
	rows, err := s.db.Query(r.Context(), `
		SELECT p.name,COALESCE(SUM(si.quantity),0) AS units
		FROM sale_items si
		JOIN products p ON p.id=si.product_id
		JOIN sales s ON s.id=si.sale_id
		WHERE s.status='completed'
		  AND ($1::date IS NULL OR s.created_at >= $1::date)
		  AND ($2::date IS NULL OR s.created_at < $2::date + INTERVAL '1 day')
		  AND ($3::text='all' OR s.location=$3)
		GROUP BY p.id,p.name
		ORDER BY units DESC,p.name
	`, startParam, endParam, filters.Location)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not load filtered product movement"})
		return
	}
	defer rows.Close()
	movement := make([]map[string]any, 0)
	for rows.Next() {
		var name string
		var units int64
		if err := rows.Scan(&name, &units); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read filtered product movement"})
			return
		}
		movement = append(movement, map[string]any{"product": name, "units_sold": units})
	}
	if err := rows.Err(); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not read filtered product movement"})
		return
	}
	var estimatedProfit any
	if filters.Location == "all" {
		estimatedProfit = salesTotal - purchaseCost - payrollCost
	}
	startDate, endDate := "", ""
	if filters.StartDate != nil {
		startDate = filters.StartDate.Format("2006-01-02")
	}
	if filters.EndDate != nil {
		endDate = filters.EndDate.Format("2006-01-02")
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"filters": map[string]any{
			"start_date": startDate,
			"end_date":   endDate,
			"location":   filters.Location,
		},
		"sales_total":      salesTotal,
		"purchase_cost":    purchaseCost,
		"payroll_cost":     payrollCost,
		"estimated_profit": estimatedProfit,
		"product_movement": movement,
	})
}

var _ pgx.Rows
