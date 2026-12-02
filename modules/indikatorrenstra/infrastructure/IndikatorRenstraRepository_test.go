package infrastructure

import (
	"context"
	"os"
	"strings"
	"testing"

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
