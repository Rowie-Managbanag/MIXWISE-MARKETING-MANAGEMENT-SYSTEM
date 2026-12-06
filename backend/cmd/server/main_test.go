package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/golang-jwt/jwt/v5"
	"github.com/jackc/pgx/v5/pgtype"
	dbgen "mixwise/backend/internal/db"
)

type dashboardQueryStub struct {
	dbgen.Querier
	err error
}

func (s dashboardQueryStub) GetTodaySales(context.Context) (float64, error) {
	return 0, s.err
}

func signedOwnerRequest(t *testing.T, secret []byte) *http.Request {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		UserID: 1,
		Role:   "owner",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	signed, err := token.SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	request.Header.Set("Authorization", "Bearer "+signed)
	return request
}

func signedStoreRequest(t *testing.T, secret []byte) *http.Request {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		UserID: 2,
		Role:   "store_cashier",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	signed, err := token.SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	request.Header.Set("Authorization", "Bearer "+signed)
	return request
}

func TestHealth(t *testing.T) {
	server := &Server{}
	request := httptest.NewRequest(http.MethodGet, "/api/health", nil)
	response := httptest.NewRecorder()

	server.health(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.Code)
	}
}

func TestSupplierCapitalPriceRequiresValidIDsAndSupportedCostRange(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "missing supplier", body: `{"product_id":1,"unit_cost":10}`},
		{name: "negative price", body: `{"supplier_id":1,"product_id":1,"unit_cost":-0.01}`},
		{name: "price exceeds database range", body: `{"supplier_id":1,"product_id":1,"unit_cost":10000000000}`},
	}
	secret := []byte("supplier-price-test-secret")
	server := &Server{secret: secret}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			authorized := signedOwnerRequest(t, secret)
			request := httptest.NewRequest(http.MethodPost, "/api/supplier-prices", strings.NewReader(test.body))
			request.Header.Set("Authorization", authorized.Header.Get("Authorization"))
			response := httptest.NewRecorder()

			server.supplierPrices(response, request)

			if response.Code != http.StatusBadRequest {
				t.Fatalf("expected status 400, got %d: %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestCustomerSukiStatusRequiresOwnerApproval(t *testing.T) {
	tests := []struct {
		name     string
		role     string
		discount float64
		want     string
	}{
		{name: "no requested discount", role: "warehouse_cashier", discount: 0, want: "standard"},
		{name: "cashier request waits for owner", role: "warehouse_cashier", discount: 12.5, want: "pending"},
		{name: "owner may approve directly", role: "owner", discount: 12.5, want: "approved"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := customerSukiStatus(test.role, test.discount); got != test.want {
				t.Fatalf("customerSukiStatus(%q, %v) = %q, want %q", test.role, test.discount, got, test.want)
			}
		})
	}
}

func TestValidAuthorizedSukiPrice(t *testing.T) {
	tests := []struct {
		name     string
		base     float64
		discount float64
		price    float64
		want     bool
	}{
		{name: "price at approved minimum", base: 100, discount: 10, price: 90, want: true},
		{name: "partial discretionary adjustment", base: 100, discount: 10, price: 95, want: true},
		{name: "standard price remains allowed", base: 100, discount: 10, price: 100, want: true},
		{name: "below approved limit", base: 100, discount: 10, price: 89.99, want: false},
		{name: "above standard wholesale price", base: 100, discount: 10, price: 100.01, want: false},
		{name: "without approved discount", base: 100, discount: 0, price: 95, want: false},
		{name: "fractional cent", base: 100, discount: 10, price: 95.001, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validAuthorizedSukiPrice(test.base, test.discount, test.price); got != test.want {
				t.Fatalf("validAuthorizedSukiPrice(%v, %v, %v) = %t, want %t", test.base, test.discount, test.price, got, test.want)
			}
		})
	}
}

func TestCalculateEstimatedProfitIncludesOperatingCosts(t *testing.T) {
	got := calculateEstimatedProfit(1000, 400, 200, 50)
	if got != 350 {
		t.Fatalf("calculateEstimatedProfit() = %v, want 350", got)
	}
}

func TestValidatePurchaseOrderRequiresPositiveQuantities(t *testing.T) {
	tests := []struct {
		name  string
		items []purchaseOrderItemInput
		want  bool
	}{
		{name: "valid multi-item order", items: []purchaseOrderItemInput{
			{ProductID: 1, OrderedQuantity: 10, UnitCost: 25},
			{ProductID: 2, OrderedQuantity: 3, UnitCost: 0},
		}, want: true},
		{name: "zero ordered quantity", items: []purchaseOrderItemInput{
			{ProductID: 1, OrderedQuantity: 0, UnitCost: 25},
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validatePurchaseOrder(1, test.items)
			if (err == nil) != test.want {
				t.Fatalf("validatePurchaseOrder() error = %v, success wanted %t", err, test.want)
			}
		})
	}
}

func TestValidatePurchaseStockInRecordsDiscrepanciesAndFullCost(t *testing.T) {
	orderedQuantity := 12
	receiptQuantity := 10
	items := []purchaseStockInItem{
		{
			ProductID:       4,
			OrderedQuantity: &orderedQuantity,
			ReceiptQuantity: &receiptQuantity,
			CountedQuantity: 9,
			DamagedQuantity: 2,
			UnitCost:        5,
		},
		{ProductID: 5, CountedQuantity: 3, UnitCost: 7},
	}

	if _, _, err := validatePurchaseStockIn(1, "RC-104", items, false); err == nil {
		t.Fatal("expected an unconfirmed receipt discrepancy to be rejected")
	}

	totalCost, discrepancy, err := validatePurchaseStockIn(1, "RC-104", items, true)
	if err != nil {
		t.Fatalf("validatePurchaseStockIn() error = %v", err)
	}
	if totalCost != 66 {
		t.Fatalf("total cost = %v, want 66 including damaged goods and all receipt lines", totalCost)
	}
	if discrepancy == "" {
		t.Fatal("expected receipt/count mismatch to be recorded")
	}
	if !strings.Contains(discrepancy, "ordered quantity 12, supplier receipt quantity 10") ||
		!strings.Contains(discrepancy, "supplier receipt quantity 10, counted quantity 9") {
		t.Fatalf("discrepancy = %q, want both order/receipt and receipt/count differences", discrepancy)
	}
}

func TestValidatePurchaseStockInRejectsInvalidDamagedQuantity(t *testing.T) {
	items := []purchaseStockInItem{{
		ProductID:       4,
		CountedQuantity: 2,
		DamagedQuantity: 3,
		UnitCost:        5,
	}}
	if _, _, err := validatePurchaseStockIn(1, "RC-104", items, true); err == nil {
		t.Fatal("expected damaged quantity greater than counted quantity to be rejected")
	}
}

func TestRequireRoleAllowsOwner(t *testing.T) {
	secret := []byte("test-secret")
	server := &Server{secret: secret}
	request := signedOwnerRequest(t, secret)
	response := httptest.NewRecorder()
	called := false

	handler := server.requireRole("owner", func(w http.ResponseWriter, r *http.Request) {
		called = true
		w.WriteHeader(http.StatusOK)
	})
	handler(response, request)

	if !called {
		t.Fatal("owner request was rejected")
	}
	if response.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.Code)
	}
}

func TestRequireRoleRejectsStoreCashier(t *testing.T) {
	secret := []byte("test-secret")
	server := &Server{secret: secret}
	request := signedStoreRequest(t, secret)
	response := httptest.NewRecorder()

	handler := server.requireRole("owner", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d", response.Code)
	}
}

func TestRequireOneOfRolesAllowsWarehouseCashier(t *testing.T) {
	secret := []byte("test-secret")
	server := &Server{secret: secret}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, Claims{
		UserID: 3,
		Role:   "warehouse_cashier",
		RegisteredClaims: jwt.RegisteredClaims{
			ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour)),
		},
	})
	signed, err := token.SignedString(secret)
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/test", nil)
	request.Header.Set("Authorization", "Bearer "+signed)
	response := httptest.NewRecorder()

	handler := server.requireOneOfRoles(
		[]string{"owner", "warehouse_cashier"},
		func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		},
	)
	handler(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("expected status 200, got %d", response.Code)
	}
}

func TestCashierCannotCreateEmployeeProfiles(t *testing.T) {
	secret := []byte("test-secret")
	server := &Server{secret: secret}
	request := signedStoreRequest(t, secret)
	request.Method = http.MethodPost
	response := httptest.NewRecorder()

	server.employees(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d", response.Code)
	}
}

func TestValidTransferItems(t *testing.T) {
	tests := []struct {
		name  string
		items []transferRequestItem
		valid bool
	}{
		{name: "one positive item", items: []transferRequestItem{{ProductID: 1, Quantity: 2}}, valid: true},
		{name: "empty items", items: []transferRequestItem{}, valid: false},
		{name: "zero product", items: []transferRequestItem{{ProductID: 0, Quantity: 2}}, valid: false},
		{name: "zero quantity", items: []transferRequestItem{{ProductID: 1, Quantity: 0}}, valid: false},
		{name: "duplicate product", items: []transferRequestItem{{ProductID: 1, Quantity: 2}, {ProductID: 1, Quantity: 3}}, valid: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validTransferItems(test.items); got != test.valid {
				t.Fatalf("validTransferItems() = %t, want %t", got, test.valid)
			}
		})
	}
}

func TestTransferRolePermissions(t *testing.T) {
	tests := []struct {
		role   string
		action string
		allow  bool
	}{
		{role: "store_cashier", action: "request", allow: true},
		{role: "warehouse_cashier", action: "request", allow: false},
		{role: "warehouse_cashier", action: "release", allow: true},
		{role: "store_cashier", action: "release", allow: false},
		{role: "store_cashier", action: "receive", allow: true},
		{role: "warehouse_cashier", action: "receive", allow: false},
		{role: "owner", action: "release", allow: true},
		{role: "owner", action: "unknown", allow: false},
	}

	for _, test := range tests {
		t.Run(test.role+"/"+test.action, func(t *testing.T) {
			if got := transferRoleAllowed(test.role, test.action); got != test.allow {
				t.Fatalf("transferRoleAllowed(%q, %q) = %t, want %t", test.role, test.action, got, test.allow)
			}
		})
	}
}

func TestParseCents(t *testing.T) {
	tests := []struct {
		value string
		want  int64
		valid bool
	}{
		{value: "125", want: 12500, valid: true},
		{value: "12.3", want: 1230, valid: true},
		{value: "0.01", want: 1, valid: true},
		{value: "-0.05", want: -5, valid: true},
		{value: "1.234", valid: false},
		{value: "1e3", valid: false},
		{value: "1,000", valid: false},
		{value: " 1.00", valid: false},
		{value: "10000000000.00", valid: false},
	}

	for _, test := range tests {
		t.Run(test.value, func(t *testing.T) {
			got, err := parseCents(test.value)
			if test.valid && (err != nil || got != test.want) {
				t.Fatalf("parseCents(%q) = %d, %v; want %d", test.value, got, err, test.want)
			}
			if !test.valid && err == nil {
				t.Fatalf("parseCents(%q) unexpectedly succeeded", test.value)
			}
		})
	}
}

func TestFormatCents(t *testing.T) {
	tests := []struct {
		cents int64
		want  string
	}{
		{cents: 0, want: "0.00"},
		{cents: 5, want: "0.05"},
		{cents: 1230, want: "12.30"},
		{cents: -1230, want: "-12.30"},
	}

	for _, test := range tests {
		if got := formatCents(test.cents); got != test.want {
			t.Errorf("formatCents(%d) = %q, want %q", test.cents, got, test.want)
		}
	}
}

func TestCalculateCashCountCents(t *testing.T) {
	tests := []struct {
		name   string
		counts map[string]int64
		want   int64
		valid  bool
	}{
		{
			name:   "notes and coins",
			counts: map[string]int64{"1000": 2, "500": 1, "0.25": 3},
			want:   250075,
			valid:  true,
		},
		{name: "empty drawer", counts: map[string]int64{}, want: 0, valid: true},
		{name: "unknown denomination", counts: map[string]int64{"2": 1}, valid: false},
		{name: "negative count", counts: map[string]int64{"100": -1}, valid: false},
		{name: "exceeds stored cash range", counts: map[string]int64{"1000": 10000000}, valid: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := calculateCashCountCents(test.counts)
			if test.valid {
				if err != nil || got != test.want {
					t.Fatalf("calculateCashCountCents() = %d, %v; want %d, nil", got, err, test.want)
				}
			} else if err == nil {
				t.Fatal("calculateCashCountCents() unexpectedly succeeded")
			}
		})
	}
}

func TestNormalizeEmployeeAcknowledgment(t *testing.T) {
	tests := []struct {
		name  string
		value string
		want  string
		valid bool
	}{
		{name: "trims initials", value: "  RM  ", want: "RM", valid: true},
		{name: "rejects blank", value: "  ", valid: false},
		{name: "rejects overlong acknowledgment", value: strings.Repeat("a", 101), valid: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, valid := normalizeEmployeeAcknowledgment(test.value)
			if got != test.want || valid != test.valid {
				t.Fatalf("normalizeEmployeeAcknowledgment() = %q, %t; want %q, %t", got, valid, test.want, test.valid)
			}
		})
	}
}

func TestCashDrawerAuditIsOwnerOnly(t *testing.T) {
	secret := []byte("cash-audit-test-secret")
	request := httptest.NewRequest(http.MethodPost, "/api/cash-audits", strings.NewReader(
		`{"location":"store","cash_counts":{}}`,
	))
	request.Header.Set("Authorization", signedStoreRequest(t, secret).Header.Get("Authorization"))
	response := httptest.NewRecorder()

	(&Server{secret: secret}).cashDrawerAudits(response, request)

	if response.Code != http.StatusForbidden {
		t.Fatalf("expected status 403, got %d: %s", response.Code, response.Body.String())
	}
}

func TestPayrollRejectsMissingEmployeeAcknowledgment(t *testing.T) {
	secret := []byte("payroll-ack-test-secret")
	request := httptest.NewRequest(http.MethodPost, "/api/payroll", strings.NewReader(
		`{"employee_id":1,"gross_amount":100,"location":"store"}`,
	))
	request.Header.Set("Authorization", signedOwnerRequest(t, secret).Header.Get("Authorization"))
	response := httptest.NewRecorder()

	(&Server{secret: secret}).payroll(response, request)

	if response.Code != http.StatusBadRequest {
		t.Fatalf("expected status 400, got %d: %s", response.Code, response.Body.String())
	}
}

func TestCalculatePayrollCents(t *testing.T) {
	tests := []struct {
		name                string
		gross               int64
		wageBalance         int64
		outstandingAdvances int64
		deduction           int64
		net                 int64
		remaining           int64
		valid               bool
	}{
		{name: "full payout after advance deduction", gross: 100000, wageBalance: 80000, outstandingAdvances: 20000, deduction: 20000, net: 80000, remaining: 0, valid: true},
		{name: "partial payout", gross: 30000, wageBalance: 80000, outstandingAdvances: 20000, deduction: 20000, net: 10000, remaining: 70000, valid: true},
		{name: "advance debt carries until earned", gross: 10000, wageBalance: -10000, outstandingAdvances: 20000, deduction: 10000, net: 0, remaining: -10000, valid: true},
		{name: "no advance", gross: 30000, wageBalance: 50000, outstandingAdvances: 0, deduction: 0, net: 30000, remaining: 20000, valid: true},
		{name: "payout exceeds available wages", gross: 10001, wageBalance: -10000, outstandingAdvances: 20000, valid: false},
		{name: "zero payout", gross: 0, wageBalance: 50000, valid: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			deduction, net, remaining, err := calculatePayrollCents(test.gross, test.wageBalance, test.outstandingAdvances)
			if test.valid {
				if err != nil {
					t.Fatalf("calculatePayrollCents() error = %v", err)
				}
				if deduction != test.deduction || net != test.net || remaining != test.remaining {
					t.Fatalf("calculatePayrollCents() = (%d, %d, %d), want (%d, %d, %d)", deduction, net, remaining, test.deduction, test.net, test.remaining)
				}
			} else if err == nil {
				t.Fatal("calculatePayrollCents() unexpectedly succeeded")
			}
		})
	}
}

func TestValidBottleReturnQuantity(t *testing.T) {
	tests := []struct {
		name            string
		requested       int
		sold            int
		alreadyReturned int
		valid           bool
	}{
		{name: "within receipt quantity", requested: 2, sold: 5, alreadyReturned: 1, valid: true},
		{name: "exhausted receipt quantity", requested: 1, sold: 5, alreadyReturned: 5, valid: false},
		{name: "exceeds remaining quantity", requested: 3, sold: 5, alreadyReturned: 3, valid: false},
		{name: "zero request", requested: 0, sold: 5, valid: false},
		{name: "negative prior returns", requested: 1, sold: 5, alreadyReturned: -1, valid: false},
		{name: "prior returns exceed sale", requested: 1, sold: 5, alreadyReturned: 6, valid: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := validBottleReturnQuantity(test.requested, test.sold, test.alreadyReturned); got != test.valid {
				t.Fatalf("validBottleReturnQuantity(%d, %d, %d) = %t, want %t",
					test.requested, test.sold, test.alreadyReturned, got, test.valid)
			}
		})
	}
}

func TestCalculateBottleRefundCents(t *testing.T) {
	got, err := calculateBottleRefundCents(250, 3)
	if err != nil {
		t.Fatalf("calculateBottleRefundCents() error = %v", err)
	}
	if got != 750 {
		t.Fatalf("calculateBottleRefundCents() = %d, want 750", got)
	}

	if _, err := calculateBottleRefundCents(0, 1); err == nil {
		t.Fatal("calculateBottleRefundCents() unexpectedly accepted a zero deposit")
	}
}

func TestParseReportFilters(t *testing.T) {
	now := time.Date(2025, time.March, 18, 12, 0, 0, 0, time.UTC)

	filters, err := parseReportFilters("2025-03-01", "2025-03-15", "store", now)
	if err != nil {
		t.Fatalf("parseReportFilters() error = %v", err)
	}
	if filters.StartDate == nil || filters.StartDate.Format("2006-01-02") != "2025-03-01" {
		t.Fatalf("unexpected start date: %v", filters.StartDate)
	}
	if filters.EndDate == nil || filters.EndDate.Format("2006-01-02") != "2025-03-15" {
		t.Fatalf("unexpected end date: %v", filters.EndDate)
	}
	if filters.Location != "store" {
		t.Fatalf("location = %q, want store", filters.Location)
	}

	defaults, err := parseReportFilters("", "", "", now)
	if err != nil {
		t.Fatalf("parseReportFilters() default error = %v", err)
	}
	if defaults.StartDate == nil || defaults.StartDate.Format("2006-01-02") != "2025-03-01" ||
		defaults.EndDate == nil || defaults.EndDate.Format("2006-01-02") != "2025-03-18" {
		t.Fatalf("unexpected default range: %+v", defaults)
	}

	for _, test := range []struct {
		name     string
		start    string
		end      string
		location string
	}{
		{name: "invalid start date", start: "2025-02-30", end: "2025-03-01", location: "all"},
		{name: "end before start", start: "2025-03-02", end: "2025-03-01", location: "all"},
		{name: "invalid location", start: "2025-03-01", end: "2025-03-18", location: "office"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseReportFilters(test.start, test.end, test.location, now); err == nil {
				t.Fatal("parseReportFilters() unexpectedly succeeded")
			}
		})
	}
}

func TestReportDateEncodesAsPostgresDate(t *testing.T) {
	date := time.Date(2025, time.March, 18, 0, 0, 0, 0, time.UTC)
	if _, err := pgtype.NewMap().Encode(pgtype.DateOID, pgtype.BinaryFormatCode, date, nil); err != nil {
		t.Fatalf("pgx could not encode report date: %v", err)
	}
}

func TestLegacyHTTPHandlerSetsPathValue(t *testing.T) {
	router := gin.New()
	var gotID string
	router.GET("/api/transfers/:id/release", legacyHTTPHandler(func(w http.ResponseWriter, r *http.Request) {
		gotID = r.PathValue("id")
		w.WriteHeader(http.StatusNoContent)
	}))
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/transfers/42/release", nil))

	if recorder.Code != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusNoContent)
	}
	if gotID != "42" {
		t.Fatalf("path value = %q, want 42", gotID)
	}
}

func TestDashboardReturnsDatabaseError(t *testing.T) {
	server := &Server{queries: dashboardQueryStub{err: errors.New("database unavailable")}}
	recorder := httptest.NewRecorder()
	server.dashboard(recorder, httptest.NewRequest(http.MethodGet, "/api/dashboard", nil))

	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusInternalServerError)
	}
}

func TestAdvanceRolePermissions(t *testing.T) {
	tests := []struct {
		role   string
		action string
		allow  bool
	}{
		{role: "store_cashier", action: "request", allow: true},
		{role: "warehouse_cashier", action: "disburse", allow: true},
		{role: "store_cashier", action: "approve", allow: false},
		{role: "warehouse_cashier", action: "reject", allow: false},
		{role: "owner", action: "approve", allow: true},
		{role: "owner", action: "unknown", allow: false},
	}

	for _, test := range tests {
		t.Run(test.role+"/"+test.action, func(t *testing.T) {
			if got := advanceRoleAllowed(test.role, test.action); got != test.allow {
				t.Fatalf("advanceRoleAllowed(%q, %q) = %t, want %t", test.role, test.action, got, test.allow)
			}
		})
	}
}
