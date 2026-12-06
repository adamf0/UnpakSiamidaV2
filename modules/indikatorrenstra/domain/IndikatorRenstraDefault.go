package domain

import (
	"time"

	"github.com/google/uuid"
)

type IndikatorRenstraDefault struct {
		Id          uint
		Uuid        uuid.UUID
		Indikator   string
		StandarID   *uint
		Standar     *string
		UuidStandar *string
		Parent      *uint
		UuidParent  *string
		Tahun       string
		TipeTarget  string
		Operator    *string
		TargetUnpak *string
		TargetUnit  *string
		IkuList     *string
		CreatedAt   *time.Time
		UpdatedAt   *time.Time
}