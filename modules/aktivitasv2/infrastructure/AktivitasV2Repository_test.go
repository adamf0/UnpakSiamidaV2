package infrastructure

import (
	"context"
	"os"
	"testing"
	"time"

	commondomain "UnpakSiamida/common/domain"
	domain "UnpakSiamida/modules/aktivitasv2/domain"

	"github.com/google/uuid"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestAktivitasV2Repository_UpdateStatus_RequiresEvaluatorAndAnggaranBeforeUpmOrAdmin(t *testing.T) {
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
		t.Fatalf("failed to begin tx: %v", tx.Error)
	}
	defer tx.Rollback()

	repo := NewAktivitasV2Repository(tx)
	ctx := context.Background()

	var act domain.AktivitasV2
	if err := tx.Where("id = ?", 58).First(&act).Error; err != nil {
		t.Skipf("seed aktivitas 58 not found: %v", err)
	}

	// Ensure starting state: diajukan, evaluator menunggu, anggaran NULL, upml/upms/upmf/lpm menunggu
	if err := tx.Model(&act).Updates(map[string]interface{}{
		"status_verifikator": "diajukan",
		"status_evaluator":   "menunggu",
		"terima_anggaran_at": nil,
		"status_upml":        "menunggu",
		"status_upmf":        "menunggu",
		"status_upms":        "menunggu",
		"status_lpm":         "menunggu",
	}).Error; err != nil {
		t.Fatalf("reset seed failed: %v", err)
	}

	actUUID, err := uuid.Parse(act.UUID.String())
	if err != nil {
		t.Fatalf("invalid uuid: %v", err)
	}

	// 1. Before Evaluator approves: all of upml, upms, upmf, lpm, admin MUST fail with EvaluatorNotApproved
	for _, role := range []string{"upml", "upms", "upmf", "fakultas", "lpm", "admin"} {
		_, err := repo.UpdateStatus(ctx, domain.UpdateStatusRequest{
			UUID:   actUUID,
			Status: "disetujui",
			Role:   role,
		})
		if err == nil {
			t.Fatalf("expected error for role=%s before evaluator approval", role)
		}
		derr, ok := err.(commondomain.Error)
		if !ok || derr.Code != "AktivitasV2.EvaluatorNotApproved" {
			t.Fatalf("role=%s expected EvaluatorNotApproved, got %v", role, err)
		}
	}

	// 2. Evaluator approves, but Anggaran NOT yet approved: all must fail with AnggaranNotApproved
	if _, err := repo.UpdateStatus(ctx, domain.UpdateStatusRequest{
		UUID:   actUUID,
		Status: "disetujui",
		Role:   "evaluator",
	}); err != nil {
		t.Fatalf("evaluator approval should succeed: %v", err)
	}

	for _, role := range []string{"upml", "upms", "upmf", "fakultas", "lpm", "admin"} {
		_, err := repo.UpdateStatus(ctx, domain.UpdateStatusRequest{
			UUID:   actUUID,
			Status: "disetujui",
			Role:   role,
		})
		if err == nil {
			t.Fatalf("expected error for role=%s before anggaran approval", role)
		}
		derr, ok := err.(commondomain.Error)
		if !ok || derr.Code != "AktivitasV2.AnggaranNotApproved" {
			t.Fatalf("role=%s expected AnggaranNotApproved, got %v", role, err)
		}
	}

	// 3. Anggaran approves (terima_anggaran_at set):
	now := time.Now()
	if err := tx.Model(&act).Update("terima_anggaran_at", now).Error; err != nil {
		t.Fatalf("failed to set terima_anggaran_at: %v", err)
	}

	// Non-prodi unit (94 = fakultas): LPM/Admin still waits for UPML first
	if _, err := repo.UpdateStatus(ctx, domain.UpdateStatusRequest{
		UUID:   actUUID,
		Status: "disetujui",
		Role:   "admin",
	}); err == nil {
		t.Fatalf("expected admin/lpm to wait for UPML first")
	}

	// UPML now succeeds
	if _, err := repo.UpdateStatus(ctx, domain.UpdateStatusRequest{
		UUID:   actUUID,
		Status: "disetujui",
		Role:   "upml",
	}); err != nil {
		t.Fatalf("upml should succeed after evaluator + anggaran approval: %v", err)
	}

	// LPM / Admin now succeeds after UPML
	if _, err := repo.UpdateStatus(ctx, domain.UpdateStatusRequest{
		UUID:   actUUID,
		Status: "disetujui",
		Role:   "lpm",
	}); err != nil {
		t.Fatalf("lpm should succeed after upml approval: %v", err)
	}
}

func TestAktivitasV2Repository_UpdateCatatanEvaluator_PreservesStatus(t *testing.T) {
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
		t.Fatalf("failed to begin tx: %v", tx.Error)
	}
	defer tx.Rollback()

	repo := NewAktivitasV2Repository(tx)
	ctx := context.Background()

	var act domain.AktivitasV2
	if err := tx.Where("id = ?", 58).First(&act).Error; err != nil {
		t.Skipf("seed aktivitas 58 not found: %v", err)
	}

	if err := tx.Model(&act).Updates(map[string]interface{}{
		"status_verifikator": "ditolak",
		"status_evaluator":   "ditolak",
		"catatan_evaluator":  "Catatan lama",
		"status_upml":        "menunggu",
		"status_lpm":         "menunggu",
	}).Error; err != nil {
		t.Fatalf("setup rejected seed failed: %v", err)
	}

	actUUID, err := uuid.Parse(act.UUID.String())
	if err != nil {
		t.Fatalf("invalid uuid: %v", err)
	}

	if _, err := repo.UpdateCatatanEvaluator(ctx, actUUID, "   "); err == nil {
		t.Fatalf("expected error for empty note")
	}

	newNote := "Revisi: gabungkan dengan aktivitas ke 2."
	res, err := repo.UpdateCatatanEvaluator(ctx, actUUID, newNote)
	if err != nil {
		t.Fatalf("UpdateCatatanEvaluator failed: %v", err)
	}
	if res.CatatanPenolakan != newNote {
		t.Fatalf("unexpected note result: %q", res.CatatanPenolakan)
	}

	var refreshed domain.AktivitasV2
	if err := tx.Where("id = ?", act.ID).First(&refreshed).Error; err != nil {
		t.Fatalf("reload aktivitas failed: %v", err)
	}
	if refreshed.CatatanEvaluator != newNote {
		t.Fatalf("note not updated: eval=%q", refreshed.CatatanEvaluator)
	}
	if refreshed.StatusEvaluator != "ditolak" || refreshed.StatusVerifikator != "ditolak" || refreshed.StatusUpml != "menunggu" || refreshed.StatusLpm != "menunggu" {
		t.Fatalf("statuses unexpectedly changed: eval=%q verif=%q upml=%q lpm=%q",
			refreshed.StatusEvaluator, refreshed.StatusVerifikator, refreshed.StatusUpml, refreshed.StatusLpm)
	}

	if err := tx.Model(&act).Updates(map[string]interface{}{
		"status_verifikator": "diterima",
		"status_evaluator":   "disetujui",
	}).Error; err != nil {
		t.Fatalf("setup approved seed failed: %v", err)
	}
	if _, err := repo.UpdateCatatanEvaluator(ctx, actUUID, "Catatan baru"); err == nil {
		t.Fatalf("expected error when aktivitas is not rejected")
	}
}

func TestAktivitasV2Repository_UpdateStatus_RecordsHistoryStateWithActor(t *testing.T) {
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
		t.Fatalf("failed to begin tx: %v", tx.Error)
	}
	defer tx.Rollback()

	var act domain.AktivitasV2
	if err := tx.Where("id_matrik_proker = ?", 260).First(&act).Error; err != nil {
		if err2 := tx.Where("id_matrik_proker IS NOT NULL").First(&act).Error; err2 != nil {
			t.Skipf("no aktivitasv2 seed found: %v", err2)
		}
	}

	// Ensure aktivitas is in 'diajukan' / 'menunggu' state so evaluator can reject
	if err := tx.Model(&act).Updates(map[string]interface{}{
		"status_verifikator": "diajukan",
		"status_evaluator":   "menunggu",
	}).Error; err != nil {
		t.Fatalf("failed to reset aktivitas seed: %v", err)
	}

	// Pick any user with uuid + nidn_username != name
	var evalUser struct {
		ID           uint64 `gorm:"column:id"`
		UUID         string `gorm:"column:uuid"`
		NidnUsername string `gorm:"column:nidn_username"`
		Name         string `gorm:"column:name"`
	}
	if err := tx.Table("users").
		Select("id, uuid, nidn_username, name").
		Where("uuid IS NOT NULL AND uuid != '' AND nidn_username != '' AND name != '' AND nidn_username != name").
		First(&evalUser).Error; err != nil {
		t.Skipf("no user seed found: %v", err)
	}

	repo := NewAktivitasV2Repository(tx)
	ctx := context.Background()

	if _, err := repo.UpdateStatus(ctx, domain.UpdateStatusRequest{
		UUID:             act.UUID,
		EntityType:       "aktivitas",
		Role:             "evaluator",
		Status:           "ditolak",
		CatatanPenolakan: "Perbaiki target luaran",
		ActorUUID:        evalUser.UUID,
		UserName:         evalUser.Name,
		ActorUsername:    evalUser.NidnUsername,
	}); err != nil {
		t.Fatalf("UpdateStatus evaluator ditolak failed: %v", err)
	}

	var hs struct {
		IdMatrikProker *int   `gorm:"column:id_matrik_proker"`
		IdAktivitas    *int   `gorm:"column:id_aktivitas"`
		EntityType     string `gorm:"column:entity_type"`
		ToState        string `gorm:"column:to_state"`
		Role           string `gorm:"column:role"`
		ActorID        *int   `gorm:"column:actor_id"`
		ActorName      string `gorm:"column:actor_name"`
		ActorUsername  string `gorm:"column:actor_username"`
		UserID         *int   `gorm:"column:user_id"`
		UserName       string `gorm:"column:user_name"`
		Catatan        string `gorm:"column:catatan"`
	}
	if err := tx.Table("history_state").
		Where("entity_uuid = ? AND role = 'evaluator'", act.UUID.String()).
		Order("id DESC").
		First(&hs).Error; err != nil {
		t.Fatalf("expected history_state row for evaluator rejection: %v", err)
	}

	if hs.IdAktivitas == nil || uint(*hs.IdAktivitas) != act.ID {
		t.Fatalf("expected id_aktivitas=%d, got %v", act.ID, hs.IdAktivitas)
	}
	if hs.EntityType != "aktivitas" || hs.ToState != "ditolak evaluator" || hs.Role != "evaluator" {
		t.Fatalf("unexpected history_state metadata: %+v", hs)
	}
	if hs.ActorID == nil || uint64(*hs.ActorID) != evalUser.ID || hs.UserID == nil || uint64(*hs.UserID) != evalUser.ID {
		t.Fatalf("expected actor_id & user_id = %d, got actor_id=%v user_id=%v", evalUser.ID, hs.ActorID, hs.UserID)
	}
	if hs.ActorName != evalUser.Name || hs.UserName != evalUser.Name {
		t.Fatalf("expected actor_name & user_name = %q, got actor_name=%q user_name=%q", evalUser.Name, hs.ActorName, hs.UserName)
	}
	if hs.ActorUsername != evalUser.NidnUsername {
		t.Fatalf("expected actor_username = %q, got %q", evalUser.NidnUsername, hs.ActorUsername)
	}
}
