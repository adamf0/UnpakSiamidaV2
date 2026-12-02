package infrastructure

import (
	"context"
	"os"
	"strings"
	"testing"

	commonDomain "UnpakSiamida/common/domain"
	domain "UnpakSiamida/modules/prokerv3/domain"
	"github.com/google/uuid"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func strPtrTest(s string) *string { return &s }

func TestProkerV3Repository_GetAll_StrictUnitScopeForUserRole(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		dsn = "root:@tcp(127.0.0.1:3307)/unpak_sijamu_server2?charset=utf8mb4&parseTime=true&loc=Local"
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Skipf("skipping mysql repository test: %v", err)
	}

	repo := NewProkerV3Repository(db)
	ctx := context.Background()
	page, limit := 1, 100

	// Role "user" pada fakultas_unit 94 (EKONOMI DAN BISNIS) tidak boleh ekspansi ke prodi (2, 3, 4)
	for _, tc := range []struct {
		name  string
		field string
		val   string
	}{
		{name: "by_id", field: "id_fakultas_unit", val: "94"},
		{name: "by_uuid", field: "fakultasunituuid", val: "77cacbde-e845-4fa3-865c-3af718fd8ff2"},
	} {
		t.Run("user_"+tc.name, func(t *testing.T) {
			rows, total, err := repo.GetAll(ctx, "", []commonDomain.SearchFilter{
				{Field: "tahun", Operator: "eq", Value: strPtrTest("2027")},
				{Field: tc.field, Operator: "eq", Value: strPtrTest(tc.val)},
				{Field: "active_role", Operator: "eq", Value: strPtrTest("user")},
			}, &page, &limit)
			if err != nil {
				t.Fatalf("GetAll failed: %v", err)
			}
			if total == 0 || len(rows) == 0 {
				t.Fatalf("expected rows for unit 94, got total=%d len=%d", total, len(rows))
			}

			seenMataProgram := make(map[int]int)
			for _, r := range rows {
				if r.IdFakultasUnit == nil || *r.IdFakultasUnit != 94 {
					t.Fatalf("expected only IdFakultasUnit=94 for role user, got %v (%s)", r.IdFakultasUnit, r.NamaFakultasUnit)
				}
				if r.IdMataProgram != nil {
					seenMataProgram[*r.IdMataProgram]++
					if seenMataProgram[*r.IdMataProgram] > 1 {
						t.Fatalf("expected 1 row per mata_program for unit 94, got %d for id_mata_program=%d", seenMataProgram[*r.IdMataProgram], *r.IdMataProgram)
					}
				}
			}
		})
	}

	// Role "upmf" pada fakultas_unit 94 tetap mencakup fakultas 94 + prodi bawahannya
	t.Run("upmf_expands_faculty", func(t *testing.T) {
		rows, total, err := repo.GetAll(ctx, "", []commonDomain.SearchFilter{
			{Field: "tahun", Operator: "eq", Value: strPtrTest("2027")},
			{Field: "id_fakultas_unit", Operator: "eq", Value: strPtrTest("94")},
			{Field: "active_role", Operator: "eq", Value: strPtrTest("upmf")},
		}, &page, &limit)
		if err != nil {
			t.Fatalf("GetAll upmf failed: %v", err)
		}
		if total <= 9 {
			t.Fatalf("expected upmf to include child prodis (>9 rows), got total=%d len=%d", total, len(rows))
		}
		hasChildProdi := false
		for _, r := range rows {
			if r.IdFakultasUnit != nil && *r.IdFakultasUnit != 94 {
				hasChildProdi = true
				break
			}
		}
		if !hasChildProdi {
			t.Fatalf("expected upmf to include child prodi units under fakultas 94")
		}
	})

	// Virtual proker (mata_programv2 UUID) dengan active_unit=94 harus resolve ke unit 94
	// dan UpdateStatus("diajukan") tanpa aktivitas harus return ProkerV3.AktivitasKosong (400), bukan FORBIDDEN/500
	t.Run("virtual_proker_resolves_active_unit_and_rejects_empty_aktivitas", func(t *testing.T) {
		tx := db.Begin()
		if tx.Error != nil {
			t.Fatalf("failed to begin tx: %v", tx.Error)
		}
		defer tx.Rollback()

		txRepo := NewProkerV3Repository(tx)

		var virtualUUIDStr string
		err := tx.Raw(`
			SELECT prog.uuid
			FROM mata_programv2 prog
			JOIN mata_programv2_template_renstra mtr ON mtr.id_mata_programv2 = prog.id
			JOIN template_renstra tr ON tr.id = mtr.id_template_renstra
			WHERE prog.deleted_at IS NULL
			  AND tr.fakultas_unit = 94
			  AND NOT EXISTS (
				SELECT 1 FROM matrix_proker mp
				WHERE mp.id_mata_program = prog.id
				  AND mp.id_fakultas_unit = 94
				  AND mp.deleted_at IS NULL
			  )
			ORDER BY prog.id ASC
			LIMIT 1
		`).Scan(&virtualUUIDStr).Error
		if err != nil || virtualUUIDStr == "" {
			t.Skip("no virtual mata_programv2 without matrix_proker for unit 94")
		}

		mpUUID := uuid.MustParse(virtualUUIDStr)
		ctxUnit94 := context.WithValue(ctx, "active_unit", "94")

		item, err := txRepo.GetDefaultByUuid(ctxUnit94, mpUUID)
		if err != nil {
			t.Fatalf("GetDefaultByUuid failed: %v", err)
		}
		if item == nil || item.IdFakultasUnit == nil || *item.IdFakultasUnit != 94 {
			t.Fatalf("expected IdFakultasUnit=94 with active_unit=94, got %+v", item)
		}

		_, err = txRepo.UpdateStatus(ctxUnit94, domain.UpdateStatusRequest{
			UUID:   mpUUID.String(),
			Status: "diajukan",
			Level:  "user",
			UserFU: "94",
		})
		if err == nil {
			t.Fatalf("expected AktivitasKosong error when submitting virtual proker with 0 aktivitas")
		}
		derr, ok := err.(commonDomain.Error)
		if !ok || derr.Code != "ProkerV3.AktivitasKosong" {
			t.Fatalf("expected ProkerV3.AktivitasKosong, got %v", err)
		}
	})
}

func TestProkerV3Repository_GetUnitPaguSummary_StrictByIdFakultasUnit(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		dsn = "root:@tcp(127.0.0.1:3307)/unpak_sijamu_server2?charset=utf8mb4&parseTime=true&loc=Local"
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Skipf("skipping mysql repository test: %v", err)
	}

	repo := NewProkerV3Repository(db)
	ctx := context.Background()

	// ILMU KOMPUTER S1 (id=25) tidak boleh tercampur dengan ILMU KOMPUTER S2 (id=126)
	var expected25 float64
	if err := db.Raw(`
		SELECT COALESCE(SUM(COALESCE(ar.total, ar.qty_satuan * ar.qty_paket * ar.sbu, 0)), 0)
		FROM aktivitasv2_rab ar
		WHERE ar.id_aktivitasv2 IN (
			SELECT a.id FROM aktivitasv2 a
			WHERE a.id_fakultas_unit = 25 AND COALESCE(a.beban_yayasan, 0) = 0 AND COALESCE(a.is_batal, 0) = 0
		)
	`).Scan(&expected25).Error; err != nil {
		t.Fatalf("expected sum query failed: %v", err)
	}

	res25, err := repo.GetUnitPaguSummary(ctx, "2027", "25", "")
	if err != nil {
		t.Fatalf("GetUnitPaguSummary(25) failed: %v", err)
	}
	if res25.IdFakultasUnit != 25 || res25.TotalAnggaran != expected25 || res25.TotalRealisasi != expected25 {
		t.Fatalf("unit 25 mismatch: expected anggaran/realisasi=%.0f, got %+v", expected25, res25)
	}
	if res25.HasPagu && res25.Pagu >= res25.TotalAnggaran && res25.IsMelebihiPagu {
		t.Fatalf("unit 25 should not exceed pagu: %+v", res25)
	}

	// ILMU KOMPUTER S2 (id=126) tidak boleh ikut menarik pagu ataupun anggaran milik S1 (id=25)
	var expected126 float64
	if err := db.Raw(`
		SELECT COALESCE(SUM(COALESCE(ar.total, ar.qty_satuan * ar.qty_paket * ar.sbu, 0)), 0)
		FROM aktivitasv2_rab ar
		WHERE ar.id_aktivitasv2 IN (
			SELECT a.id FROM aktivitasv2 a
			WHERE a.id_fakultas_unit = 126 AND COALESCE(a.beban_yayasan, 0) = 0 AND COALESCE(a.is_batal, 0) = 0
		)
	`).Scan(&expected126).Error; err != nil {
		t.Fatalf("expected sum 126 query failed: %v", err)
	}

	res126, err := repo.GetUnitPaguSummary(ctx, "2027", "126", "")
	if err != nil {
		t.Fatalf("GetUnitPaguSummary(126) failed: %v", err)
	}
	if res126.IdFakultasUnit != 126 || res126.TotalAnggaran != expected126 {
		t.Fatalf("unit 126 mismatch: expected anggaran=%.0f, got %+v", expected126, res126)
	}
	if res126.HasPagu && res126.Pagu == res25.Pagu && res25.HasPagu {
		t.Fatalf("unit 126 should not inherit unit 25 pagu: %+v", res126)
	}

	// Cek realisasi override pada transaksi rollback
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin tx failed: %v", tx.Error)
	}
	defer tx.Rollback()

	var sampleAkt struct {
		ID  uint
		Sum float64
	}
	if err := tx.Raw(`
		SELECT a.id, COALESCE(SUM(COALESCE(ar.total, ar.qty_satuan * ar.qty_paket * ar.sbu, 0)), 0) AS sum
		FROM aktivitasv2 a
		JOIN aktivitasv2_rab ar ON ar.id_aktivitasv2 = a.id
		WHERE a.id_fakultas_unit = 25 AND COALESCE(a.beban_yayasan, 0) = 0 AND COALESCE(a.is_batal, 0) = 0
		GROUP BY a.id
		LIMIT 1
	`).Scan(&sampleAkt).Error; err == nil && sampleAkt.ID > 0 {
		newReal := sampleAkt.Sum - 100000
		if err := tx.Exec("UPDATE aktivitasv2 SET realisasi = ? WHERE id = ?", newReal, sampleAkt.ID).Error; err != nil {
			t.Fatalf("update realisasi failed: %v", err)
		}
		txRepo := NewProkerV3Repository(tx)
		resReal, err := txRepo.GetUnitPaguSummary(ctx, "2027", "25", "")
		if err != nil {
			t.Fatalf("GetUnitPaguSummary with realisasi failed: %v", err)
		}
		if !resReal.HasRealisasi || !resReal.HasRealDiff || resReal.TotalRealisasi != expected25-100000 {
			t.Fatalf("realisasi adjustment mismatch: expected %.0f, got %+v", expected25-100000, resReal)
		}
	}
}

func TestProkerV3Repository_GetDashboardProkerMonitoring_RealIkuAndUnitMetadata(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		dsn = "root:@tcp(127.0.0.1:3307)/unpak_sijamu_server2?charset=utf8mb4&parseTime=true&loc=Local"
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Skipf("skipping mysql repository test: %v", err)
	}

	repo := NewProkerV3Repository(db)
	ctx := context.Background()

	res, err := repo.GetDashboardProkerMonitoring(ctx, domain.DashboardMonitoringFilter{
		Level: "admin",
		Tahun: "2027",
	})
	if err != nil {
		t.Fatalf("GetDashboardProkerMonitoring failed: %v", err)
	}
	if len(res.Data) == 0 {
		t.Fatalf("expected non-empty monitoring data for 2027")
	}

	var iriCount int64
	_ = db.Table("indikator_renstra_iku").Count(&iriCount).Error

	foundIlkom := false
	var ilkomAnggaran float64
	for _, p := range res.Data {
		if p.IdIndikator == nil || *p.IdIndikator == 0 {
			t.Fatalf("expected IdIndikator populated on proker id=%d", p.ID)
		}
		if iriCount == 0 && len(p.IkuIds) != 0 {
			t.Fatalf("expected empty IkuIds when indikator_renstra_iku is empty, got %v on proker id=%d", p.IkuIds, p.ID)
		}
		if p.IdFakultasUnit != nil && *p.IdFakultasUnit == 25 {
			foundIlkom = true
			ilkomAnggaran += p.TotalAnggaran
			if p.TypeFakultasUnit != "prodi" || p.KodeFakultas != "06" {
				t.Fatalf("expected ILMU KOMPUTER (25) to have type=prodi kode_fakultas=06, got type=%s kode=%s", p.TypeFakultasUnit, p.KodeFakultas)
			}
		}
	}
	if !foundIlkom {
		t.Fatalf("expected ILMU KOMPUTER (id_fakultas_unit=25) in 2027 monitoring data")
	}
	if ilkomAnggaran != 610645000 {
		t.Fatalf("expected ILMU KOMPUTER total anggaran 610645000, got %.0f", ilkomAnggaran)
	}
}

func TestProkerV3Repository_GetDashboardProkerMonitoring_AktivitasFakultasUnit(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		dsn = "root:@tcp(127.0.0.1:3307)/unpak_sijamu_server2?charset=utf8mb4&parseTime=true&loc=Local"
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Skipf("skipping mysql repository test: %v", err)
	}

	repo := NewProkerV3Repository(db)
	ctx := context.Background()

	res, err := repo.GetDashboardProkerMonitoring(ctx, domain.DashboardMonitoringFilter{
		Level: "admin",
		Tahun: "2027",
	})
	if err != nil {
		t.Fatalf("GetDashboardProkerMonitoring failed: %v", err)
	}

	checked := 0
	for _, p := range res.Data {
		for _, a := range p.Aktivitas {
			if a.IdFakultasUnit == nil || *a.IdFakultasUnit == 0 {
				t.Fatalf("expected aktivitas id=%d to have IdFakultasUnit", a.ID)
			}
			if a.NamaFakultasUnit == "" {
				t.Fatalf("expected aktivitas id=%d to have NamaFakultasUnit", a.ID)
			}
			checked++
		}
	}
	if checked == 0 {
		t.Fatalf("expected at least 1 aktivitas in 2027 monitoring data")
	}

	sankeyRes, err := repo.GetSankeyData(ctx, "2027")
	if err != nil {
		t.Fatalf("GetSankeyData failed: %v", err)
	}
	sankeyChecked := 0
	for _, p := range sankeyRes.Monitoring {
		acts, _ := p["aktivitas"].([]map[string]interface{})
		for _, a := range acts {
			if nama, _ := a["nama_fakultas_unit"].(string); nama == "" {
				t.Fatalf("expected sankey aktivitas id=%v to have nama_fakultas_unit", a["id"])
			}
			sankeyChecked++
		}
	}
	if sankeyChecked == 0 {
		t.Fatalf("expected at least 1 aktivitas in 2027 sankey data")
	}
}

func TestProkerV3Repository_GetCoa_OnlyPrefix5KodeUnit0(t *testing.T) {
	dsn := os.Getenv("TEST_SIAKUN_DSN")
	if dsn == "" {
		dsn = "root:@tcp(127.0.0.1:3307)/yps_siakun?charset=utf8mb4&parseTime=true&loc=Local"
	}
	dbSiakun, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Skipf("skipping mysql siakun test: %v", err)
	}

	repo := NewProkerV3Repository(dbSiakun, nil, dbSiakun)
	ctx := context.Background()

	items, err := repo.GetCoa(ctx, "")
	if err != nil {
		t.Fatalf("GetCoa failed: %v", err)
	}
	if len(items) == 0 {
		t.Fatalf("expected non-empty COA items with prefix 5 and kode_unit=0")
	}
	for _, it := range items {
		no := strings.TrimSpace(it.NoAkun)
		if len(no) < 6 || !strings.HasPrefix(no, "5") {
			t.Fatalf("unexpected COA no_akun=%q (%s): must be >=6 chars and start with 5", it.NoAkun, it.NamaAkun)
		}
	}

	kasItems, err := repo.GetCoa(ctx, "kas kecil")
	if err != nil {
		t.Fatalf("GetCoa search kas kecil failed: %v", err)
	}
	if len(kasItems) != 0 {
		t.Fatalf("expected 0 results for 'kas kecil' (110101), got %d: %+v", len(kasItems), kasItems[:1])
	}

	honorItems, err := repo.GetCoa(ctx, "honor")
	if err != nil {
		t.Fatalf("GetCoa search honor failed: %v", err)
	}
	if len(honorItems) == 0 {
		t.Fatalf("expected matching 5xxx honorarium COA items")
	}
}

func TestProkerV3Repository_PopulateAktivitasPICs_UniqueFromAktivitas(t *testing.T) {
	dsn := os.Getenv("TEST_MYSQL_DSN")
	if dsn == "" {
		dsn = "root:@tcp(127.0.0.1:3307)/unpak_sijamu_server2?charset=utf8mb4&parseTime=true&loc=Local"
	}
	db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Skipf("skipping mysql repository test: %v", err)
	}

	tx := db.Begin()
	if tx.Error != nil {
		t.Fatalf("begin tx failed: %v", tx.Error)
	}
	defer tx.Rollback()

	var mp struct {
		ID uint `gorm:"column:id"`
	}
	if err := tx.Table("matrix_proker").Select("id").Where("deleted_at IS NULL").Order("id ASC").First(&mp).Error; err != nil {
		t.Skipf("no matrix_proker seed found: %v", err)
	}

	// Set legacy matrix_proker.pic to verify it is ignored
	_ = tx.Exec("UPDATE matrix_proker SET pic = 'LEGACY_PROKER_PIC' WHERE id = ?", mp.ID).Error
	_ = tx.Exec("DELETE FROM aktivitasv2 WHERE id_matrik_proker = ?", mp.ID).Error

	// Insert duplicate PICs (different casing/whitespace) + 1 cancelled aktivitas
	for _, row := range []struct {
		pic     string
		isBatal int
	}{
		{"Dr. Budi Santoso", 0},
		{"  dr. budi santoso  ", 0},
		{"Prof. Siti Aminah", 0},
		{"PIC Batal", 1},
	} {
		if err := tx.Exec(
			"INSERT INTO aktivitasv2 (uuid, id_matrik_proker, aktivitas, pic, capaian, masalah, pemecahan_masalah, is_batal) VALUES (?, ?, 'Test Act', ?, '', '', '', ?)",
			uuid.NewString(), mp.ID, row.pic, row.isBatal,
		).Error; err != nil {
			t.Fatalf("insert test aktivitasv2 failed: %v", err)
		}
	}

	repo := NewProkerV3Repository(tx).(*ProkerV3Repository)
	list := []domain.ProkerV3Default{{ID: mp.ID, PIC: "LEGACY_PROKER_PIC"}}
	repo.populateAktivitasPICs(context.Background(), list)

	got := list[0].PICList
	if len(got) != 2 || got[0] != "Dr. Budi Santoso" || got[1] != "Prof. Siti Aminah" {
		t.Fatalf("expected unique PICList [Dr. Budi Santoso, Prof. Siti Aminah], got %+v", got)
	}
	if list[0].PIC != "Dr. Budi Santoso, Prof. Siti Aminah" {
		t.Fatalf("unexpected joined PIC string: %q", list[0].PIC)
	}
}
