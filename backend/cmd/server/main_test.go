package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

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
