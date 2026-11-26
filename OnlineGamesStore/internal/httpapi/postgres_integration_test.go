package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/vasilenko/online-games-store/internal/auth"
	"github.com/vasilenko/online-games-store/internal/db"
)

// Requires a dedicated PostgreSQL database whose database name contains "test".
// Example: TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/online_games_store_test
func TestConcurrentCheckoutCannotSellLastGameTwice(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; PostgreSQL integration test skipped")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	if err := admin.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	parsed, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(parsed.ConnConfig.Database), "test") {
		t.Fatalf("refusing to run destructive integration setup against database %q; database name must contain 'test'", parsed.ConnConfig.Database)
	}

	schema := fmt.Sprintf("ogs_test_%d", time.Now().UnixNano())
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
	}()

	poolCfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	poolCfg.MaxConns = 5
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+pgx.Identifier{schema}.Sanitize())
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, "../../migrations"); err != nil {
		t.Fatal(err)
	}

	var user1, user2, gameID int64
	if err := pool.QueryRow(ctx, `INSERT INTO users(name,email,password_hash,role) VALUES('Buyer 1','buyer1@test.local','unused','CUSTOMER') RETURNING id`).Scan(&user1); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO users(name,email,password_hash,role) VALUES('Buyer 2','buyer2@test.local','unused','CUSTOMER') RETURNING id`).Scan(&user2); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `INSERT INTO games(title,price_cents,stock) VALUES('Last Copy',1000,1) RETURNING id`).Scan(&gameID); err != nil {
		t.Fatal(err)
	}
	for _, uid := range []int64{user1, user2} {
		if _, err := pool.Exec(ctx, `INSERT INTO cart_items(user_id,game_id,quantity) VALUES($1,$2,1)`, uid, gameID); err != nil {
			t.Fatal(err)
		}
	}

	secret := "integration-test-secret-at-least-32-bytes"
	handler := New(pool, secret, time.Minute, time.Hour).Handler()
	users := []int64{user1, user2}
	codes := make([]int, 2)
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, uid := range users {
		wg.Add(1)
		go func(i int, uid int64) {
			defer wg.Done()
			token, err := auth.NewAccess(secret, time.Minute, uid, "CUSTOMER")
			if err != nil {
				t.Errorf("create token: %v", err)
				return
			}
			<-start
			req := httptest.NewRequest(http.MethodPost, "/api/orders", strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer "+token)
			resp := httptest.NewRecorder()
			handler.ServeHTTP(resp, req)
			codes[i] = resp.Code
		}(i, uid)
	}
	close(start)
	wg.Wait()

	created := 0
	for _, code := range codes {
		if code == http.StatusCreated {
			created++
		} else if code != http.StatusBadRequest && code != http.StatusConflict {
			t.Fatalf("unexpected checkout status: %d (both: %v)", code, codes)
		}
	}
	if created != 1 {
		t.Fatalf("expected exactly one successful checkout, got statuses %v", codes)
	}
	var stock int
	if err := pool.QueryRow(ctx, `SELECT stock FROM games WHERE id=$1`, gameID).Scan(&stock); err != nil {
		t.Fatal(err)
	}
	if stock != 0 {
		t.Fatalf("expected stock 0, got %d", stock)
	}
	var orders int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM orders`).Scan(&orders); err != nil {
		t.Fatal(err)
	}
	if orders != 1 {
		t.Fatalf("expected exactly one order, got %d", orders)
	}
}

func TestOrderOwnershipCancellationAndRefreshRotation(t *testing.T) {
	url := os.Getenv("TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TEST_DATABASE_URL is not set; PostgreSQL integration test skipped")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	adminPool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer adminPool.Close()
	if err := adminPool.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	parsed, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.ToLower(parsed.ConnConfig.Database), "test") {
		t.Fatalf("refusing destructive setup against database %q; name must contain 'test'", parsed.ConnConfig.Database)
	}
	schema := fmt.Sprintf("ogs_flow_%d", time.Now().UnixNano())
	if _, err := adminPool.Exec(ctx, "CREATE SCHEMA "+pgx.Identifier{schema}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_, _ = adminPool.Exec(context.Background(), "DROP SCHEMA "+pgx.Identifier{schema}.Sanitize()+" CASCADE")
	}()
	poolCfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		t.Fatal(err)
	}
	poolCfg.MaxConns = 5
	poolCfg.AfterConnect = func(ctx context.Context, conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, "SET search_path TO "+pgx.Identifier{schema}.Sanitize())
		return err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if err := db.Migrate(ctx, pool, "../../migrations"); err != nil {
		t.Fatal(err)
	}

	var buyerA, buyerB, manager, gameID int64
	for _, user := range []struct {
		name, email, role string
		dst               *int64
	}{
		{"Buyer A", "a-flow@test.local", "CUSTOMER", &buyerA},
		{"Buyer B", "b-flow@test.local", "CUSTOMER", &buyerB},
		{"Manager", "manager-flow@test.local", "MANAGER", &manager},
	} {
		if err := pool.QueryRow(ctx, `INSERT INTO users(name,email,password_hash,role) VALUES($1,$2,'unused',$3) RETURNING id`, user.name, user.email, user.role).Scan(user.dst); err != nil {
			t.Fatal(err)
		}
	}
	if err := pool.QueryRow(ctx, `INSERT INTO games(title,price_cents,stock) VALUES('Integration Game',500,2) RETURNING id`).Scan(&gameID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO cart_items(user_id,game_id,quantity) VALUES($1,$2,1)`, buyerA, gameID); err != nil {
		t.Fatal(err)
	}

	secret := "integration-test-secret-at-least-32-bytes"
	handler := New(pool, secret, time.Minute, time.Hour).Handler()
	makeRequest := func(method, path, token, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, req)
		return w
	}
	tokenFor := func(id int64, role string) string {
		tok, err := auth.NewAccess(secret, time.Minute, id, role)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	tokA, tokB, tokManager := tokenFor(buyerA, "CUSTOMER"), tokenFor(buyerB, "CUSTOMER"), tokenFor(manager, "MANAGER")
	created := makeRequest(http.MethodPost, "/api/orders", tokA, `{}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create order: status=%d body=%s", created.Code, created.Body.String())
	}
	var result struct {
		OrderID int64 `json:"order_id"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &result); err != nil || result.OrderID == 0 {
		t.Fatalf("invalid order response: %s (%v)", created.Body.String(), err)
	}
	path := fmt.Sprintf("/api/orders/%d", result.OrderID)
	if got := makeRequest(http.MethodGet, path, tokB, "").Code; got != http.StatusNotFound {
		t.Fatalf("IDOR status=%d want 404", got)
	}
	if got := makeRequest(http.MethodGet, path, tokA, "").Code; got != http.StatusOK {
		t.Fatalf("owner read status=%d want 200", got)
	}
	if got := makeRequest(http.MethodGet, "/api/admin/audit", tokA, "").Code; got != http.StatusForbidden {
		t.Fatalf("customer audit status=%d want 403", got)
	}
	if got := makeRequest(http.MethodGet, "/api/admin/audit", tokManager, "").Code; got != http.StatusForbidden {
		t.Fatalf("manager audit status=%d want 403", got)
	}

	statusPath := fmt.Sprintf("/api/orders/%d/status", result.OrderID)
	if got := makeRequest(http.MethodPatch, statusPath, tokManager, `{"status":"CANCELLED"}`).Code; got != http.StatusOK {
		t.Fatalf("cancel status=%d want 200", got)
	}
	var stock int
	if err := pool.QueryRow(ctx, `SELECT stock FROM games WHERE id=$1`, gameID).Scan(&stock); err != nil {
		t.Fatal(err)
	}
	if stock != 2 {
		t.Fatalf("stock after cancel=%d want 2", stock)
	}
	if got := makeRequest(http.MethodPatch, statusPath, tokManager, `{"status":"CANCELLED"}`).Code; got != http.StatusConflict {
		t.Fatalf("repeat cancel status=%d want 409", got)
	}
	if err := pool.QueryRow(ctx, `SELECT stock FROM games WHERE id=$1`, gameID).Scan(&stock); err != nil {
		t.Fatal(err)
	}
	if stock != 2 {
		t.Fatalf("stock after repeated cancel=%d want 2", stock)
	}

	raw, hash, err := auth.NewRefresh()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO refresh_tokens(user_id,token_hash,expires_at) VALUES($1,$2,now()+interval '1 hour')`, buyerA, hash); err != nil {
		t.Fatal(err)
	}
	refreshBody := fmt.Sprintf(`{"refresh_token":%q}`, raw)
	if got := makeRequest(http.MethodPost, "/api/auth/refresh", "", refreshBody).Code; got != http.StatusOK {
		t.Fatalf("refresh status=%d want 200", got)
	}
	if got := makeRequest(http.MethodPost, "/api/auth/refresh", "", refreshBody).Code; got != http.StatusUnauthorized {
		t.Fatalf("reused refresh status=%d want 401", got)
	}
}
