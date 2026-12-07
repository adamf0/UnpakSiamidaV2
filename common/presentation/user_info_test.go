package presentation

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v2"
)

func TestResolveExtraRoleUnit(t *testing.T) {
	dollyRoles := []ExtraRole{
		{Tahun: "2027", Role: "evaluator", IdFakultasUnit: 0, NamaFakultasUnit: "Seluruh Unit (Tingkat Universitas)"},
		{Tahun: "2027", Role: "user", IdFakultasUnit: 122, NamaFakultasUnit: "WAKIL REKTOR 4"},
	}

	// Dolly switching to user role must resolve to unit 122, never "Seluruh Unit (Tingkat Universitas)".
	if id, name := resolveExtraRoleUnit(dollyRoles, "user", "2027"); id != "122" || name != "WAKIL REKTOR 4" {
		t.Fatalf("expected (122, WAKIL REKTOR 4), got (%q, %q)", id, name)
	}

	// Evaluator role has no specific unit; must not inherit unit 122.
	if id, _ := resolveExtraRoleUnit(dollyRoles, "evaluator", "2027"); id != "" {
		t.Fatalf("expected empty unit for evaluator, got %q", id)
	}

	// Multi-role with upml + upms + user picks the unit matching the active role.
	multiRoles := []ExtraRole{
		{Tahun: "2027", Role: "upml", IdFakultasUnit: 41, NamaFakultasUnit: "BPSI"},
		{Tahun: "2027", Role: "upms", IdFakultasUnit: 25, NamaFakultasUnit: "PASCASARJANA"},
		{Tahun: "2027", Role: "user", IdFakultasUnit: 122, NamaFakultasUnit: "WAKIL REKTOR 4"},
	}
	if id, _ := resolveExtraRoleUnit(multiRoles, "user", "2027"); id != "122" {
		t.Fatalf("expected 122 for user, got %q", id)
	}
	if id, _ := resolveExtraRoleUnit(multiRoles, "upml", "2027"); id != "41" {
		t.Fatalf("expected 41 for upml, got %q", id)
	}
	if id, _ := resolveExtraRoleUnit(multiRoles, "upms", "2027"); id != "25" {
		t.Fatalf("expected 25 for upms, got %q", id)
	}

	// Multi-year preference picks matching year first, falls back otherwise.
	multiYear := []ExtraRole{
		{Tahun: "2026", Role: "user", IdFakultasUnit: 10, NamaFakultasUnit: "UNIT LAMA"},
		{Tahun: "2027", Role: "user", IdFakultasUnit: 122, NamaFakultasUnit: "WAKIL REKTOR 4"},
	}
	if id, _ := resolveExtraRoleUnit(multiYear, "user", "2027"); id != "122" {
		t.Fatalf("expected 122 for year 2027, got %q", id)
	}
	if id, _ := resolveExtraRoleUnit(multiYear, "user", "2026"); id != "10" {
		t.Fatalf("expected 10 for year 2026, got %q", id)
	}

	// Legacy auditee fallback when active role is user.
	auditeeRoles := []ExtraRole{
		{Tahun: "2026", Role: "auditee", IdFakultasUnit: 55, NamaFakultasUnit: "PRODI X"},
	}
	if id, _ := resolveExtraRoleUnit(auditeeRoles, "user", "2026"); id != "55" {
		t.Fatalf("expected 55 for legacy auditee, got %q", id)
	}
}

func TestRBACMiddlewareAndGetUserInfoMultiRole(t *testing.T) {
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

	unitlessEvaluator := Account{
		UUID:         "eval-only-uuid",
		NidnUsername: "Herdiyana",
		Level:        "user",
		ExtraRole: []ExtraRole{
			{Tahun: "2027", Role: "evaluator", IdFakultasUnit: 0, NamaFakultasUnit: "Seluruh Unit (Tingkat Universitas)"},
			{Tahun: "2027", Role: "anggaran", IdFakultasUnit: 0, NamaFakultasUnit: "Seluruh Unit (Tingkat Universitas)"},
		},
	}

	whoamiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Header.Get("Authorization") == "Bearer eval-only-token" {
			_ = json.NewEncoder(w).Encode(unitlessEvaluator)
			return
		}
		_ = json.NewEncoder(w).Encode(dolly)
	}))
	defer whoamiSrv.Close()

	app := fiber.New()
	roles := []string{"user", "admin", "auditee", "fakultas", "unit", "upml", "upmf", "upms", "evaluator", "anggaran", "keuangan"}
	app.All("/check", RBACMiddleware(roles, whoamiSrv.URL), func(c *fiber.Ctx) error {
		lvl, fu := GetUserInfo(c)
		return c.JSON(fiber.Map{"level": lvl, "fakultas_unit": fu})
	})

	cases := []struct {
		name      string
		token     string
		url       string
		role      string
		year      string
		wantLevel string
		wantFU    string
	}{
		{
			name:      "Dolly as user role keeps unit 122",
			token:     "dolly-token",
			url:       "/check?filter_fakultas_unit=4d683d63-c3b5-498d-9fc1-af85b549f7bb",
			role:      "user",
			year:      "2027",
			wantLevel: "user",
			wantFU:    "122",
		},
		{
			name:      "Dolly as evaluator clears unit instead of inheriting 122",
			token:     "dolly-token",
			url:       "/check",
			role:      "evaluator",
			year:      "2027",
			wantLevel: "evaluator",
			wantFU:    "",
		},
		{
			name:      "Unitless user cannot spoof unit via query param",
			token:     "eval-only-token",
			url:       "/check?filter_fakultas_unit=122",
			role:      "user",
			year:      "2027",
			wantLevel: "user",
			wantFU:    "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.url, nil)
			req.Header.Set("Authorization", "Bearer "+tc.token)
			req.Header.Set("X-Active-Role", tc.role)
			req.Header.Set("X-Position-Year", tc.year)

			resp, err := app.Test(req, -1)
			if err != nil {
				t.Fatalf("app.Test failed: %v", err)
			}
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("expected 200, got %d", resp.StatusCode)
			}
			var got struct {
				Level        string `json:"level"`
				FakultasUnit string `json:"fakultas_unit"`
			}
			if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
				t.Fatalf("decode failed: %v", err)
			}
			if got.Level != tc.wantLevel || got.FakultasUnit != tc.wantFU {
				t.Fatalf("got (level=%q, fu=%q), want (level=%q, fu=%q)", got.Level, got.FakultasUnit, tc.wantLevel, tc.wantFU)
			}
		})
	}

	// Exact multipart POST scenario (matching POST /swot and POST /risk_assessment)
	t.Run("Dolly multipart POST as user resolves unit 122", func(t *testing.T) {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		_ = w.WriteField("tahun", "2027")
		_ = w.WriteField("kategori", "Kekuatan")
		_ = w.WriteField("faktor", "punya Dolly Priatna")
		_ = w.WriteField("fakultas_unit", "122")
		_ = w.Close()

		req := httptest.NewRequest(http.MethodPost, "/check", &body)
		req.Header.Set("Content-Type", w.FormDataContentType())
		req.Header.Set("Authorization", "Bearer dolly-token")
		req.Header.Set("X-Active-Role", "user")
		req.Header.Set("X-Position-Year", "2027")

		resp, err := app.Test(req, -1)
		if err != nil {
			t.Fatalf("app.Test failed: %v", err)
		}
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("expected 200, got %d", resp.StatusCode)
		}
		var got struct {
			Level        string `json:"level"`
			FakultasUnit string `json:"fakultas_unit"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			t.Fatalf("decode failed: %v", err)
		}
		if got.Level != "user" || got.FakultasUnit != "122" {
			t.Fatalf("got (level=%q, fu=%q), want (user, 122)", got.Level, got.FakultasUnit)
		}
	})
}
