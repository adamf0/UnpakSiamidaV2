package domain

import (
	"strings"
	"time"

	common "UnpakSiamida/common/domain"
	event "UnpakSiamida/modules/indikatorrenstra/event"

	"github.com/google/uuid"
)

type IndikatorRenstra struct {
	common.Entity

	ID             uint      `gorm:"primaryKey;autoIncrement"`
	UUID           uuid.UUID `gorm:"type:char(36);uniqueIndex"`
	StandarRenstra *uint     `gorm:"column:id_master_standar;"`
	Indikator      string    `gorm:"type:longtext;not null"`
	Parent         *uint     `gorm:""`
	Tahun          string    `gorm:"size:255;not null"`
	TipeTarget     string    `gorm:"size:255;not null"`
	Operator       *string    `gorm:""`
	TargetUnpak    *string    `gorm:"-"`
	TargetUnit     *string    `gorm:"-"`
	CreatedAt      *time.Time `gorm:"column:created_at;autoCreateTime"`
	UpdatedAt      *time.Time `gorm:"column:updated_at;autoUpdateTime"`
}

func (IndikatorRenstra) TableName() string {
	return "master_indikator_renstra"
}

func NewIndikatorRenstra(
	indikator string,
	standar *uint,
	parent *uint,
	tahun string,
	tipeTarget string,
	operator *string,
	targetUnpak *string,
	targetUnit *string,
	isUniqueIndikator bool,
) common.ResultValue[*IndikatorRenstra] {

	if standar == nil {
		return common.FailureValue[*IndikatorRenstra](InvalidStandar())
	}

	if !isUniqueIndikator {
		return common.FailureValue[*IndikatorRenstra](NotUniqueIndikator())
	}

	normalizedTipe := strings.ToLower(strings.TrimSpace(tipeTarget))
	if normalizedTipe == "kategori" || normalizedTipe == "text" {
		operator = nil
	} else if normalizedTipe == "numerik" && (operator == nil || strings.TrimSpace(*operator) == "") {
		defaultOp := ">="
		operator = &defaultOp
	}

	now := time.Now()
	ir := &IndikatorRenstra{
		UUID:           uuid.New(),
		Indikator:      indikator,
		StandarRenstra: standar,
		Parent:         parent,
		Tahun:          tahun,
		TipeTarget:     tipeTarget,
		Operator:       operator,
		TargetUnpak:    targetUnpak,
		TargetUnit:     targetUnit,
		CreatedAt:      &now,
		UpdatedAt:      &now,
	}

	ir.Raise(event.IndikatorRenstraCreatedEvent{
		EventID:              uuid.New(),
		OccurredOn:           time.Now().UTC(),
		IndikatorRenstraUUID: ir.UUID,
	})

	return common.SuccessValue(ir)
}

func UpdateIndikatorRenstra(
	prev *IndikatorRenstra,
	uid uuid.UUID,
	indikator string,
	standar *uint,
	parent *uint,
	tahun string,
	tipeTarget string,
	operator *string,
	targetUnpak *string,
	targetUnit *string,
	// isUniqueIndikator bool,
) common.ResultValue[*IndikatorRenstra] {

	if standar == nil {
		return common.FailureValue[*IndikatorRenstra](InvalidStandar())
	}

	// if !isUniqueIndikator {
	// 	return common.FailureValue[*IndikatorRenstra](NotUniqueIndikator())
	// }

	if prev == nil {
		return common.FailureValue[*IndikatorRenstra](EmptyData())
	}

	if prev.UUID != uid {
		return common.FailureValue[*IndikatorRenstra](InvalidData())
	}

	// always overwrite (required field)
	prev.Indikator = indikator
	prev.Tahun = tahun
	prev.TipeTarget = tipeTarget

	// optional pointer fields updated only if not nil
	prev.StandarRenstra = standar

	if parent != nil {
		prev.Parent = parent
	}

	normalizedTipe := strings.ToLower(strings.TrimSpace(tipeTarget))
	if normalizedTipe == "kategori" || normalizedTipe == "text" {
		prev.Operator = nil
	} else if operator != nil && strings.TrimSpace(*operator) != "" {
		prev.Operator = operator
	} else if normalizedTipe == "numerik" && (prev.Operator == nil || strings.TrimSpace(*prev.Operator) == "") {
		defaultOp := ">="
		prev.Operator = &defaultOp
	}

	prev.TargetUnpak = targetUnpak
	prev.TargetUnit = targetUnit
	now := time.Now()
	prev.UpdatedAt = &now

	prev.Raise(event.IndikatorRenstraUpdatedEvent{
		EventID:              uuid.New(),
		OccurredOn:           time.Now().UTC(),
		IndikatorRenstraUUID: prev.UUID,
	})

	return common.SuccessValue(prev)
}
