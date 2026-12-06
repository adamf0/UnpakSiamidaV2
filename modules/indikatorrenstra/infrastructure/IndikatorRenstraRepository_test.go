package infrastructure

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	domain "UnpakSiamida/modules/indikatorrenstra/domain"

	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

func TestIndikatorRenstraRepository_SaveAndGetIku_UuidWithNumericPrefix(t *testing.T) {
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

	repo := NewIndikatorRenstraRepository(tx)
	ctx := context.Background()

	const targetUUID = "586c4ba4-1620-49bd-bea4-3fca3eb4f7ad"
	var expected struct {
		ID uint64 `gorm:"column:id"`
	}
	if err := tx.Table("master_indikator_renstra").Select("id").Where("uuid = ?", targetUUID).First(&expected).Error; err != nil {
		t.Skipf("seed indikator %s not found: %v", targetUUID, err)
	}

	saved, err := repo.SaveIndikatorRenstraIku(ctx, targetUUID, []uint64{1})
	if err != nil {
		t.Fatalf("SaveIndikatorRenstraIku failed: %v", err)
	}
	if saved.IDIndikator != expected.ID {
		t.Fatalf("expected IDIndikator=%d for uuid=%s, got %d (numeric prefix coercion bug)", expected.ID, targetUUID, saved.IDIndikator)
	}

	got, err := repo.GetIndikatorRenstraIku(ctx, targetUUID)
	if err != nil {
		t.Fatalf("GetIndikatorRenstraIku failed: %v", err)
	}
	if got.IDIndikator != expected.ID || len(got.IkuIDs) != 1 || got.IkuIDs[0] != 1 {
		t.Fatalf("unexpected GetIndikatorRenstraIku result: id=%d iku_ids=%v", got.IDIndikator, got.IkuIDs)
	}

	page, limit := 1, 20
	rows, _, err := repo.GetAll(ctx, "Jumlah prototipe atau produk hasil penelitian kolaboratif", nil, &page, &limit)
	if err != nil {
		t.Fatalf("GetAll failed: %v", err)
	}
	found := false
	for _, row := range rows {
		if row.Uuid.String() == targetUUID {
			found = true
			if row.IkuList == nil || !strings.Contains(*row.IkuList, "1::") {
				t.Fatalf("expected populated IkuList containing '1::' for %s, got %v", targetUUID, row.IkuList)
			}
		}
	}
	if !found {
		t.Fatalf("target indikator %s not found in GetAll result", targetUUID)
	}
}

func TestIndikatorRenstraRepository_CrudTimestamps(t *testing.T) {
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

	var standarID uint
	if err := tx.Table("master_standar_renstra").Select("id").Order("id ASC").Limit(1).Scan(&standarID).Error; err != nil || standarID == 0 {
		t.Skipf("no master_standar_renstra seed found")
	}

	repo := NewIndikatorRenstraRepository(tx)
	ctx := context.Background()

	res := domain.NewIndikatorRenstra("Test Indikator Timestamp", &standarID, nil, "2027", "text", nil, nil, nil, true)
	if !res.IsSuccess {
		t.Fatalf("NewIndikatorRenstra failed: %v", res.Error)
	}
	if err := repo.Create(ctx, res.Value); err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	created, err := repo.GetByUuid(ctx, res.Value.UUID)
	if err != nil || created == nil {
		t.Fatalf("GetByUuid after create failed: %v", err)
	}
	if created.CreatedAt == nil || created.UpdatedAt == nil {
		t.Fatalf("expected non-nil CreatedAt and UpdatedAt after create, got created_at=%v updated_at=%v", created.CreatedAt, created.UpdatedAt)
	}
	origCreatedAt := *created.CreatedAt

	time.Sleep(1100 * time.Millisecond)
	upd := domain.UpdateIndikatorRenstra(created, created.UUID, "Test Indikator Timestamp Updated", &standarID, nil, "2027", "text", nil, nil, nil)
	if !upd.IsSuccess {
		t.Fatalf("UpdateIndikatorRenstra failed: %v", upd.Error)
	}
	if err := repo.Update(ctx, upd.Value); err != nil {
		t.Fatalf("Update failed: %v", err)
	}

	after, err := repo.GetDefaultByUuid(ctx, created.UUID)
	if err != nil || after == nil {
		t.Fatalf("GetDefaultByUuid after update failed: %v", err)
	}
	if after.CreatedAt == nil || after.UpdatedAt == nil {
		t.Fatalf("expected non-nil timestamps in GetDefaultByUuid, got %v / %v", after.CreatedAt, after.UpdatedAt)
	}
	if !after.CreatedAt.Equal(origCreatedAt) {
		t.Fatalf("expected CreatedAt preserved (%v), got %v", origCreatedAt, *after.CreatedAt)
	}
	if !after.UpdatedAt.After(origCreatedAt) {
		t.Fatalf("expected UpdatedAt (%v) > CreatedAt (%v)", *after.UpdatedAt, origCreatedAt)
	}
}
