package infrastructure

import (
	"context"
	"strings"

	"gorm.io/gorm"
)

// ResolveHistoryActor fills in actor integer ID, display name, and username from the users table
// so history_state columns (actor_id, actor_name, actor_username, user_id, user_name) are accurate.
func ResolveHistoryActor(
	ctx context.Context,
	db *gorm.DB,
	actorID *int,
	actorUUID string,
	actorName string,
	actorUsername string,
) (*int, string, string) {
	resolvedID := actorID
	resolvedName := strings.TrimSpace(actorName)
	resolvedUsername := strings.TrimSpace(actorUsername)
	trimmedUUID := strings.TrimSpace(actorUUID)

	if db != nil && (resolvedID == nil || *resolvedID <= 0 || resolvedName == "" || resolvedUsername == "") {
		var u struct {
			ID           uint64 `gorm:"column:id"`
			Name         string `gorm:"column:name"`
			NidnUsername string `gorm:"column:nidn_username"`
		}
		var found bool
		if trimmedUUID != "" {
			if err := db.WithContext(ctx).Table("users").
				Select("id, name, nidn_username").
				Where("uuid = ?", trimmedUUID).
				First(&u).Error; err == nil && u.ID > 0 {
				found = true
			}
		}
		if !found && resolvedUsername != "" {
			if err := db.WithContext(ctx).Table("users").
				Select("id, name, nidn_username").
				Where("nidn_username = ?", resolvedUsername).
				First(&u).Error; err == nil && u.ID > 0 {
				found = true
			}
		}
		if !found && resolvedID != nil && *resolvedID > 0 {
			if err := db.WithContext(ctx).Table("users").
				Select("id, name, nidn_username").
				Where("id = ?", *resolvedID).
				First(&u).Error; err == nil && u.ID > 0 {
				found = true
			}
		}
		if found {
			if resolvedID == nil || *resolvedID <= 0 {
				idInt := int(u.ID)
				resolvedID = &idInt
			}
			if resolvedName == "" {
				resolvedName = strings.TrimSpace(u.Name)
			}
			if resolvedUsername == "" {
				resolvedUsername = strings.TrimSpace(u.NidnUsername)
			}
		}
	}

	if resolvedName == "" {
		if resolvedUsername != "" {
			resolvedName = resolvedUsername
		} else {
			resolvedName = "System"
		}
	}
	if resolvedUsername == "" {
		resolvedUsername = resolvedName
	}

	return resolvedID, resolvedName, resolvedUsername
}
