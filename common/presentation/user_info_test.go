package presentation

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestResolveExtraRoleUnit(t *testing.T) {
	dollyRoles := []ExtraRole{
		{Tahun: "2027", Role: "evaluator", IdFakultasUnit: 0, NamaFakultasUnit: "Seluruh Unit (Tingkat Universitas)"},
		{Tahun: "2027", Role: "user", IdFakultasUnit: 122, NamaFakultasUnit: "WAKIL REKTOR 4"},
	}

	if id, name := resolveExtraRoleUnit(dollyRoles, "user", "2027"); id != "122" || name != "WAKIL REKTOR 4" {
		t.Fatalf("dolly user/2027: got (%q, %q), want (122, WAKIL REKTOR 4)", id, name)
	}
	if id, _ := resolveExtraRoleUnit(dollyRoles, "user", "2026"); id != "122" {
		t.Fatalf("dolly user/2026 fallback: got %q, want 122", id)
	}
	if id, _ := resolveExtraRoleUnit(dollyRoles, "evaluator", "2027"); id != "" {
		t.Fatalf("dolly evaluator/2027: got %q, want empty", id)
	}

	multiUnitRoles := []ExtraRole{
		{Tahun: "2027", Role: "upml", IdFakultasUnit: 41, NamaFakultasUnit: "BPSI"},
		{Tahun: "2027", Role: "upms", IdFakultasUnit: 25, NamaFakultasUnit: "ILMU KOMPUTER"},
		{Tahun: "2027", Role: "user", IdFakultasUnit: 122, NamaFakultasUnit: "WAKIL REKTOR 4"},
	}
	if id, _ := resolveExtraRoleUnit(multiUnitRoles, "user", "2027"); id != "122" {
		t.Fatalf("multi-role user: got %q, want 122", id)
	}
	if id, _ := resolveExtraRoleUnit(multiUnitRoles, "upml", "2027"); id != "41" {
		t.Fatalf("multi-role upml: got %q, want 41", id)
	}
	if id, _ := resolveExtraRoleUnit(multiUnitRoles, "upms", "2027"); id != "25" {
		t.Fatalf("multi-role upms: got %q, want 25", id)
	}

	auditorAndUser := []ExtraRole{
		{Tahun: "2026", Role: "auditor1", IdFakultasUnit: 10, NamaFakultasUnit: "PRODI A"},
		{Tahun: "2027", Role: "user", IdFakultasUnit: 122, NamaFakultasUnit: "WAKIL REKTOR 4"},
	}
	if id, _ := resolveExtraRoleUnit(auditorAndUser, "user", "2026"); id != "122" {
		t.Fatalf("auditor+user as user: got %q, want 122", id)
	}

	legacyAuditee := []ExtraRole{
		{Tahun: "2026", Role: "auditee", IdFakultasUnit: 41, NamaFakultasUnit: "BPSI"},
	}
	if id, _ := resolveExtraRoleUnit(legacyAuditee, "user", "2026"); id != "41" {
		t.Fatalf("legacy auditee as user: got %q, want 41", id)
	}

	evaluatorOnly := []ExtraRole{
		{Tahun: "2027", Role: "evaluator", IdFakultasUnit: 0, NamaFakultasUnit: "Seluruh Unit (Tingkat Universitas)"},
		{Tahun: "2027", Role: "anggaran", IdFakultasUnit: 0, NamaFakultasUnit: "Seluruh Unit (Tingkat Universitas)"},
	}
	if id, _ := resolveExtraRoleUnit(evaluatorOnly, "user", "2027"); id != "" {
		t.Fatalf("evaluator-only as user: got %q, want empty", id)
	}
}

func TestRBACMiddlewareAndGetUserInfo_MultiRoleUser(t *testing.T) {
	runCase := func(t *testing.T, acc Account, headers map[string]string, query string, wantLevel, wantFU string) {
		t.Helper()
		whoamiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(acc)
		}))
		defer whoamiSrv.Close()

		app := fiber.New()
		roles := []string{"user", "admin", "auditee", "evaluator"}
		app.Get("/check", RBACMiddleware(roles, whoamiSrv.URL), func(c *fiber.Ctx) error {
			lvl, fu := GetUserInfo(c)
			return c.JSON(fiber.Map{"level": lvl, "fakultas_unit": fu})
		})

		req := httptest.NewRequest(http.MethodGet, "/check"+query, nil)
		req.Header.Set("Authorization", "Bearer dummy-token")
		for k, v := range headers {
			req.Header.Set(k, v)
		}

		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("app.Test failed: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("status=%d, want 200", resp.StatusCode)
		}

		var got map[string]string
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if got["level"] != wantLevel || got["fakultas_unit"] != wantFU {
			t.Fatalf("got level=%q fu=%q, want level=%q fu=%q", got["level"], got["fakultas_unit"], wantLevel, wantFU)
		}
	}

	dolly := Account{
		UUID:             "684c0dca-1c46-4db1-8048-c0a22e9b4e50",
		NidnUsername:     "Dolly Priatna",
		Level:            "user",
		Name:             "Dr. Dolly Priatna, M.Si.",
		FakultasUnit:     "122",
		NamaFakultasUnit: "WAKIL REKTOR 4",
		ExtraRole: []ExtraRole{
			{Tahun: "2027", Role: "evaluator", IdFakultasUnit: 0, NamaFakultasUnit: "Seluruh Unit (Tingkat Universitas)"},
			{Tahun: "2027", Role: "user", IdFakultasUnit: 122, NamaFakultasUnit: "WAKIL REKTOR 4"},
		},
	}

	t.Run("dolly as user resolves unit 122 not evaluator label", func(t *testing.T) {
		runCase(t, dolly, map[string]string{
			"X-Active-Role":   "user",
			"X-Position-Year": "2027",
		}, "", "user", "122")
	})

	t.Run("dolly as evaluator does not inherit user unit", func(t *testing.T) {
		runCase(t, dolly, map[string]string{
			"X-Active-Role":   "evaluator",
			"X-Position-Year": "2027",
		}, "", "evaluator", "")
	})

	unitless := Account{
		UUID:         "00000000-0000-0000-0000-000000000008",
		NidnUsername: "Herdiyana",
		Level:        "user",
		ExtraRole: []ExtraRole{
			{Tahun: "2027", Role: "evaluator", IdFakultasUnit: 0, NamaFakultasUnit: "Seluruh Unit (Tingkat Universitas)"},
		},
	}

	t.Run("unitless user cannot spoof unit via query param", func(t *testing.T) {
		runCase(t, unitless, map[string]string{
			"X-Active-Role": "user",
		}, "?filter_fakultas_unit=122", "user", "")
	})

	// Ensure form-data POST with Dolly resolves 122 as well
	t.Run("dolly POST form-data resolves unit 122", func(t *testing.T) {
		whoamiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(dolly)
		}))
		defer whoamiSrv.Close()

		app := fiber.New()
		app.Post("/swot", RBACMiddleware([]string{"user", "admin", "evaluator"}, whoamiSrv.URL), func(c *fiber.Ctx) error {
			lvl, fu := GetUserInfo(c)
			return c.JSON(fiber.Map{"level": lvl, "fakultas_unit": fu})
		})

		req := httptest.NewRequest(http.MethodPost, "/swot", strings.NewReader("tahun=2027&kategori=Kekuatan&faktor=test&fakultas_unit=122"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Authorization", "Bearer dummy-token")
		req.Header.Set("X-Active-Role", "user")
		req.Header.Set("X-Position-Year", "2027")

		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("app.Test failed: %v", err)
		}
		var got map[string]string
		_ = json.NewDecoder(resp.Body).Decode(&got)
		if got["level"] != "user" || got["fakultas_unit"] != "122" {
			t.Fatalf("got %+v, want level=user fakultas_unit=122", got)
		}
	})
}
