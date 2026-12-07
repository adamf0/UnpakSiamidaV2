package presentation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	commondomain "UnpakSiamida/common/domain"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v5"
)

func makeTestJWT(t *testing.T, sid string, exp time.Time) string {
	t.Helper()
	tok := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sid": sid,
		"exp": exp.Unix(),
	})
	signed, err := tok.SignedString(jwtSecret)
	if err != nil {
		t.Fatalf("failed to sign test JWT: %v", err)
	}
	return signed
}

func TestRBACMiddleware_UsesInProcessResolverWithoutHTTP(t *testing.T) {
	t.Cleanup(func() { RegisterWhoAmIResolver(nil) })

	called := 0
	RegisterWhoAmIResolver(func(ctx context.Context, sid string) (*Account, error) {
		called++
		if sid == "missing-sid" {
			return nil, commondomain.NotFoundError("Account.NotFound", "account not found")
		}
		return &Account{
			UUID:         sid,
			NidnUsername: "auditor_test",
			Level:        "auditor1",
			Name:         "Auditor Test",
			FakultasUnit: "94",
		}, nil
	})

	app := fiber.New()
	app.Get("/protected", JWTMiddleware(), RBACMiddleware([]string{"auditor1"}, "http://127.0.0.1:1/must-not-be-called"), func(c *fiber.Ctx) error {
		return c.JSON(fiber.Map{
			"level":         c.Locals("level"),
			"fakultas_unit": c.Locals("fakultas_unit"),
		})
	})

	// 1. Authorized role passes via in-process resolver (never dials unreachable URL)
	token := makeTestJWT(t, "11111111-1111-4111-8111-111111111111", time.Now().Add(time.Hour))
	req := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
	if called != 1 {
		t.Fatalf("expected resolver called once, got %d", called)
	}

	// 2. Domain error from resolver maps via HandleError (404)
	missingToken := makeTestJWT(t, "missing-sid", time.Now().Add(time.Hour))
	req2 := httptest.NewRequest(http.MethodGet, "/protected", nil)
	req2.Header.Set("Authorization", "Bearer "+missingToken)
	resp2, err := app.Test(req2)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if resp2.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", resp2.StatusCode)
	}
}

func TestRBACMiddleware_FallbackParsesJWTWithoutJWTMiddleware(t *testing.T) {
	t.Cleanup(func() { RegisterWhoAmIResolver(nil) })

	var gotSID string
	RegisterWhoAmIResolver(func(ctx context.Context, sid string) (*Account, error) {
		gotSID = sid
		return &Account{UUID: sid, Level: "admin"}, nil
	})

	app := fiber.New()
	app.Get("/direct", RBACMiddleware([]string{"admin"}, "http://127.0.0.1:1/unreachable"), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})

	// Expired token must be rejected
	expired := makeTestJWT(t, "22222222-2222-4222-8222-222222222222", time.Now().Add(-time.Minute))
	reqExp := httptest.NewRequest(http.MethodGet, "/direct", nil)
	reqExp.Header.Set("Authorization", "Bearer "+expired)
	respExp, err := app.Test(reqExp)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if respExp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for expired token, got %d", respExp.StatusCode)
	}

	// Valid token extracts sid and resolves locally
	valid := makeTestJWT(t, "22222222-2222-4222-8222-222222222222", time.Now().Add(time.Hour))
	reqOk := httptest.NewRequest(http.MethodGet, "/direct", nil)
	reqOk.Header.Set("Authorization", "Bearer "+valid)
	respOk, err := app.Test(reqOk)
	if err != nil {
		t.Fatalf("app.Test failed: %v", err)
	}
	if respOk.StatusCode != http.StatusOK || gotSID != "22222222-2222-4222-8222-222222222222" {
		t.Fatalf("expected 200 with sid extracted, got status=%d sid=%q", respOk.StatusCode, gotSID)
	}
}

func TestRBACMiddleware_RemoteHTTPFallbackAndEnvOverride(t *testing.T) {
	t.Cleanup(func() { RegisterWhoAmIResolver(nil) })

	httpHits := 0
	remoteSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpHits++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Account{
			UUID:  "33333333-3333-4333-8333-333333333333",
			Level: "admin",
		})
	}))
	defer remoteSrv.Close()

	token := makeTestJWT(t, "33333333-3333-4333-8333-333333333333", time.Now().Add(time.Hour))

	// Case A: local resolver not registered -> falls back to HTTP whoamiURL
	RegisterWhoAmIResolver(nil)
	appA := fiber.New()
	appA.Get("/remote", JWTMiddleware(), RBACMiddleware([]string{"admin"}, remoteSrv.URL), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})
	reqA := httptest.NewRequest(http.MethodGet, "/remote", nil)
	reqA.Header.Set("Authorization", "Bearer "+token)
	respA, err := appA.Test(reqA)
	if err != nil || respA.StatusCode != http.StatusOK || httpHits != 1 {
		t.Fatalf("expected HTTP fallback 200 with 1 hit, got err=%v status=%d hits=%d", err, respA.StatusCode, httpHits)
	}

	// Case B: local resolver registered, but WHOAMI_REMOTE_URL overrides to remote HTTP
	localCalled := false
	RegisterWhoAmIResolver(func(ctx context.Context, sid string) (*Account, error) {
		localCalled = true
		return &Account{UUID: sid, Level: "admin"}, nil
	})
	t.Setenv("WHOAMI_REMOTE_URL", remoteSrv.URL)

	appB := fiber.New()
	appB.Get("/override", JWTMiddleware(), RBACMiddleware([]string{"admin"}, "http://127.0.0.1:1/ignored"), func(c *fiber.Ctx) error {
		return c.SendStatus(http.StatusOK)
	})
	reqB := httptest.NewRequest(http.MethodGet, "/override", nil)
	reqB.Header.Set("Authorization", "Bearer "+token)
	respB, err := appB.Test(reqB)
	if err != nil || respB.StatusCode != http.StatusOK || localCalled || httpHits != 2 {
		t.Fatalf("expected WHOAMI_REMOTE_URL override to hit remote HTTP, got err=%v status=%d localCalled=%v hits=%d", err, respB.StatusCode, localCalled, httpHits)
	}
}
