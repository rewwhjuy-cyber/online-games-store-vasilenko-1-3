package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPaginationBounds(t *testing.T) {
	r := httptest.NewRequest("GET", "/api/games?page=-1&limit=1000", nil)
	p, l := pagination(r)
	if p != 1 || l != 100 {
		t.Fatalf("got %d %d", p, l)
	}
}
func TestMoneyFormatting(t *testing.T) {
	if money(12345) != "123.45" || money(0) != "0.00" {
		t.Fatal("money formatting incorrect")
	}
}
func TestRateLimitReturns429(t *testing.T) {
	s := &Server{hits: map[string][]time.Time{}}
	h := s.rateLimit(httpHandlerOK())
	for i := 0; i < 121; i++ {
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = "127.0.0.1:1"
		h.ServeHTTP(w, r)
		if i == 120 && w.Code != 429 {
			t.Fatalf("expected 429 got %d", w.Code)
		}
	}
}
func httpHandlerOK() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) })
}

func TestProtectedRouteRejectsMissingAndInvalidJWT(t *testing.T) {
	s := New(nil, "test-secret-with-at-least-32-bytes-long", time.Minute, time.Hour)
	h := s.Handler()
	for _, tc := range []struct {
		name  string
		token string
	}{
		{name: "missing"},
		{name: "invalid", token: "not-a-jwt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/me", nil)
			if tc.token != "" {
				req.Header.Set("Authorization", "Bearer "+tc.token)
			}
			resp := httptest.NewRecorder()
			h.ServeHTTP(resp, req)
			if resp.Code != http.StatusUnauthorized {
				t.Fatalf("expected 401, got %d", resp.Code)
			}
		})
	}
}

func TestDecodeRejectsRoleEscalationField(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{"name":"Buyer","email":"buyer@example.test","password":"password123","role":"ADMIN"}`))
	resp := httptest.NewRecorder()
	var input struct {
		Name     string `json:"name"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if decode(resp, req, &input) {
		t.Fatal("decoder accepted a role field not supported by public registration")
	}
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.Code)
	}
}

func TestOrderSortWhitelist(t *testing.T) {
	cases := []struct{ input, want string }{
		{"oldest", "o.created_at ASC"},
		{"total_asc", "o.total_cents ASC, o.created_at DESC"},
		{"total_desc", "o.total_cents DESC, o.created_at DESC"},
		{"status", "o.status ASC, o.created_at DESC"},
		{"created_at; DROP TABLE users", "o.created_at DESC"},
		{"", "o.created_at DESC"},
	}
	for _, tc := range cases {
		if got := safeOrderSort(tc.input); got != tc.want {
			t.Errorf("safeOrderSort(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestDecodeRejectsMultipleJSONValues(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{"name":"A"} {"name":"B"}`))
	resp := httptest.NewRecorder()
	var body struct {
		Name string `json:"name"`
	}
	if decode(resp, req, &body) {
		t.Fatal("decoder accepted multiple JSON values")
	}
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.Code)
	}
}

func TestDecodeRejectsUnknownFields(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api/auth/register", strings.NewReader(`{"name":"A","admin":true}`))
	resp := httptest.NewRecorder()
	var body struct {
		Name string `json:"name"`
	}
	if decode(resp, req, &body) {
		t.Fatal("decoder accepted unknown field")
	}
	if resp.Code != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.Code)
	}
}

func TestSecurityHeaders(t *testing.T) {
	s := &Server{hits: map[string][]time.Time{}}
	h := s.security(httpHandlerOK())
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	for key, want := range map[string]string{"X-Content-Type-Options": "nosniff", "X-Frame-Options": "DENY", "Cache-Control": "no-store"} {
		if got := w.Header().Get(key); got != want {
			t.Errorf("%s=%q want %q", key, got, want)
		}
	}
}
