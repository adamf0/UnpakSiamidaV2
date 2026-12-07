package infrastructure

import (
	commondomain "UnpakSiamida/common/domain"
	commoninfra "UnpakSiamida/common/infrastructure"
	domain "UnpakSiamida/modules/prokerv3/domain"
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ProkerV3Repository struct {
	db             *gorm.DB
	dbIku          *gorm.DB
	dbSiakun       *gorm.DB
	coaCacheMu     sync.RWMutex
	coaCache       []domain.CoaItem
	coaCacheAt     time.Time
	optionsCacheMu sync.RWMutex
	optionsCache   *domain.ProkerOptionsResult
	optionsCacheAt time.Time
}

func NewProkerV3Repository(db *gorm.DB, dbs ...*gorm.DB) domain.IProkerV3Repository {
	repo := &ProkerV3Repository{db: db}
	if len(dbs) > 0 {
		repo.dbIku = dbs[0]
	}
	if len(dbs) > 1 {
		repo.dbSiakun = dbs[1]
	}
	return repo
}

// fetchIkuListMap memuat daftar id_iku per id_indikator_renstra dalam 1 query batch.
func (r *ProkerV3Repository) fetchIkuListMap(ctx context.Context, indikatorIDs []int) map[int]string {
	res := make(map[int]string, len(indikatorIDs))
	if len(indikatorIDs) == 0 {
		return res
	}
	var rows []struct {
		ID      int    `gorm:"column:id_indikator_renstra"`
		IkuList string `gorm:"column:iku_list"`
	}
	_ = r.db.WithContext(ctx).Table("indikator_renstra_iku").
		Select("id_indikator_renstra, COALESCE(GROUP_CONCAT(id_iku ORDER BY id_iku SEPARATOR ','), '') as iku_list").
		Where("id_indikator_renstra IN ?", indikatorIDs).
		Group("id_indikator_renstra").
		Scan(&rows).Error
	for _, row := range rows {
		res[row.ID] = row.IkuList
	}
	return res
}

// hydrateProkerAggregates mengisi agregasi aktivitas, RAB, dokumen, risiko, dan IKU secara batch
// untuk menggantikan 13 correlated subquery per baris di GetAll dan GetByUuid.
func (r *ProkerV3Repository) hydrateProkerAggregates(ctx context.Context, list []domain.ProkerV3Default) {
	if len(list) == 0 {
		return
	}

	prokerIDSet := make(map[uint]struct{}, len(list))
	var prokerIDs []uint
	mpIDSet := make(map[int]struct{}, len(list))
	var mpIDs []int
	indIDSet := make(map[int]struct{}, len(list))
	var indIDs []int

	for _, item := range list {
		if item.ID > 0 {
			if _, ok := prokerIDSet[item.ID]; !ok {
				prokerIDSet[item.ID] = struct{}{}
				prokerIDs = append(prokerIDs, item.ID)
			}
		}
		if item.IdMataProgram != nil && *item.IdMataProgram > 0 {
			if _, ok := mpIDSet[*item.IdMataProgram]; !ok {
				mpIDSet[*item.IdMataProgram] = struct{}{}
				mpIDs = append(mpIDs, *item.IdMataProgram)
			}
		}
		if item.IdIndikator != nil && *item.IdIndikator > 0 {
			if _, ok := indIDSet[*item.IdIndikator]; !ok {
				indIDSet[*item.IdIndikator] = struct{}{}
				indIDs = append(indIDs, *item.IdIndikator)
			}
		}
	}

	type actAggRow struct {
		IDMatrikProker                    uint    `gorm:"column:id_matrik_proker"`
		TotalAktivitas                    int64   `gorm:"column:TotalAktivitas"`
		TotalAktivitasTerimaVerifikator   int64   `gorm:"column:TotalAktivitasTerimaVerifikator"`
		TotalAktivitasTolakVerifikator    int64   `gorm:"column:TotalAktivitasTolakVerifikator"`
		TotalAktivitasDiajukanVerifikator int64   `gorm:"column:TotalAktivitasDiajukanVerifikator"`
		TotalAktivitasTerimaAnggaran      int64   `gorm:"column:TotalAktivitasTerimaAnggaran"`
		CatatanVerifikator                string  `gorm:"column:CatatanVerifikator"`
		TotalAnggaran                     float64 `gorm:"column:TotalAnggaran"`
		TotalRealisasi                    float64 `gorm:"column:TotalRealisasi"`
		HasRealisasi                      bool    `gorm:"column:HasRealisasi"`
	}
	actAggMap := make(map[uint]actAggRow, len(prokerIDs))
	docCountMap := make(map[uint]int64, len(prokerIDs))

	if len(prokerIDs) > 0 {
		var actRows []actAggRow
		_ = r.db.WithContext(ctx).Raw(`
			SELECT
				a.id_matrik_proker,
				COUNT(*) as TotalAktivitas,
				COALESCE(SUM(CASE WHEN a.status_verifikator IN ('diterima', 'disetujui', 'terima_verifikator') THEN 1 ELSE 0 END), 0) as TotalAktivitasTerimaVerifikator,
				COALESCE(SUM(CASE WHEN a.status_verifikator IN ('ditolak', 'revisi') THEN 1 ELSE 0 END), 0) as TotalAktivitasTolakVerifikator,
				COALESCE(SUM(CASE WHEN a.status_verifikator IN ('diajukan', 'menunggu') THEN 1 ELSE 0 END), 0) as TotalAktivitasDiajukanVerifikator,
				COALESCE(SUM(CASE WHEN a.terima_anggaran_at IS NOT NULL THEN 1 ELSE 0 END), 0) as TotalAktivitasTerimaAnggaran,
				COALESCE(GROUP_CONCAT(CASE WHEN a.catatan_evaluator IS NOT NULL AND a.catatan_evaluator != '' THEN CONCAT(a.aktivitas, ': ', a.catatan_evaluator) END SEPARATOR '\n---\n'), '') as CatatanVerifikator,
				COALESCE(SUM(COALESCE(rab.rab_sum, 0)), 0) as TotalAnggaran,
				COALESCE(SUM(CASE WHEN a.realisasi IS NOT NULL THEN a.realisasi ELSE COALESCE(rab.rab_sum, 0) END), 0) as TotalRealisasi,
				COALESCE(SUM(CASE WHEN a.realisasi IS NOT NULL THEN 1 ELSE 0 END), 0) > 0 as HasRealisasi
			FROM aktivitasv2 a
			LEFT JOIN (
				SELECT r.id_aktivitasv2, SUM(COALESCE(r.total, r.qty_satuan * r.qty_paket * r.sbu, 0)) as rab_sum
				FROM aktivitasv2_rab r
				JOIN aktivitasv2 a2 ON a2.id = r.id_aktivitasv2
				WHERE a2.id_matrik_proker IN ? AND (a2.is_batal = 0 OR a2.is_batal IS NULL)
				GROUP BY r.id_aktivitasv2
			) rab ON rab.id_aktivitasv2 = a.id
			WHERE a.id_matrik_proker IN ? AND (a.is_batal = 0 OR a.is_batal IS NULL)
			GROUP BY a.id_matrik_proker
		`, prokerIDs, prokerIDs).Scan(&actRows).Error
		for _, row := range actRows {
			actAggMap[row.IDMatrikProker] = row
		}

		var docRows []struct {
			IDMatrikProker uint  `gorm:"column:id_matrik_proker"`
			Cnt            int64 `gorm:"column:cnt"`
		}
		docQ := r.db.WithContext(ctx).Table("matrix_proker_dokumen").
			Select("id_matrik_proker, COUNT(*) as cnt").
			Where("deleted_at IS NULL")
		if len(prokerIDs) <= 100 {
			docQ = docQ.Where("id_matrik_proker IN ?", prokerIDs)
		}
		_ = docQ.Group("id_matrik_proker").Scan(&docRows).Error
		for _, row := range docRows {
			if _, ok := prokerIDSet[row.IDMatrikProker]; ok {
				docCountMap[row.IDMatrikProker] = row.Cnt
			}
		}
	}

	type riskKey struct {
		mpID int
		fuID int
	}
	type riskAgg struct {
		cnt     int64
		minPrio int
	}
	riskByUnit := make(map[riskKey]riskAgg)
	riskByMp := make(map[int]riskAgg)
	if len(mpIDs) > 0 {
		var rRows []struct {
			IDMataProgram  int    `gorm:"column:id_mata_program"`
			IDFakultasUnit *int   `gorm:"column:id_fakultas_unit"`
			Cnt            int64  `gorm:"column:cnt"`
			MinPrio        int    `gorm:"column:min_prio"`
		}
		_ = r.db.WithContext(ctx).Table("risk_assessments").
			Select("id_mata_program, id_fakultas_unit, COUNT(*) as cnt, MIN(CASE tingkat_risiko_awal WHEN 'T' THEN 1 WHEN 'M' THEN 2 WHEN 'R' THEN 3 ELSE 4 END) as min_prio").
			Where("id_mata_program IN ?", mpIDs).
			Group("id_mata_program, id_fakultas_unit").
			Scan(&rRows).Error
		for _, rr := range rRows {
			aggAll := riskByMp[rr.IDMataProgram]
			aggAll.cnt += rr.Cnt
			if aggAll.minPrio == 0 || (rr.MinPrio > 0 && rr.MinPrio < aggAll.minPrio) {
				aggAll.minPrio = rr.MinPrio
			}
			riskByMp[rr.IDMataProgram] = aggAll

			if rr.IDFakultasUnit != nil {
				k := riskKey{mpID: rr.IDMataProgram, fuID: *rr.IDFakultasUnit}
				aggU := riskByUnit[k]
				aggU.cnt += rr.Cnt
				if aggU.minPrio == 0 || (rr.MinPrio > 0 && rr.MinPrio < aggU.minPrio) {
					aggU.minPrio = rr.MinPrio
				}
				riskByUnit[k] = aggU
			}
		}
	}

	ikuListMap := r.fetchIkuListMap(ctx, indIDs)
	prioToRisk := func(p int) string {
		switch p {
		case 1:
			return "T"
		case 2:
			return "M"
		case 3:
			return "R"
		default:
			return ""
		}
	}

	for i := range list {
		if list[i].ID > 0 {
			if agg, ok := actAggMap[list[i].ID]; ok {
				list[i].TotalAktivitas = agg.TotalAktivitas
				list[i].TotalAktivitasTerimaVerifikator = agg.TotalAktivitasTerimaVerifikator
				list[i].TotalAktivitasTolakVerifikator = agg.TotalAktivitasTolakVerifikator
				list[i].TotalAktivitasDiajukanVerifikator = agg.TotalAktivitasDiajukanVerifikator
				list[i].TotalAktivitasTerimaAnggaran = agg.TotalAktivitasTerimaAnggaran
				list[i].CatatanVerifikator = agg.CatatanVerifikator
				list[i].TotalAnggaran = agg.TotalAnggaran
				list[i].TotalRealisasi = agg.TotalRealisasi
				list[i].HasRealisasi = agg.HasRealisasi
			}
			list[i].TotalDokumen = docCountMap[list[i].ID]
		}
		if list[i].IdMataProgram != nil && *list[i].IdMataProgram > 0 {
			if list[i].IdFakultasUnit == nil {
				if ra, ok := riskByMp[*list[i].IdMataProgram]; ok {
					list[i].TotalRisiko = ra.cnt
					list[i].TingkatRisiko = prioToRisk(ra.minPrio)
				}
			} else {
				if ra, ok := riskByUnit[riskKey{mpID: *list[i].IdMataProgram, fuID: *list[i].IdFakultasUnit}]; ok {
					list[i].TotalRisiko = ra.cnt
					list[i].TingkatRisiko = prioToRisk(ra.minPrio)
				}
			}
		}
		if list[i].IdIndikator != nil && *list[i].IdIndikator > 0 {
			list[i].IkuList = ikuListMap[*list[i].IdIndikator]
		}
	}
}

func formatTanggalIndo(t time.Time) string {
	bulan := []string{
		"", "Januari", "Februari", "Maret", "April", "Mei", "Juni",
		"Juli", "Agustus", "September", "Oktober", "November", "Desember",
	}
	m := int(t.Month())
	if m >= 1 && m <= 12 {
		return fmt.Sprintf("%02d %s %d", t.Day(), bulan[m], t.Year())
	}
	return t.Format("02-01-2006")
}

// ------------------------
// GET BY UUID (matrix_proker)
// ------------------------
func (r *ProkerV3Repository) GetByUuid(ctx context.Context, uid uuid.UUID) (*domain.ProkerV3, error) {
	var row domain.ProkerV3
	err := r.db.WithContext(ctx).
		Where("uuid = ?", uid).
		First(&row).Error

	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &row, nil
}

func (r *ProkerV3Repository) getUnitPaguValue(ctx context.Context, fuId int, fuName, tahun string) (float64, bool) {
	if fuId <= 0 && fuName == "" {
		return 0, false
	}
	var paguRow struct {
		Pagu float64
	}
	q := r.db.WithContext(ctx).Table("pagu_anggaran").Select("pagu").Where("tahun = ?", tahun)
	if fuId > 0 {
		q = q.Where(
			"(id_fakultas_unit = ? OR ((id_fakultas_unit IS NULL OR id_fakultas_unit = 0) AND fakultas_unit IS NOT NULL AND fakultas_unit != '' AND (fakultas_unit = ? OR fakultas_unit = ?)))",
			fuId, strconv.Itoa(fuId), fuName,
		)
	} else {
		q = q.Where("fakultas_unit = ?", fuName)
	}
	errPagu := q.Order("id DESC").Limit(1).Scan(&paguRow).Error
	if errPagu == nil && paguRow.Pagu > 0 {
		return paguRow.Pagu, true
	}
	return 0, false
}

func (r *ProkerV3Repository) sumUnitAnggaranRealisasi(ctx context.Context, fuId int, tahun string) (float64, float64, bool) {
	if fuId <= 0 {
		return 0, 0, false
	}

	var totalAnggaran float64
	_ = r.db.WithContext(ctx).Raw(`
		SELECT COALESCE(SUM(COALESCE(ar.total, ar.qty_satuan * ar.qty_paket * ar.sbu, 0)), 0)
		FROM aktivitasv2_rab ar
		WHERE ar.id_aktivitasv2 IN (
			SELECT a.id
			FROM aktivitasv2 a
			LEFT JOIN matrix_proker mp ON mp.id = a.id_matrik_proker
			LEFT JOIN mata_programv2 p ON p.id = mp.id_mata_program
			LEFT JOIN master_tahun mt ON mt.id = p.id_master_tahun
			WHERE COALESCE(a.id_fakultas_unit, mp.id_fakultas_unit) = ?
			  AND COALESCE(a.beban_yayasan, 0) = 0
			  AND COALESCE(a.is_batal, 0) = 0
			  AND (mp.id IS NULL OR mp.deleted_at IS NULL)
			  AND (mt.tahun IS NULL OR mt.tahun = '' OR mt.tahun = ?)
		)
	`, fuId, tahun).Scan(&totalAnggaran).Error

	var realRow struct {
		TotalRealisasi float64 `gorm:"column:total_realisasi"`
		CountRealisasi int     `gorm:"column:count_realisasi"`
	}
	_ = r.db.WithContext(ctx).Raw(`
		SELECT
			COALESCE(SUM(
				CASE
					WHEN a.realisasi IS NOT NULL THEN a.realisasi
					ELSE COALESCE((
						SELECT SUM(COALESCE(ar.total, ar.qty_satuan * ar.qty_paket * ar.sbu, 0))
						FROM aktivitasv2_rab ar
						WHERE ar.id_aktivitasv2 = a.id
					), 0)
				END
			), 0) AS total_realisasi,
			COALESCE(SUM(CASE WHEN a.realisasi IS NOT NULL THEN 1 ELSE 0 END), 0) AS count_realisasi
		FROM aktivitasv2 a
		LEFT JOIN matrix_proker mp ON mp.id = a.id_matrik_proker
		LEFT JOIN mata_programv2 p ON p.id = mp.id_mata_program
		LEFT JOIN master_tahun mt ON mt.id = p.id_master_tahun
		WHERE COALESCE(a.id_fakultas_unit, mp.id_fakultas_unit) = ?
		  AND COALESCE(a.beban_yayasan, 0) = 0
		  AND COALESCE(a.is_batal, 0) = 0
		  AND (mp.id IS NULL OR mp.deleted_at IS NULL)
		  AND (mt.tahun IS NULL OR mt.tahun = '' OR mt.tahun = ?)
	`, fuId, tahun).Scan(&realRow).Error

	return totalAnggaran, realRow.TotalRealisasi, realRow.CountRealisasi > 0
}

func (r *ProkerV3Repository) populatePaguInfo(ctx context.Context, item *domain.ProkerV3Default) {
	if item == nil {
		return
	}
	fuId := 0
	if item.IdFakultasUnit != nil {
		fuId = *item.IdFakultasUnit
	}
	fuName := item.NamaFakultasUnit
	tahun := item.Tahun
	if tahun == "" {
		tahun = "2026"
	}

	if nomPagu, hasPagu := r.getUnitPaguValue(ctx, fuId, fuName, tahun); hasPagu {
		item.HasPagu = true
		item.PaguUnit = nomPagu

		// Hitung total anggaran akumulatif unit pada tahun tersebut (hanya non-yayasan dan tidak batal)
		// Prioritaskan bagian realisasi jika ada, fallback ke total rincian RAB jika belum ada realisasi
		totalAnggaran, totalRealisasi, hasRealisasi := r.sumUnitAnggaranRealisasi(ctx, fuId, tahun)
		totalUnitAnggaran := totalAnggaran
		if hasRealisasi {
			totalUnitAnggaran = totalRealisasi
		}

		item.TotalAnggaranUnit = totalUnitAnggaran
		if totalUnitAnggaran > nomPagu && !item.IsBatal {
			item.IsMelebihiPagu = true
		} else {
			item.IsMelebihiPagu = false
		}
	} else {
		item.HasPagu = false
		item.PaguUnit = 0
		item.IsMelebihiPagu = false
	}
}

// ------------------------
// GET DEFAULT BY UUID (matrix_proker joined)
// ------------------------
func (r *ProkerV3Repository) GetDefaultByUuid(ctx context.Context, uid uuid.UUID) (*domain.ProkerV3Default, error) {
	var row domain.ProkerV3Default

	err := r.db.WithContext(ctx).
		Table("matrix_proker mp_t").
		Select(`
			mp_t.id as Id,
			mp_t.uuid as UUID,
			mp_t.id_fakultas_unit as IdFakultasUnit,
			COALESCE(fu.nama_fak_prod_unit, '') as NamaFakultasUnit,
			COALESCE(fu.uuid, '') as UuidFakultasUnit,
			COALESCE(fu.type, '') as TypeFakultasUnit,
			COALESCE(fu.jenjang, '') as JenjangFakultasUnit,
			COALESCE(fu.fakultas, '') as ParentFakultas,
			mp_t.id_mata_program as IdMataProgram,
			COALESCE(prog.mata_program, '') as NamaProgram,
			COALESCE(mt.tahun, '2026') as Tahun,
			1 as NoProker,
			mp_t.id_indikator as IdIndikator,
			COALESCE(mir.indikator, '') as IndikatorKinerja,
			COALESCE(mir.uuid, '') as IndikatorUUID,
			COALESCE(mir.id_master_standar, msr.id, 0) as IdMasterStandar,
			COALESCE(msr.nama, '') as StandarSubStandar,
			COALESCE(msr.uuid, '') as StandarUUID,
			'' as TargetUnpak,
			'' as CapaianUnitLalu,
			'' as TargetUnit,
			'' as Output,
			'' as Outcome,
			'' as PIC,
			COALESCE(NULLIF(mp_t.status, ''), 'draft') as Status,
			COALESCE(mp_t.catatan_penolakan, '') as CatatanPenolakan,
			'' as StatusVerifikator,
			COALESCE(NULLIF(mp_t.status_anggaran, ''), 'menunggu_verifikator') as StatusAnggaran,
			COALESCE(mp_t.catatan_anggaran, '') as CatatanAnggaran,
			COALESCE(mp_t.beban_yayasan, 0) as BebanYayasan,
			COALESCE(mp_t.is_batal, 0) as IsBatal,
			COALESCE(mp_t.catatan_batal, '') as CatatanBatal,
			mp_t.deleted_at as DeletedAt,
			mp_t.deleted_by as DeletedBy,
			COALESCE(mp_t.deleted_by_name, '') as DeletedByName,
			COALESCE(mp_t.catatan_hapus, '') as CatatanHapus,
			mp_t.created_at as CreatedAt,
			mp_t.updated_at as UpdatedAt
		`).
		Joins("LEFT JOIN mata_programv2 prog ON mp_t.id_mata_program = prog.id").
		Joins("LEFT JOIN master_tahun mt ON prog.id_master_tahun = mt.id").
		Joins("LEFT JOIN master_indikator_renstra mir ON mp_t.id_indikator = mir.id").
		Joins("LEFT JOIN master_standar_renstra msr ON mir.id_master_standar = msr.id").
		Joins("LEFT JOIN v_fakultas_unit fu ON mp_t.id_fakultas_unit = fu.id").
		Where("mp_t.uuid = ?", uid).
		First(&row).Error

	if err == nil {
		slice := []domain.ProkerV3Default{row}
		r.hydrateProkerAggregates(ctx, slice)
		row = slice[0]
	}

	if err != nil {
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, err
		}

		// Fallback: cek apakah uid merupakan UUID dari mata_programv2
		var prog struct {
			ID            uint
			UUID          string
			MataProgram   string
			IdMasterTahun uint
			Tahun         string
		}
		pErr := r.db.WithContext(ctx).Table("mata_programv2 prog").
			Select("prog.id, prog.uuid, prog.mata_program, prog.id_master_tahun, COALESCE(mt.tahun, '') as tahun").
			Joins("LEFT JOIN master_tahun mt ON prog.id_master_tahun = mt.id").
			Where("prog.uuid = ? AND prog.deleted_at IS NULL", uid.String()).
			Take(&prog).Error
		if pErr != nil {
			return nil, nil
		}

		var fuFilter *int
		if activeUnitVal := ctx.Value("active_unit"); activeUnitVal != nil {
			if fuStr, ok := activeUnitVal.(string); ok && strings.TrimSpace(fuStr) != "" {
				fuStr = strings.TrimSpace(fuStr)
				if id, err := strconv.Atoi(fuStr); err == nil && id > 0 {
					fuFilter = &id
				} else {
					var uID int
					if err := r.db.WithContext(ctx).Table("v_fakultas_unit").Select("id").Where("uuid = ?", fuStr).Take(&uID).Error; err == nil && uID > 0 {
						fuFilter = &uID
					}
				}
			} else if fuInt, ok := activeUnitVal.(int); ok && fuInt > 0 {
				fuFilter = &fuInt
			}
		}

		var trInfo struct {
			TemplateID          uint
			TemplateUUID        uuid.UUID
			FakultasUnitID      uint
			Satuan              string
			Target              string
			TargetMin           string
			TargetMax           string
			IndikatorID         int
			IndikatorKinerja    string
			TipeTarget          string
			Operator            string
			TargetUnpak         string
			StandarSubStandar   string
			NamaFakultasUnit    string
			UuidFakultasUnit    string
			TypeFakultasUnit    string
			JenjangFakultasUnit string
			ParentFakultas      string
		}
		qTr := r.db.WithContext(ctx).Table("mata_programv2_template_renstra mtr").
			Select(`
				tr.id as template_id,
				tr.uuid as template_uuid,
				tr.fakultas_unit as fakultas_unit_id,
				COALESCE(tr.satuan, '') as satuan,
				COALESCE(tr.target, '') as target,
				COALESCE(tr.target_min, '') as target_min,
				COALESCE(tr.target_max, '') as target_max,
				tr.indikator as indikator_id,
				COALESCE(mir.indikator, '') as indikator_kinerja,
				COALESCE(mir.tipe_target, '') as tipe_target,
				COALESCE(mir.operator, '') as operator,
				'' as target_unpak,
				COALESCE(msr.nama, '') as standar_sub_standar,
				COALESCE(fu.nama_fak_prod_unit, '') as nama_fakultas_unit,
				COALESCE(fu.uuid, '') as uuid_fakultas_unit,
				COALESCE(fu.type, '') as type_fakultas_unit,
				COALESCE(fu.jenjang, '') as jenjang_fakultas_unit,
				COALESCE(fu.fakultas, '') as parent_fakultas
			`).
			Joins("JOIN template_renstra tr ON mtr.id_template_renstra = tr.id").
			Joins("LEFT JOIN master_indikator_renstra mir ON tr.indikator = mir.id").
			Joins("LEFT JOIN master_standar_renstra msr ON mir.id_master_standar = msr.id").
			Joins("LEFT JOIN v_fakultas_unit fu ON tr.fakultas_unit = fu.id").
			Where("mtr.id_mata_programv2 = ?", prog.ID)
		if prog.Tahun != "" {
			qTr = qTr.Where("CAST(tr.tahun AS CHAR) = ?", prog.Tahun)
		}
		if fuFilter != nil {
			qTr = qTr.Where("tr.fakultas_unit = ?", *fuFilter)
		}
		_ = qTr.Order("tr.id ASC").Take(&trInfo).Error

		var fuIDInt *int
		if trInfo.FakultasUnitID > 0 {
			v := int(trInfo.FakultasUnitID)
			fuIDInt = &v
		}
		var indIDInt *int
		if trInfo.IndikatorID > 0 {
			indIDInt = &trInfo.IndikatorID
		}
		progIDInt := int(prog.ID)
		parsedProgUUID, _ := uuid.Parse(prog.UUID)

		formattedTargetUnit := commoninfra.FormatRenstraTargetUnit(
			trInfo.TipeTarget, trInfo.Operator, trInfo.Target, trInfo.TargetMin, trInfo.TargetMax, trInfo.Satuan,
		)

		row = domain.ProkerV3Default{
			ID:                  0,
			UUID:                parsedProgUUID,
			IdMataProgram:       &progIDInt,
			NamaProgram:         prog.MataProgram,
			Tahun:               prog.Tahun,
			NoProker:            1,
			IdFakultasUnit:      fuIDInt,
			UuidFakultasUnit:    trInfo.UuidFakultasUnit,
			NamaFakultasUnit:    trInfo.NamaFakultasUnit,
			TypeFakultasUnit:    trInfo.TypeFakultasUnit,
			JenjangFakultasUnit: trInfo.JenjangFakultasUnit,
			ParentFakultas:      trInfo.ParentFakultas,
			IdIndikator:         indIDInt,
			IndikatorKinerja:    trInfo.IndikatorKinerja,
			StandarSubStandar:   trInfo.StandarSubStandar,
			TargetUnpak:         trInfo.TargetUnpak,
			TargetUnit:          formattedTargetUnit,
			CapaianUnitLalu:     "-",
			Output:              "",
			Outcome:             "",
			Status:              "draft",
			StatusVerifikator:   "draft",
			StatusAnggaran:      "menunggu_verifikator",
			TotalAktivitas:      0,
			TotalAnggaran:       0,
		}
		return &row, nil
	}

	row.StatusVerifikator, row.StatusAnggaran = commoninfra.ComputeProkerVerificationStatus(
		row.TotalAktivitas,
		row.TotalAktivitasTerimaVerifikator,
		row.TotalAktivitasTolakVerifikator,
		row.TotalAktivitasDiajukanVerifikator,
		row.TotalAktivitasTerimaAnggaran,
		row.TotalAktivitasTolakAnggaran,
	)

	if row.ID > 0 {
		s1, s2, _ := commoninfra.SyncMatrixProkerStatus(ctx, r.db, row.ID)
		if s1 != "" {
			row.Status = s1
		}
		if s2 != "" {
			row.StatusAnggaran = s2
		}
	}

	r.populatePaguInfo(ctx, &row)

	// Scopes diambil dari mata_programv2_template_renstra x template_renstra x master_indikator_renstra x master_standar_renstra
	var scopes []domain.ProkerScopeDefault
	if row.IdMataProgram != nil && *row.IdMataProgram > 0 {
		type renstraRow struct {
			TemplateID       uint      `gorm:"column:template_id"`
			TemplateUUID     uuid.UUID `gorm:"column:template_uuid"`
			FakultasUnitID   *uint64   `gorm:"column:fakultas_unit"`
			Satuan           string    `gorm:"column:satuan"`
			Target           string    `gorm:"column:target"`
			TargetMin        string    `gorm:"column:target_min"`
			TargetMax        string    `gorm:"column:target_max"`
			IndikatorID      *int      `gorm:"column:indikator_id"`
			IndikatorUUID    string    `gorm:"column:indikator_uuid"`
			IndikatorKinerja string    `gorm:"column:indikator_kinerja"`
			TipeTarget       string    `gorm:"column:tipe_target"`
			Operator         string    `gorm:"column:operator"`
			TargetUnpak      string    `gorm:"column:target_unpak"`
			StandarID        int       `gorm:"column:standar_id"`
			StandarUUID      string    `gorm:"column:standar_uuid"`
			StandarNama      string    `gorm:"column:standar_nama"`
			IkuList          string    `gorm:"column:iku_list"`
		}

		var rRows []renstraRow
		qTr := r.db.WithContext(ctx).Table("mata_programv2_template_renstra mptr").
			Select(`
				tr.id as template_id,
				tr.uuid as template_uuid,
				tr.fakultas_unit as fakultas_unit,
				COALESCE(tr.satuan, '') as satuan,
				COALESCE(tr.target, '') as target,
				COALESCE(tr.target_min, '') as target_min,
				COALESCE(tr.target_max, '') as target_max,
				tr.indikator as indikator_id,
				COALESCE(mir.uuid, '') as indikator_uuid,
				COALESCE(mir.indikator, '') as indikator_kinerja,
				COALESCE(mir.tipe_target, '') as tipe_target,
				COALESCE(mir.operator, '') as operator,
				'' as target_unpak,
				COALESCE(msr.id, 0) as standar_id,
				COALESCE(msr.uuid, '') as standar_uuid,
				COALESCE(msr.nama, '') as standar_nama,
				COALESCE((
					SELECT GROUP_CONCAT(iri.id_iku ORDER BY iri.id_iku SEPARATOR ',')
					FROM indikator_renstra_iku iri
					WHERE iri.id_indikator_renstra = mir.id
				), '') as iku_list
			`).
			Joins("JOIN template_renstra tr ON mptr.id_template_renstra = tr.id").
			Joins("LEFT JOIN master_indikator_renstra mir ON tr.indikator = mir.id").
			Joins("LEFT JOIN master_standar_renstra msr ON mir.id_master_standar = msr.id").
			Where("mptr.id_mata_programv2 = ?", *row.IdMataProgram)

		if row.Tahun != "" {
			qTr = qTr.Where("CAST(tr.tahun AS CHAR) = ?", row.Tahun)
		}
		if row.IdFakultasUnit != nil && *row.IdFakultasUnit > 0 {
			qTr = qTr.Where("tr.fakultas_unit = ?", *row.IdFakultasUnit)
		}
		_ = qTr.Order("tr.id ASC").Scan(&rRows).Error

		if len(rRows) == 0 && row.IdFakultasUnit != nil && *row.IdFakultasUnit > 0 {
			qTrFallback := r.db.WithContext(ctx).Table("mata_programv2_template_renstra mptr").
				Select(`
					tr.id as template_id,
					tr.uuid as template_uuid,
					tr.fakultas_unit as fakultas_unit,
					COALESCE(tr.satuan, '') as satuan,
					COALESCE(tr.target, '') as target,
					COALESCE(tr.target_min, '') as target_min,
					COALESCE(tr.target_max, '') as target_max,
					tr.indikator as indikator_id,
					COALESCE(mir.uuid, '') as indikator_uuid,
					COALESCE(mir.indikator, '') as indikator_kinerja,
					COALESCE(mir.tipe_target, '') as tipe_target,
					COALESCE(mir.operator, '') as operator,
					'' as target_unpak,
					COALESCE(msr.id, 0) as standar_id,
					COALESCE(msr.uuid, '') as standar_uuid,
					COALESCE(msr.nama, '') as standar_nama,
					COALESCE((
						SELECT GROUP_CONCAT(iri.id_iku ORDER BY iri.id_iku SEPARATOR ',')
						FROM indikator_renstra_iku iri
						WHERE iri.id_indikator_renstra = mir.id
					), '') as iku_list
				`).
				Joins("JOIN template_renstra tr ON mptr.id_template_renstra = tr.id").
				Joins("LEFT JOIN master_indikator_renstra mir ON tr.indikator = mir.id").
				Joins("LEFT JOIN master_standar_renstra msr ON mir.id_master_standar = msr.id").
				Where("mptr.id_mata_programv2 = ?", *row.IdMataProgram)
			if row.Tahun != "" {
				qTrFallback = qTrFallback.Where("CAST(tr.tahun AS CHAR) = ?", row.Tahun)
			}
			_ = qTrFallback.Order("tr.id ASC").Scan(&rRows).Error
		}

		ikuMap := commoninfra.GetMasterIkuMap(r.dbIku)
		for _, rr := range rRows {
			formattedTargetUnit := commoninfra.FormatRenstraTargetUnit(
				rr.TipeTarget, rr.Operator, rr.Target, rr.TargetMin, rr.TargetMax, rr.Satuan,
			)
			formattedIku := commoninfra.FormatIkuList(rr.IkuList, ikuMap)

			var stdID *int
			if rr.StandarID > 0 {
				sID := rr.StandarID
				stdID = &sID
			}

			scopes = append(scopes, domain.ProkerScopeDefault{
				ID:                rr.TemplateID,
				UUID:              rr.TemplateUUID,
				IdMatrixProker:    row.ID,
				IdMataProgram:     row.IdMataProgram,
				IdIndikator:       rr.IndikatorID,
				IndikatorKinerja:  rr.IndikatorKinerja,
				IndikatorUUID:     rr.IndikatorUUID,
				IdMasterStandar:   stdID,
				StandarSubStandar: rr.StandarNama,
				StandarUUID:       rr.StandarUUID,
				TargetUnpak:       rr.TargetUnpak,
				TargetUnit:        formattedTargetUnit,
				CapaianUnitLalu:   "-",
				Output:            "",
				Outcome:           "",
				IkuList:           formattedIku,
			})
		}
	}

	if scopes == nil {
		scopes = []domain.ProkerScopeDefault{}
	}

	row.Scopes = scopes
	if len(scopes) > 0 {
		row.StandarSubStandar = scopes[0].StandarSubStandar
		row.IndikatorKinerja = scopes[0].IndikatorKinerja
		row.TargetUnpak = scopes[0].TargetUnpak
		row.CapaianUnitLalu = "-"
		row.TargetUnit = scopes[0].TargetUnit
		row.Output = ""
		row.Outcome = ""
	}

	tmpList := []domain.ProkerV3Default{row}
	r.populateAktivitasPICs(ctx, tmpList)
	row = tmpList[0]

	return &row, nil
}

var allowedSearchColumns = map[string]string{
	"tahun":                "mt.tahun",
	"tahunuuid":            "mt.uuid",
	"filter_tahun":         "mt.tahun",
	"nama_program":         "prog.mata_program",
	"mataprogram":          "prog.mata_program",
	"program_kerja":        "prog.mata_program",
	"pic":                  "mp_t.pic",
	"standar_sub_standar":  "msr.nama",
	"standar":              "msr.nama",
	"indikator_kinerja":    "mir.indikator",
	"indikator":            "mir.indikator",
	"output":               "(SELECT a.output FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND a.output IS NOT NULL AND a.output != '' ORDER BY a.id ASC LIMIT 1)",
	"outcome":              "(SELECT a.outcome FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND a.outcome IS NOT NULL AND a.outcome != '' ORDER BY a.id ASC LIMIT 1)",
	"id_fakultas_unit":     "mp_t.id_fakultas_unit",
	"fakultas_unit":        "fu.nama_fak_prod_unit",
	"nama_fakultas_unit":   "fu.nama_fak_prod_unit",
	"namafakultasunit":     "fu.nama_fak_prod_unit",
	"target_unit":          "fu.nama_fak_prod_unit",
	"target":               "fu.nama_fak_prod_unit",
	"fakultasunituuid":     "fu.uuid",
	"filter_fakultas_unit": "mp_t.id_fakultas_unit",
	"filter_prodi":         "fu.id",
	"id_prodi":             "fu.id",
	"prodi":                "fu.nama_fak_prod_unit",
	"target_unpak":         "''",
	"target_capaian":       "''",
	"capaian_unit_lalu":    "''",
	"capaian_terdahulu":    "''",
	"filter_tab":           "filter_tab",
	"tab":                  "tab",
}

// ------------------------
// GET ALL (matrix_proker)
// ------------------------
func (r *ProkerV3Repository) GetAll(
	ctx context.Context,
	search string,
	searchFilters []commondomain.SearchFilter,
	page, limit *int,
) ([]domain.ProkerV3Default, int64, error) {

	var list = make([]domain.ProkerV3Default, 0)
	var total int64
	isBuangTab := false

	const prokerBaseTable = `(
		SELECT 
			mp.id,
			mp.uuid,
			mp.id_mata_program,
			mp.id_fakultas_unit,
			mp.id_indikator,
			mp.pic,
			mp.status,
			mp.catatan_penolakan,
			mp.status_anggaran,
			mp.catatan_anggaran,
			mp.beban_yayasan,
			mp.is_batal,
			mp.catatan_batal,
			mp.deleted_at,
			mp.deleted_by,
			mp.deleted_by_name,
			mp.catatan_hapus,
			mp.created_at,
			mp.updated_at
		FROM matrix_proker mp

		UNION ALL

		SELECT
			0 as id,
			prog.uuid as uuid,
			prog.id as id_mata_program,
			tr.fakultas_unit as id_fakultas_unit,
			MIN(tr.indikator) as id_indikator,
			'' as pic,
			'draft' as status,
			'' as catatan_penolakan,
			'menunggu_verifikator' as status_anggaran,
			'' as catatan_anggaran,
			0 as beban_yayasan,
			0 as is_batal,
			'' as catatan_batal,
			NULL as deleted_at,
			NULL as deleted_by,
			'' as deleted_by_name,
			'' as catatan_hapus,
			prog.created_at as created_at,
			prog.updated_at as updated_at
		FROM mata_programv2 prog
		LEFT JOIN master_tahun mt_p ON prog.id_master_tahun = mt_p.id
		JOIN mata_programv2_template_renstra mtr ON mtr.id_mata_programv2 = prog.id
		JOIN template_renstra tr ON mtr.id_template_renstra = tr.id
		WHERE prog.deleted_at IS NULL
		  AND tr.fakultas_unit IS NOT NULL AND tr.fakultas_unit > 0
		  AND (mt_p.tahun IS NULL OR mt_p.tahun = '' OR tr.tahun = mt_p.tahun)
		  AND NOT EXISTS (
			  SELECT 1 FROM matrix_proker mp2 
			  WHERE mp2.id_mata_program = prog.id 
			    AND mp2.id_fakultas_unit = tr.fakultas_unit
		  )
		GROUP BY prog.id, tr.fakultas_unit
	) mp_t`

	db := r.db.WithContext(ctx).
		Table(prokerBaseTable).
		Select(`
			mp_t.id as Id,
			mp_t.uuid as UUID,
			mp_t.id_fakultas_unit as IdFakultasUnit,
			COALESCE(fu.nama_fak_prod_unit, '') as NamaFakultasUnit,
			COALESCE(fu.uuid, '') as UuidFakultasUnit,
			COALESCE(fu.type, '') as TypeFakultasUnit,
			COALESCE(fu.jenjang, '') as JenjangFakultasUnit,
			COALESCE(fu.fakultas, '') as ParentFakultas,
			mp_t.id_mata_program as IdMataProgram,
			COALESCE(prog.mata_program, '') as NamaProgram,
			COALESCE(mt.tahun, '2026') as Tahun,
			1 as NoProker,
			mp_t.id_indikator as IdIndikator,
			COALESCE(mir.indikator, '') as IndikatorKinerja,
			COALESCE(mir.uuid, '') as IndikatorUUID,
			COALESCE(mir.id_master_standar, msr.id, 0) as IdMasterStandar,
			COALESCE(msr.nama, '') as StandarSubStandar,
			COALESCE(msr.uuid, '') as StandarUUID,
			'' as TargetUnpak,
			'' as CapaianUnitLalu,
			'' as TargetUnit,
			'' as Output,
			'' as Outcome,
			'' as PIC,
			COALESCE(NULLIF(mp_t.status, ''), 'draft') as Status,
			COALESCE(mp_t.catatan_penolakan, '') as CatatanPenolakan,
			'' as StatusVerifikator,
			COALESCE(NULLIF(mp_t.status_anggaran, ''), 'menunggu_verifikator') as StatusAnggaran,
			COALESCE(mp_t.catatan_anggaran, '') as CatatanAnggaran,
			COALESCE(mp_t.beban_yayasan, 0) as BebanYayasan,
			COALESCE(mp_t.is_batal, 0) as IsBatal,
			COALESCE(mp_t.catatan_batal, '') as CatatanBatal,
			mp_t.deleted_at as DeletedAt,
			mp_t.deleted_by as DeletedBy,
			COALESCE(mp_t.deleted_by_name, '') as DeletedByName,
			COALESCE(mp_t.catatan_hapus, '') as CatatanHapus,
			mp_t.created_at as CreatedAt,
			mp_t.updated_at as UpdatedAt
		`).
		Joins("LEFT JOIN mata_programv2 prog ON mp_t.id_mata_program = prog.id").
		Joins("LEFT JOIN master_tahun mt ON prog.id_master_tahun = mt.id").
		Joins("LEFT JOIN master_indikator_renstra mir ON mp_t.id_indikator = mir.id").
		Joins("LEFT JOIN master_standar_renstra msr ON mir.id_master_standar = msr.id").
		Joins("LEFT JOIN v_fakultas_unit fu ON mp_t.id_fakultas_unit = fu.id").
		Where("fu.is_active = 1")

	// Apply Search Filters
	var activeRole string
	for _, f := range searchFilters {
		fField := strings.TrimSpace(strings.ToLower(f.Field))
		if fField == "active_role" || fField == "role" {
			if f.Value != nil {
				activeRole = strings.ToLower(strings.TrimSpace(*f.Value))
			}
		}
	}

	if len(searchFilters) > 0 {
		for _, f := range searchFilters {
			field := strings.TrimSpace(strings.ToLower(f.Field))
			operator := strings.TrimSpace(strings.ToLower(f.Operator))
			var val string
			if f.Value != nil {
				val = strings.TrimSpace(*f.Value)
			}

			if col, ok := allowedSearchColumns[field]; ok {
				if field == "nama_program" || field == "program_kerja" || field == "mataprogram" {
					likeVal := "%" + strings.ToLower(val) + "%"
					db = db.Where("(LOWER(prog.mata_program) LIKE ? OR EXISTS (SELECT 1 FROM aktivitasv2 a_pic WHERE a_pic.id_matrik_proker = mp_t.id AND COALESCE(a_pic.is_batal, 0) = 0 AND LOWER(COALESCE(a_pic.pic, '')) LIKE ?))", likeVal, likeVal)
					continue
				}

				if field == "pic" {
					db = db.Where("EXISTS (SELECT 1 FROM aktivitasv2 a_pic WHERE a_pic.id_matrik_proker = mp_t.id AND COALESCE(a_pic.is_batal, 0) = 0 AND LOWER(COALESCE(a_pic.pic, '')) LIKE ?)", "%"+strings.ToLower(val)+"%")
					continue
				}

				if field == "target_capaian" || field == "target_unpak" || field == "target_unit" {
					likeVal := "%" + strings.ToLower(val) + "%"
					db = db.Where("EXISTS (SELECT 1 FROM mata_programv2_template_renstra mtr2 JOIN template_renstra tr2 ON mtr2.id_template_renstra = tr2.id LEFT JOIN master_indikator_renstra mir2 ON tr2.indikator = mir2.id WHERE mtr2.id_mata_programv2 = mp_t.id_mata_program AND LOWER(COALESCE(tr2.target, '')) LIKE ?)", likeVal)
					continue
				}

				if field == "output" || field == "outcome" {
					likeVal := "%" + strings.ToLower(val) + "%"
					db = db.Where("EXISTS (SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND (LOWER(COALESCE(a.output, '')) LIKE ? OR LOWER(COALESCE(a.outcome, '')) LIKE ?))", likeVal, likeVal)
					continue
				}

				if field == "filter_prodi" || field == "id_prodi" || field == "prodi" {
					if _, err := uuid.Parse(val); err == nil {
						db = db.Where("fu.uuid = ?", val)
					} else if valInt, err := strconv.Atoi(val); err == nil {
						db = db.Where("mp_t.id_fakultas_unit = ?", valInt)
					} else {
						db = db.Where("(mp_t.id_fakultas_unit = ? OR LOWER(fu.nama_fak_prod_unit) LIKE ?)", val, "%"+strings.ToLower(val)+"%")
					}
					continue
				}

				if field == "filter_fakultas_unit" || field == "fakultas_unit" || field == "fakultasunituuid" || field == "id_fakultas_unit" || field == "nama_fakultas_unit" || field == "namafakultasunit" || field == "target_unit" || field == "target" {
					// Role user/unit/auditee/upml/upms hanya boleh melihat fakultas_unit miliknya sendiri,
					// tidak boleh diekspansi ke prodi bawahan seperti role fakultas/upmf.
					isStrictScoped := activeRole == "upml" || activeRole == "upms" || activeRole == "user" || activeRole == "unit" || activeRole == "auditee"
					if strings.Contains(val, ",") {
						parts := strings.Split(val, ",")
						var ids []int
						for _, p := range parts {
							if id, err := strconv.Atoi(strings.TrimSpace(p)); err == nil {
								ids = append(ids, id)
							}
						}
						if len(ids) > 0 {
							if isStrictScoped {
								db = db.Where("mp_t.id_fakultas_unit IN (?)", ids)
							} else {
								db = db.Where("(mp_t.id_fakultas_unit IN (?) OR (fu.fakultas IS NOT NULL AND fu.fakultas != '' AND LOWER(TRIM(fu.fakultas)) IN (SELECT LOWER(TRIM(COALESCE(nama_fak_prod_unit, ''))) FROM v_fakultas_unit WHERE id IN (?) AND type = 'fakultas')))", ids, ids)
							}
							continue
						}
					}
					if _, err := uuid.Parse(val); err == nil {
						if isStrictScoped {
							db = db.Where("(fu.uuid = ? OR mp_t.id_fakultas_unit IN (SELECT id FROM v_fakultas_unit WHERE uuid = ?))", val, val)
						} else {
							db = db.Where("(fu.uuid = ? OR mp_t.id_fakultas_unit IN (SELECT id FROM v_fakultas_unit WHERE uuid = ?) OR (fu.fakultas IS NOT NULL AND fu.fakultas != '' AND LOWER(TRIM(fu.fakultas)) = (SELECT LOWER(TRIM(COALESCE(nama_fak_prod_unit, ''))) FROM v_fakultas_unit WHERE uuid = ? AND type = 'fakultas' LIMIT 1)))", val, val, val)
						}
					} else if valInt, err := strconv.Atoi(val); err == nil {
						if valInt == -1 {
							db = db.Where("1 = 0")
						} else if isStrictScoped {
							db = db.Where("mp_t.id_fakultas_unit = ?", valInt)
						} else {
							db = db.Where("(mp_t.id_fakultas_unit = ? OR (fu.fakultas IS NOT NULL AND fu.fakultas != '' AND LOWER(TRIM(fu.fakultas)) = (SELECT LOWER(TRIM(COALESCE(nama_fak_prod_unit, ''))) FROM v_fakultas_unit WHERE id = ? AND type = 'fakultas' LIMIT 1)))", valInt, valInt)
						}
					} else {
						if val == "none" || val == "-1" {
							db = db.Where("1 = 0")
						} else if isStrictScoped {
							likeVal := "%" + strings.ToLower(val) + "%"
							db = db.Where("(mp_t.id_fakultas_unit = ? OR fu.uuid = ? OR LOWER(fu.nama_fak_prod_unit) LIKE ?)", val, val, likeVal)
						} else {
							likeVal := "%" + strings.ToLower(val) + "%"
							db = db.Where("(mp_t.id_fakultas_unit = ? OR fu.uuid = ? OR LOWER(fu.nama_fak_prod_unit) LIKE ? OR (fu.fakultas IS NOT NULL AND LOWER(COALESCE(fu.fakultas, '')) LIKE ? AND EXISTS (SELECT 1 FROM v_fakultas_unit fux WHERE (fux.uuid = ? OR LOWER(fux.nama_fak_prod_unit) LIKE ?) AND fux.type = 'fakultas')))", val, val, likeVal, likeVal, val, likeVal)
						}
					}
					continue
				}

				if field == "tahun" || field == "filter_tahun" {
					if val == "2026" {
						db = db.Where("(mt.tahun = ? OR mt.tahun IS NULL OR mt.tahun = '')", val)
					} else {
						db = db.Where("mt.tahun = ?", val)
					}
					continue
				}

				if field == "tahunuuid" {
					db = db.Where("mt.uuid = ?", val)
					continue
				}

				if field == "filter_tab" || field == "tab" {
					parts := strings.Split(val, ":")
					var role, tab string
					if len(parts) >= 2 {
						role = strings.ToLower(strings.TrimSpace(parts[0]))
						tab = strings.ToLower(strings.TrimSpace(parts[len(parts)-1]))
					} else {
						tab = strings.ToLower(strings.TrimSpace(val))
					}

					if tab == "buang" || tab == "trash" || tab == "deleted" {
						isBuangTab = true
						continue
					}

					if role == "anggaran" || role == "keuangan" {
						switch tab {
						case "terima":
							db = db.Where(`mp_t.status_anggaran IN ('diterima', 'terima_anggaran')`)
						case "terima_parsial", "parsial":
							db = db.Where(`mp_t.status_anggaran IN ('diterima_parsial', 'parsial')`)
						case "tolak":
							db = db.Where(`mp_t.status_anggaran = 'ditolak'`)
						case "revisi":
							db = db.Where(`mp_t.status_anggaran = 'revisi'`)
						case "menunggu":
							db = db.Where(`mp_t.status_anggaran IN ('menunggu_anggaran', 'menunggu_verifikator')`)
						default:
							// Menampilkan proker yang memiliki aktivitas diterima evaluator (lengkap atau parsial)
							db = db.Where(`mp_t.status IN ('diterima', 'diterima_parsial') OR EXISTS (
								SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND COALESCE(a.is_batal, 0) = 0 AND (a.status_evaluator IN ('disetujui', 'diterima') OR a.status_verifikator IN ('diterima', 'disetujui'))
							)`)
						}
					} else {
						// Verifikator (upml, upmf, upms, evaluator, admin, user)
						switch tab {
						case "terima":
							db = db.Where(`mp_t.status = 'diterima' OR (EXISTS (
								SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND COALESCE(a.is_batal, 0) = 0
							) AND NOT EXISTS (
								SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND COALESCE(a.is_batal, 0) = 0 AND (a.status_evaluator NOT IN ('disetujui', 'diterima') AND a.status_verifikator NOT IN ('diterima', 'disetujui'))
							))`)
						case "terima_parsial", "parsial":
							db = db.Where(`mp_t.status = 'diterima_parsial' OR (EXISTS (
								SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND COALESCE(a.is_batal, 0) = 0 AND (a.status_evaluator IN ('disetujui', 'diterima') OR a.status_verifikator IN ('diterima', 'disetujui'))
							) AND EXISTS (
								SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND COALESCE(a.is_batal, 0) = 0 AND (a.status_evaluator NOT IN ('disetujui', 'diterima') AND a.status_verifikator NOT IN ('diterima', 'disetujui'))
							))`)
						case "tolak":
							db = db.Where(`mp_t.status = 'ditolak' OR EXISTS (
								SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND COALESCE(a.is_batal, 0) = 0 AND (a.status_evaluator = 'ditolak' OR a.status_verifikator = 'ditolak')
							)`)
						case "revisi":
							db = db.Where(`mp_t.status = 'revisi' OR EXISTS (
								SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND COALESCE(a.is_batal, 0) = 0 AND (a.status_evaluator = 'revisi' OR a.status_verifikator = 'revisi')
							)`)
						case "menunggu":
							db = db.Where(`mp_t.status IN ('diajukan', 'draft') AND mp_t.status NOT IN ('diterima', 'diterima_parsial') AND NOT EXISTS (
								SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND COALESCE(a.is_batal, 0) = 0 AND (a.status_evaluator IN ('disetujui', 'diterima') OR a.status_verifikator IN ('diterima', 'disetujui'))
							)`)
						}
					}
					continue
				}

				switch operator {
				case "eq", "=":
					db = db.Where(fmt.Sprintf("%s = ?", col), val)
				case "like", "contains":
					db = db.Where(fmt.Sprintf("%s LIKE ?", col), "%"+val+"%")
				default:
					db = db.Where(fmt.Sprintf("%s = ?", col), val)
				}
			}
		}
	}

	// General Search
	if search = strings.TrimSpace(search); search != "" {
		like := "%" + search + "%"
		db = db.Where(`(
			prog.mata_program LIKE ? OR
			mir.indikator LIKE ? OR
			msr.nama LIKE ? OR
			fu.nama_fak_prod_unit LIKE ? OR
			EXISTS (SELECT 1 FROM aktivitasv2 a WHERE a.id_matrik_proker = mp_t.id AND (a.output LIKE ? OR a.outcome LIKE ?))
		)`, like, like, like, like, like, like)
	}

	// Soft delete scope
	if isBuangTab {
		db = db.Where("mp_t.deleted_at IS NOT NULL")
	} else {
		db = db.Where("mp_t.deleted_at IS NULL")
	}

	// Count Total hanya diperlukan saat pagination aktif (mode=all langsung ambil dari len(list))
	isPaginated := limit != nil && *limit > 0
	if isPaginated {
		if err := db.Count(&total).Error; err != nil {
			return nil, 0, err
		}
	}

	// Order by deleted_at / id DESC
	if isBuangTab {
		db = db.Order("mp_t.deleted_at DESC, mp_t.id DESC")
	} else {
		db = db.Order("mp_t.id DESC, mp_t.id_mata_program ASC, mp_t.id_fakultas_unit ASC")
	}

	// Pagination
	if isPaginated {
		db = db.Limit(*limit)
		if page != nil && *page > 0 {
			offset := (*page - 1) * (*limit)
			db = db.Offset(offset)
		}
	}

	if err := db.Find(&list).Error; err != nil {
		return nil, 0, err
	}
	if !isPaginated {
		total = int64(len(list))
	}

	if len(list) > 0 {
		r.hydrateProkerAggregates(ctx, list)
		seenMP := make(map[int]bool, len(list))
		var mpIDs []int
		for _, item := range list {
			if item.IdMataProgram != nil && *item.IdMataProgram > 0 && !seenMP[*item.IdMataProgram] {
				seenMP[*item.IdMataProgram] = true
				mpIDs = append(mpIDs, *item.IdMataProgram)
			}
		}

		type renstraRow struct {
			IdMataProgramV2  int       `gorm:"column:id_mata_programv2"`
			TemplateID       uint      `gorm:"column:template_id"`
			TemplateUUID     uuid.UUID `gorm:"column:template_uuid"`
			FakultasUnitID   *uint64   `gorm:"column:fakultas_unit"`
			Satuan           string    `gorm:"column:satuan"`
			Target           string    `gorm:"column:target"`
			TargetMin        string    `gorm:"column:target_min"`
			TargetMax        string    `gorm:"column:target_max"`
			IndikatorID      *int      `gorm:"column:indikator_id"`
			IndikatorUUID    string    `gorm:"column:indikator_uuid"`
			IndikatorKinerja string    `gorm:"column:indikator_kinerja"`
			TipeTarget       string    `gorm:"column:tipe_target"`
			Operator         string    `gorm:"column:operator"`
			TargetUnpak      string    `gorm:"column:target_unpak"`
			StandarID        int       `gorm:"column:standar_id"`
			StandarUUID      string    `gorm:"column:standar_uuid"`
			StandarNama      string    `gorm:"column:standar_nama"`
			IkuList          string    `gorm:"column:iku_list"`
		}

		var allRRows []renstraRow
		if len(mpIDs) > 0 {
			_ = r.db.WithContext(ctx).Table("mata_programv2_template_renstra mptr").
				Select(`
					mptr.id_mata_programv2 as id_mata_programv2,
					tr.id as template_id,
					tr.uuid as template_uuid,
					tr.fakultas_unit as fakultas_unit,
					COALESCE(tr.satuan, '') as satuan,
					COALESCE(tr.target, '') as target,
					COALESCE(tr.target_min, '') as target_min,
					COALESCE(tr.target_max, '') as target_max,
					tr.indikator as indikator_id,
					COALESCE(mir.uuid, '') as indikator_uuid,
					COALESCE(mir.indikator, '') as indikator_kinerja,
					COALESCE(mir.tipe_target, '') as tipe_target,
					COALESCE(mir.operator, '') as operator,
					'' as target_unpak,
					COALESCE(msr.id, 0) as standar_id,
					COALESCE(msr.uuid, '') as standar_uuid,
					COALESCE(msr.nama, '') as standar_nama
				`).
				Joins("JOIN mata_programv2 prog_s ON mptr.id_mata_programv2 = prog_s.id").
				Joins("LEFT JOIN master_tahun mt_s ON prog_s.id_master_tahun = mt_s.id").
				Joins("JOIN template_renstra tr ON mptr.id_template_renstra = tr.id").
				Joins("LEFT JOIN master_indikator_renstra mir ON tr.indikator = mir.id").
				Joins("LEFT JOIN master_standar_renstra msr ON mir.id_master_standar = msr.id").
				Where("mptr.id_mata_programv2 IN ?", mpIDs).
				Where("(mt_s.tahun IS NULL OR mt_s.tahun = '' OR tr.tahun = mt_s.tahun)").
				Order("tr.id ASC").
				Scan(&allRRows).Error
		}

		scopeIndSet := make(map[int]struct{})
		var scopeIndIDs []int
		for _, rr := range allRRows {
			if rr.IndikatorID != nil && *rr.IndikatorID > 0 {
				if _, ok := scopeIndSet[*rr.IndikatorID]; !ok {
					scopeIndSet[*rr.IndikatorID] = struct{}{}
					scopeIndIDs = append(scopeIndIDs, *rr.IndikatorID)
				}
			}
		}
		scopeIkuListMap := r.fetchIkuListMap(ctx, scopeIndIDs)
		for idx := range allRRows {
			if allRRows[idx].IndikatorID != nil && *allRRows[idx].IndikatorID > 0 {
				allRRows[idx].IkuList = scopeIkuListMap[*allRRows[idx].IndikatorID]
			}
		}

		type scopeKey struct {
			mpID uint
			fuID uint64
		}
		scopesByUnitMap := make(map[scopeKey][]domain.ProkerScopeDefault)
		scopesByProgMap := make(map[uint][]domain.ProkerScopeDefault)

		ikuMap := commoninfra.GetMasterIkuMap(r.dbIku)
		for _, rr := range allRRows {
			formattedTargetUnit := commoninfra.FormatRenstraTargetUnit(
				rr.TipeTarget, rr.Operator, rr.Target, rr.TargetMin, rr.TargetMax, rr.Satuan,
			)
			formattedIku := commoninfra.FormatIkuList(rr.IkuList, ikuMap)

			var stdID *int
			if rr.StandarID > 0 {
				sID := rr.StandarID
				stdID = &sID
			}

			sc := domain.ProkerScopeDefault{
				ID:                rr.TemplateID,
				UUID:              rr.TemplateUUID,
				IdMataProgram:     &rr.IdMataProgramV2,
				IdIndikator:       rr.IndikatorID,
				IndikatorKinerja:  rr.IndikatorKinerja,
				IndikatorUUID:     rr.IndikatorUUID,
				IdMasterStandar:   stdID,
				StandarSubStandar: rr.StandarNama,
				StandarUUID:       rr.StandarUUID,
				TargetUnpak:       rr.TargetUnpak,
				TargetUnit:        formattedTargetUnit,
				CapaianUnitLalu:   "-",
				Output:            "",
				Outcome:           "",
				IkuList:           formattedIku,
			}

			progIDUint := uint(rr.IdMataProgramV2)
			scopesByProgMap[progIDUint] = append(scopesByProgMap[progIDUint], sc)
			if rr.FakultasUnitID != nil {
				k := scopeKey{mpID: progIDUint, fuID: *rr.FakultasUnitID}
				scopesByUnitMap[k] = append(scopesByUnitMap[k], sc)
			}
		}

		for i := range list {
			list[i].NoProker = int64(i + 1)
			list[i].IkuList = commoninfra.FormatIkuList(list[i].IkuList, ikuMap)

			var matchedScopes []domain.ProkerScopeDefault
			if list[i].IdMataProgram != nil && *list[i].IdMataProgram > 0 {
				progIDUint := uint(*list[i].IdMataProgram)
				if list[i].IdFakultasUnit != nil && *list[i].IdFakultasUnit > 0 {
					k := scopeKey{mpID: progIDUint, fuID: uint64(*list[i].IdFakultasUnit)}
					if scs, ok := scopesByUnitMap[k]; ok && len(scs) > 0 {
						matchedScopes = scs
					}
				}
				if len(matchedScopes) == 0 {
					if scs, ok := scopesByProgMap[progIDUint]; ok && len(scs) > 0 {
						matchedScopes = scs
					}
				}
			}

			list[i].Scopes = matchedScopes
			if len(matchedScopes) > 0 {
				list[i].StandarSubStandar = matchedScopes[0].StandarSubStandar
				list[i].IndikatorKinerja = matchedScopes[0].IndikatorKinerja
				list[i].TargetUnpak = matchedScopes[0].TargetUnpak
				list[i].CapaianUnitLalu = "-"
				list[i].TargetUnit = matchedScopes[0].TargetUnit
				list[i].Output = ""
				list[i].Outcome = ""
			} else {
				list[i].Scopes = []domain.ProkerScopeDefault{}
			}
			list[i].StatusVerifikator, list[i].StatusAnggaran = commoninfra.ComputeProkerVerificationStatus(
				list[i].TotalAktivitas,
				list[i].TotalAktivitasTerimaVerifikator,
				list[i].TotalAktivitasTolakVerifikator,
				list[i].TotalAktivitasDiajukanVerifikator,
				list[i].TotalAktivitasTerimaAnggaran,
				list[i].TotalAktivitasTolakAnggaran,
			)
			if list[i].ID > 0 {
				s1, s2, _ := commoninfra.SyncMatrixProkerStatus(ctx, r.db, list[i].ID)
				if s1 != "" {
					list[i].Status = s1
				}
				if s2 != "" {
					list[i].StatusAnggaran = s2
				}
			}
			r.populatePaguInfo(ctx, &list[i])
		}
		r.populateAktivitasPICs(ctx, list)
		if !isBuangTab {
			r.populateDeletedSimilarity(ctx, list)
		}
	}

	return list, total, nil
}

func (r *ProkerV3Repository) populateAktivitasPICs(ctx context.Context, list []domain.ProkerV3Default) {
	if len(list) == 0 {
		return
	}

	ids := make([]uint, 0, len(list))
	for i := range list {
		list[i].PICList = []string{}
		list[i].PIC = ""
		if list[i].ID > 0 {
			ids = append(ids, list[i].ID)
		}
	}
	if len(ids) == 0 {
		return
	}

	type picRow struct {
		IdMatrikProker uint   `gorm:"column:id_matrik_proker"`
		PIC            string `gorm:"column:pic"`
	}
	var rows []picRow
	if err := r.db.WithContext(ctx).Table("aktivitasv2").
		Select("id_matrik_proker, TRIM(pic) as pic").
		Where("id_matrik_proker IN ? AND COALESCE(is_batal, 0) = 0 AND pic IS NOT NULL AND TRIM(pic) != ''", ids).
		Order("id ASC").
		Find(&rows).Error; err != nil {
		return
	}

	picsByProker := make(map[uint][]string, len(ids))
	seenByProker := make(map[uint]map[string]struct{}, len(ids))
	for _, row := range rows {
		pic := strings.TrimSpace(row.PIC)
		if pic == "" {
			continue
		}
		key := strings.ToLower(pic)
		if seenByProker[row.IdMatrikProker] == nil {
			seenByProker[row.IdMatrikProker] = make(map[string]struct{})
		}
		if _, dup := seenByProker[row.IdMatrikProker][key]; dup {
			continue
		}
		seenByProker[row.IdMatrikProker][key] = struct{}{}
		picsByProker[row.IdMatrikProker] = append(picsByProker[row.IdMatrikProker], pic)
	}

	for i := range list {
		if pics := picsByProker[list[i].ID]; len(pics) > 0 {
			list[i].PICList = pics
			list[i].PIC = strings.Join(pics, ", ")
		}
	}
}

func (r *ProkerV3Repository) populateDeletedSimilarity(ctx context.Context, list []domain.ProkerV3Default) {
	if len(list) == 0 {
		return
	}

	yearSet := make(map[string]struct{})
	var years []string
	for _, item := range list {
		y := strings.TrimSpace(item.Tahun)
		if y == "" {
			y = "2026"
		}
		if _, ok := yearSet[y]; !ok {
			yearSet[y] = struct{}{}
			years = append(years, y)
		}
	}
	if len(years) == 0 {
		return
	}

	type deletedCandidate struct {
		UUID           string     `gorm:"column:uuid"`
		IdFakultasUnit *int       `gorm:"column:id_fakultas_unit"`
		Tahun          string     `gorm:"column:tahun"`
		NamaProgram    string     `gorm:"column:nama_program"`
		CatatanHapus   string     `gorm:"column:catatan_hapus"`
		DeletedByName  string     `gorm:"column:deleted_by_name"`
		DeletedAt      *time.Time `gorm:"column:deleted_at"`
	}

	var candidates []deletedCandidate
	if err := r.db.WithContext(ctx).
		Table("matrix_proker mp_d").
		Select(`
			mp_d.uuid as uuid,
			mp_d.id_fakultas_unit as id_fakultas_unit,
			COALESCE(NULLIF(mt_d.tahun, ''), '2026') as tahun,
			COALESCE(prog_d.mata_program, '') as nama_program,
			COALESCE(mp_d.catatan_hapus, '') as catatan_hapus,
			COALESCE(mp_d.deleted_by_name, '') as deleted_by_name,
			mp_d.deleted_at as deleted_at
		`).
		Joins("LEFT JOIN mata_programv2 prog_d ON mp_d.id_mata_program = prog_d.id").
		Joins("LEFT JOIN master_tahun mt_d ON prog_d.id_master_tahun = mt_d.id").
		Where("mp_d.deleted_at IS NOT NULL AND COALESCE(NULLIF(mt_d.tahun, ''), '2026') IN ?", years).
		Order("mp_d.deleted_at DESC, mp_d.id DESC").
		Scan(&candidates).Error; err != nil || len(candidates) == 0 {
		return
	}

	byYear := make(map[string][]deletedCandidate, len(years))
	for _, cand := range candidates {
		if strings.TrimSpace(cand.NamaProgram) == "" {
			continue
		}
		byYear[cand.Tahun] = append(byYear[cand.Tahun], cand)
	}

	for i := range list {
		title := strings.TrimSpace(list[i].NamaProgram)
		if title == "" {
			continue
		}
		y := strings.TrimSpace(list[i].Tahun)
		if y == "" {
			y = "2026"
		}
		cands := byYear[y]
		if len(cands) == 0 {
			continue
		}

		var matches []domain.DuplicateDeletedProker
		for _, cand := range cands {
			if list[i].IdFakultasUnit != nil && cand.IdFakultasUnit != nil && *list[i].IdFakultasUnit != *cand.IdFakultasUnit {
				continue
			}
			sim := commoninfra.ComputeTitleSimilarity(title, cand.NamaProgram)
			if sim >= commoninfra.TitleSimilarityThreshold {
				matches = append(matches, domain.DuplicateDeletedProker{
					UUID:          cand.UUID,
					NamaProgram:   cand.NamaProgram,
					CatatanHapus:  cand.CatatanHapus,
					DeletedByName: cand.DeletedByName,
					DeletedAt:     cand.DeletedAt,
					Similarity:    int(math.Round(sim * 100)),
				})
			}
		}

		if len(matches) > 0 {
			sort.SliceStable(matches, func(a, b int) bool {
				return matches[a].Similarity > matches[b].Similarity
			})
			list[i].DuplicateDeletedCount = int64(len(matches))
			list[i].DuplicateDeletedTitles = matches
		}
	}
}

// ------------------------
// CREATE (matrix_proker)
// ------------------------
func (r *ProkerV3Repository) Create(ctx context.Context, data *domain.ProkerV3) error {
	if data.UUID == uuid.Nil {
		data.UUID = uuid.New()
	}
	now := time.Now()
	data.CreatedAt = now
	data.UpdatedAt = now
	return r.db.WithContext(ctx).Create(data).Error
}

// ------------------------
// UPDATE (matrix_proker)
// ------------------------
func (r *ProkerV3Repository) Update(ctx context.Context, data *domain.ProkerV3) error {
	data.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Save(data).Error
}

// ------------------------
// SOFT DELETE (matrix_proker)
// ------------------------
func (r *ProkerV3Repository) SoftDelete(ctx context.Context, params domain.SoftDeleteProkerParams) error {
	catatan := strings.TrimSpace(params.Catatan)
	if catatan == "" {
		return domain.DeleteReasonRequired()
	}
	role := strings.ToLower(strings.TrimSpace(params.Role))
	if role == "" {
		role = "user"
	}
	actorName := strings.TrimSpace(params.ActorName)
	if actorName == "" {
		actorName = strings.ToUpper(role)
	}
	actorUsername := strings.TrimSpace(params.ActorUsername)
	if actorUsername == "" {
		actorUsername = actorName
	}

	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var matrix domain.ProkerV3
		if err := tx.Unscoped().Where("uuid = ?", params.UUID).First(&matrix).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ProkerNotFound()
			}
			return err
		}
		if matrix.DeletedAt.Valid {
			return domain.AlreadyDeleted()
		}

		now := time.Now()
		updates := map[string]interface{}{
			"deleted_at":      now,
			"deleted_by":      params.ActorID,
			"deleted_by_name": actorName,
			"catatan_hapus":   catatan,
			"updated_at":      now,
		}
		if err := tx.Unscoped().Model(&domain.ProkerV3{}).Where("id = ?", matrix.ID).Updates(updates).Error; err != nil {
			return err
		}

		fromState := strings.TrimSpace(matrix.Status)
		if fromState == "" || strings.EqualFold(fromState, "draft") {
			fromState = "draf"
		}
		mpIDInt := int(matrix.ID)
		historyEntry := domain.HistoryState{
			UUID:           uuid.New(),
			IdMatrikProker: &mpIDInt,
			EntityType:     "proker",
			EntityUUID:     matrix.UUID.String(),
			FromState:      fromState,
			ToState:        "dihapus",
			Role:           role,
			Action:         "dihapus",
			ActorID:        params.ActorID,
			ActorName:      actorName,
			ActorUsername:  actorUsername,
			UserID:         params.ActorID,
			UserName:       actorName,
			Catatan:        catatan,
			CreatedAt:      now,
		}
		return tx.Create(&historyEntry).Error
	})
}

// ------------------------
// DELETE (matrix_proker)
// ------------------------
func (r *ProkerV3Repository) Delete(ctx context.Context, uid uuid.UUID) error {
	return r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var matrix domain.ProkerV3
		if err := tx.Unscoped().Where("uuid = ?", uid).First(&matrix).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return domain.ProkerNotFound()
			}
			return err
		}

		// Find all child aktivitas IDs
		var actIDs []uint
		_ = tx.Table("aktivitasv2").Where("id_matrik_proker = ?", matrix.ID).Pluck("id", &actIDs).Error
		if len(actIDs) > 0 {
			_ = tx.Table("aktivitasv2_timeline_file").Where("id_aktivitasv2 IN (?)", actIDs).Delete(nil).Error
			_ = tx.Table("aktivitasv2_timeline").Where("id_aktivitasv2 IN (?)", actIDs).Delete(nil).Error
			_ = tx.Table("aktivitasv2_rab").Where("id_aktivitasv2 IN (?)", actIDs).Delete(nil).Error
			_ = tx.Table("aktivitasv2").Where("id IN (?)", actIDs).Delete(nil).Error
		}

		// Delete matrix_proker_dokumen
		_ = tx.Unscoped().Where("id_matrik_proker = ?", matrix.ID).Delete(&domain.MatrixProkerDokumen{}).Error

		// Delete matrix_proker_scope
		_ = tx.Unscoped().Where("id_matrix_proker = ?", matrix.ID).Delete(&domain.MatrixProkerScope{}).Error

		// Delete matrix_proker
		return tx.Unscoped().Delete(&matrix).Error
	})
}

// -------------------------------------------------------------
// DOKUMEN & AKTIVITAS OPTIONS
// -------------------------------------------------------------

func (r *ProkerV3Repository) GetAktivitasOptionsByMatrikId(ctx context.Context, matrikID uint) ([]domain.AktivitasDokumenOption, error) {
	var list []domain.AktivitasDokumenOption
	err := r.db.WithContext(ctx).Table("aktivitasv2").
		Select("id, uuid, aktivitas").
		Where("id_matrik_proker = ?", matrikID).
		Order("id ASC").
		Scan(&list).Error
	return list, err
}

// ------------------------
// OPTIONS & TARGET UNPAK
// ------------------------

func (r *ProkerV3Repository) GetOptions(ctx context.Context) (*domain.ProkerOptionsResult, error) {
	// shortcut: 5-minute in-memory cache for static master options; invalidate if master unit/standar/indikator changes need instant visibility
	const optionsCacheTTL = 5 * time.Minute
	r.optionsCacheMu.RLock()
	if r.optionsCache != nil && time.Since(r.optionsCacheAt) < optionsCacheTTL {
		cached := r.optionsCache
		r.optionsCacheMu.RUnlock()
		return cached, nil
	}
	r.optionsCacheMu.RUnlock()

	var units []domain.ProkerUnitOption
	_ = r.db.WithContext(ctx).Table("v_fakultas_unit fu").
		Select(`
			fu.id,
			fu.uuid,
			CASE 
				WHEN LOWER(fu.type) = 'prodi' AND fu.jenjang IS NOT NULL AND fu.jenjang != '' 
				THEN CONCAT(fu.nama_fak_prod_unit, ' (', UPPER(fu.jenjang), ')') 
				ELSE fu.nama_fak_prod_unit 
			END as nama,
			COALESCE(fu.type, '') as type,
			COALESCE(fu.fakultas, '') as fakultas,
			COALESCE(fu.jenjang, '') as jenjang,
			COALESCE(sfu.kode_fakultas, '') as kode_fakultas
		`).
		Joins("LEFT JOIN sijamu_fakultas_unit sfu ON fu.id = sfu.id").
		Order("fu.nama_fak_prod_unit ASC").
		Scan(&units).Error

	for i := range units {
		units[i].Nama = units[i].DisplayNama()
	}

	var tahuns []domain.ProkerTahunOption
	_ = r.db.WithContext(ctx).Table("master_tahun").
		Select("id, uuid, tahun").
		Order("tahun DESC").
		Scan(&tahuns).Error

	var standars []domain.ProkerStandarOption
	_ = r.db.WithContext(ctx).Table("master_standar_renstra").
		Select("id, uuid, nama").
		Order("nama ASC").
		Scan(&standars).Error

	var indikators []domain.ProkerIndikatorOption
	_ = r.db.WithContext(ctx).Table("master_indikator_renstra").
		Select("id, uuid, id_master_standar, indikator, tahun, '' AS target_unpak, '' AS target_unit").
		Order("indikator ASC").
		Scan(&indikators).Error

	res := &domain.ProkerOptionsResult{
		Units:      units,
		Tahuns:     tahuns,
		Standars:   standars,
		Indikators: indikators,
	}
	r.optionsCacheMu.Lock()
	r.optionsCache = res
	r.optionsCacheAt = time.Now()
	r.optionsCacheMu.Unlock()
	return res, nil
}

func (r *ProkerV3Repository) GetTargetUnpak(ctx context.Context, tahun, indikatorParam, unitParam string) (*domain.TargetUnpakResult, error) {
	type TemplateRow struct {
		ID        int    `gorm:"column:id"`
		Target    string `gorm:"column:target"`
		TargetMin string `gorm:"column:target_min"`
		TargetMax string `gorm:"column:target_max"`
		Satuan    string `gorm:"column:satuan"`
	}

	formatTargetRow := func(t TemplateRow) string {
		var targetVal string
		target := strings.TrimSpace(t.Target)
		min := strings.TrimSpace(t.TargetMin)
		max := strings.TrimSpace(t.TargetMax)
		satuan := strings.TrimSpace(t.Satuan)

		if target != "" {
			targetVal = target
		} else if min != "" && max != "" {
			targetVal = fmt.Sprintf("%s - %s", min, max)
		} else if min != "" {
			targetVal = fmt.Sprintf(">= %s", min)
		} else if max != "" {
			targetVal = fmt.Sprintf("<= %s", max)
		}

		if targetVal != "" && satuan != "" {
			return fmt.Sprintf("%s %s", targetVal, satuan)
		}
		return targetVal
	}

	if indikatorParam == "" {
		return &domain.TargetUnpakResult{
			Found:       false,
			Target:      "-",
			TargetMin:   "",
			TargetMax:   "",
			Satuan:      "",
			TargetUnpak: "-",
		}, nil
	}

	indikatorID, err := strconv.Atoi(indikatorParam)
	if err != nil {
		var indRow struct{ ID int }
		if err := r.db.WithContext(ctx).Table("master_indikator_renstra").Select("id").Where("uuid = ?", indikatorParam).Take(&indRow).Error; err == nil {
			indikatorID = indRow.ID
		}
	}

	var unitID int
	if unitParam != "" {
		if id, err := strconv.Atoi(unitParam); err == nil {
			unitID = id
		} else {
			var uRow struct{ ID int }
			if err := r.db.WithContext(ctx).Table("v_fakultas_unit").Select("id").Where("uuid = ?", unitParam).Take(&uRow).Error; err == nil {
				unitID = uRow.ID
			}
		}
	}

	candidateIDs := []int{indikatorID}
	var masterTargetUnit string
	if indikatorID > 0 {
		var indRow struct {
			Indikator string `gorm:"column:indikator"`
		}
		if err := r.db.WithContext(ctx).Table("master_indikator_renstra").
			Select("indikator").
			Where("id = ?", indikatorID).
			First(&indRow).Error; err == nil {
			if indRow.Indikator != "" {
				var sameIDs []int
				_ = r.db.WithContext(ctx).Table("master_indikator_renstra").Where("indikator = ?", indRow.Indikator).Pluck("id", &sameIDs).Error
				for _, sid := range sameIDs {
					if sid != indikatorID {
						candidateIDs = append(candidateIDs, sid)
					}
				}
			}
		}
	}

	var tpl TemplateRow
	found := false

	if tahun != "" && unitID > 0 && len(candidateIDs) > 0 {
		if err := r.db.WithContext(ctx).Table("template_renstra").
			Where("indikator IN ? AND fakultas_unit = ? AND tahun = ?", candidateIDs, unitID, tahun).
			Order("id DESC").First(&tpl).Error; err == nil {
			if formatTargetRow(tpl) != "" {
				found = true
			}
		}
	}

	if !found && unitID > 0 && len(candidateIDs) > 0 {
		if err := r.db.WithContext(ctx).Table("template_renstra").
			Where("indikator IN ? AND fakultas_unit = ?", candidateIDs, unitID).
			Order("tahun DESC, id DESC").First(&tpl).Error; err == nil {
			if formatTargetRow(tpl) != "" {
				found = true
			}
		}
	}

	if !found && tahun != "" && len(candidateIDs) > 0 {
		if err := r.db.WithContext(ctx).Table("template_renstra").
			Where("indikator IN ? AND tahun = ?", candidateIDs, tahun).
			Order("id DESC").First(&tpl).Error; err == nil {
			if formatTargetRow(tpl) != "" {
				found = true
			}
		}
	}

	if !found && len(candidateIDs) > 0 {
		if err := r.db.WithContext(ctx).Table("template_renstra").
			Where("indikator IN ?", candidateIDs).
			Order("tahun DESC, id DESC").First(&tpl).Error; err == nil {
			if formatTargetRow(tpl) != "" {
				found = true
			}
		}
	}

	formatted := formatTargetRow(tpl)
	if formatted == "" {
		formatted = "-"
	}

	return &domain.TargetUnpakResult{
		Found:       found,
		Target:      tpl.Target,
		TargetMin:   tpl.TargetMin,
		TargetMax:   tpl.TargetMax,
		Satuan:      tpl.Satuan,
		TargetUnpak: formatted,
		TargetUnit:  masterTargetUnit,
	}, nil
}

// ------------------------
// DOKUMEN CRUD
// ------------------------

func (r *ProkerV3Repository) GetDokumenByMatrikId(ctx context.Context, matrikID uint) ([]domain.MatrixProkerDokumen, error) {
	var docs []domain.MatrixProkerDokumen
	err := r.db.WithContext(ctx).Unscoped().Where("id_matrik_proker = ?", matrikID).Order("id DESC").Find(&docs).Error
	return docs, err
}

func (r *ProkerV3Repository) GetDokumenByUuid(ctx context.Context, uid uuid.UUID) (*domain.MatrixProkerDokumen, error) {
	var doc domain.MatrixProkerDokumen
	err := r.db.WithContext(ctx).Unscoped().Where("uuid = ?", uid).First(&doc).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &doc, nil
}

func (r *ProkerV3Repository) CreateDokumen(ctx context.Context, doc *domain.MatrixProkerDokumen) error {
	if doc.UUID == uuid.Nil {
		doc.UUID = uuid.New()
	}
	return r.db.WithContext(ctx).Create(doc).Error
}

func (r *ProkerV3Repository) DeleteDokumen(ctx context.Context, uid uuid.UUID) error {
	var doc domain.MatrixProkerDokumen
	if err := r.db.WithContext(ctx).Unscoped().Where("uuid = ?", uid).First(&doc).Error; err != nil {
		return err
	}
	filePath := doc.File
	if err := r.db.WithContext(ctx).Unscoped().Delete(&doc).Error; err != nil {
		return err
	}
	if filePath != "" {
		_ = os.Remove(filePath)
	}
	return nil
}

func (r *ProkerV3Repository) EnsureDokumenVerifikasiColumns(ctx context.Context) error {
	migrator := r.db.WithContext(ctx).Migrator()
	if !migrator.HasTable(&domain.MatrixProkerDokumen{}) {
		return nil
	}

	addedAny := false
	for _, field := range []string{
		"StatusVerifikasiFakultas",
		"CatatanTolakFakultas",
		"StatusVerifikasiAdmin",
		"CatatanTolakAdmin",
	} {
		if !migrator.HasColumn(&domain.MatrixProkerDokumen{}, field) {
			if err := migrator.AddColumn(&domain.MatrixProkerDokumen{}, field); err != nil {
				return err
			}
			addedAny = true
		}
	}

	// Backfill status lama ke kolom terpisah agar data historis langsung konsisten
	if addedAny {
		_ = r.db.WithContext(ctx).Exec(`
			UPDATE matrix_proker_dokumen
			SET status_verifikasi_admin = 'terverifikasi'
			WHERE status_verifikasi = 'terverifikasi'
			  AND (status_verifikasi_admin IS NULL OR status_verifikasi_admin = '' OR status_verifikasi_admin = 'belum_terverifikasi')
		`).Error
		_ = r.db.WithContext(ctx).Exec(`
			UPDATE matrix_proker_dokumen
			SET status_verifikasi_fakultas = 'terverifikasi'
			WHERE status_verifikasi = 'terverifikasi_fakultas'
			  AND (status_verifikasi_fakultas IS NULL OR status_verifikasi_fakultas = '' OR status_verifikasi_fakultas = 'belum_terverifikasi')
		`).Error
		_ = r.db.WithContext(ctx).Exec(`
			UPDATE matrix_proker_dokumen mpd
			JOIN matrix_proker mp ON mp.id = mpd.id_matrik_proker
			JOIN v_fakultas_unit fu ON fu.id = mp.id_fakultas_unit
			SET mpd.status_verifikasi_fakultas = 'terverifikasi'
			WHERE mpd.status_verifikasi = 'terverifikasi'
			  AND LOWER(TRIM(COALESCE(fu.type, ''))) = 'prodi'
			  AND (mpd.status_verifikasi_fakultas IS NULL OR mpd.status_verifikasi_fakultas = '' OR mpd.status_verifikasi_fakultas = 'belum_terverifikasi')
		`).Error
	}

	return nil
}

func (r *ProkerV3Repository) UpdateVerifikasiDokumen(ctx context.Context, uid uuid.UUID, update domain.DokumenVerifikasiUpdate) (*domain.MatrixProkerDokumen, error) {
	var doc domain.MatrixProkerDokumen
	if err := r.db.WithContext(ctx).Where("uuid = ?", uid).First(&doc).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.DokumenNotFound()
		}
		return nil, err
	}

	status := strings.TrimSpace(update.StatusVerifikasi)
	if status == "" {
		status = "terverifikasi"
	}
	doc.StatusVerifikasi = status
	doc.CatatanPenolakan = strings.TrimSpace(update.CatatanPenolakan)

	if update.StatusVerifikasiFakultas != nil {
		doc.StatusVerifikasiFakultas = strings.TrimSpace(*update.StatusVerifikasiFakultas)
	}
	if update.CatatanTolakFakultas != nil {
		doc.CatatanTolakFakultas = strings.TrimSpace(*update.CatatanTolakFakultas)
	}
	if update.StatusVerifikasiAdmin != nil {
		doc.StatusVerifikasiAdmin = strings.TrimSpace(*update.StatusVerifikasiAdmin)
	}
	if update.CatatanTolakAdmin != nil {
		doc.CatatanTolakAdmin = strings.TrimSpace(*update.CatatanTolakAdmin)
	}
	doc.UpdatedAt = time.Now()

	if err := r.db.WithContext(ctx).Save(&doc).Error; err != nil {
		return nil, err
	}
	return &doc, nil
}

func (r *ProkerV3Repository) GetDokumenUnitContextByUuid(ctx context.Context, uid uuid.UUID) (*domain.DokumenUnitContext, error) {
	var doc domain.MatrixProkerDokumen
	if err := r.db.WithContext(ctx).Where("uuid = ?", uid).First(&doc).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.DokumenNotFound()
		}
		return nil, err
	}

	var unitInfo struct {
		IdFakultasUnit   *int   `gorm:"column:id_fakultas_unit"`
		TypeFakultasUnit string `gorm:"column:type_fakultas_unit"`
		ParentFakultas   string `gorm:"column:parent_fakultas"`
		NamaFakultasUnit string `gorm:"column:nama_fak_prod_unit"`
		UuidFakultasUnit string `gorm:"column:uuid_fakultas_unit"`
	}
	if err := r.db.WithContext(ctx).
		Table("matrix_proker mp").
		Select(`
			mp.id_fakultas_unit,
			COALESCE(fu.type, '') as type_fakultas_unit,
			COALESCE(fu.fakultas, '') as parent_fakultas,
			COALESCE(fu.nama_fak_prod_unit, '') as nama_fak_prod_unit,
			COALESCE(fu.uuid, '') as uuid_fakultas_unit
		`).
		Joins("LEFT JOIN v_fakultas_unit fu ON fu.id = mp.id_fakultas_unit").
		Where("mp.id = ?", doc.IdMatrikProker).
		First(&unitInfo).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, domain.DokumenProkerNotFound()
		}
		return nil, err
	}

	return &domain.DokumenUnitContext{
		Dokumen:          doc,
		IdFakultasUnit:   unitInfo.IdFakultasUnit,
		TypeFakultasUnit: unitInfo.TypeFakultasUnit,
		ParentFakultas:   unitInfo.ParentFakultas,
		NamaFakultasUnit: unitInfo.NamaFakultasUnit,
		UuidFakultasUnit: unitInfo.UuidFakultasUnit,
	}, nil
}

func (r *ProkerV3Repository) IsUnitUnderAssignedFaculties(ctx context.Context, itemUnitID *int, itemUnitUUID string, assignedUnitIDs []uint) (bool, error) {
	if len(assignedUnitIDs) == 0 {
		return false, nil
	}

	var matchCount int64
	var q *gorm.DB
	if itemUnitID != nil && *itemUnitID > 0 {
		q = r.db.WithContext(ctx).Table("v_fakultas_unit fu").
			Where("fu.id = ? AND (fu.id IN (?) OR (fu.fakultas IS NOT NULL AND fu.fakultas != '' AND LOWER(TRIM(fu.fakultas)) IN (SELECT LOWER(TRIM(COALESCE(nama_fak_prod_unit, ''))) FROM v_fakultas_unit WHERE id IN (?) AND type = 'fakultas')))", *itemUnitID, assignedUnitIDs, assignedUnitIDs)
	} else if strings.TrimSpace(itemUnitUUID) != "" {
		q = r.db.WithContext(ctx).Table("v_fakultas_unit fu").
			Where("fu.uuid = ? AND (fu.id IN (?) OR (fu.fakultas IS NOT NULL AND fu.fakultas != '' AND LOWER(TRIM(fu.fakultas)) IN (SELECT LOWER(TRIM(COALESCE(nama_fak_prod_unit, ''))) FROM v_fakultas_unit WHERE id IN (?) AND type = 'fakultas')))", strings.TrimSpace(itemUnitUUID), assignedUnitIDs, assignedUnitIDs)
	}
	if q == nil {
		return false, nil
	}
	if err := q.Count(&matchCount).Error; err != nil {
		return false, err
	}
	return matchCount > 0, nil
}

// ------------------------
// HISTORY STATE & STATUS
// ------------------------

func (r *ProkerV3Repository) RecordHistoryState(ctx context.Context, h *domain.HistoryState) error {
	if h.EntityUUID == "" || h.ToState == "" {
		return nil
	}
	if h.UUID == uuid.Nil {
		h.UUID = uuid.New()
	}
	if h.CreatedAt.IsZero() {
		h.CreatedAt = time.Now()
	}
	return r.db.WithContext(ctx).Create(h).Error
}

func (r *ProkerV3Repository) GetHistoryState(ctx context.Context, rawUuid string) ([]domain.HistoryState, error) {
	var mp domain.ProkerV3
	_ = r.db.WithContext(ctx).Unscoped().Where("uuid = ?", rawUuid).First(&mp).Error
	var act struct {
		ID               uint
		IdMatrikProker   *uint64   `gorm:"column:id_matrik_proker"`
		Status           string    `gorm:"column:status"`
		StatusLpm        string    `gorm:"column:status_lpm"`
		StatusUpml       string    `gorm:"column:status_upml"`
		StatusUpmf       string    `gorm:"column:status_upmf"`
		StatusUpms       string    `gorm:"column:status_upms"`
		CreatedAt        time.Time `gorm:"column:created_at"`
		CatatanEvaluator string    `gorm:"column:catatan_evaluator"`
	}
	if mp.ID == 0 {
		_ = r.db.WithContext(ctx).Table("aktivitasv2").Where("uuid = ?", rawUuid).First(&act).Error
	}

	var history []domain.HistoryState
	q := r.db.WithContext(ctx).Model(&domain.HistoryState{})
	if mp.ID > 0 {
		q = q.Where("entity_uuid = ? OR id_matrik_proker = ?", rawUuid, mp.ID)
	} else if act.ID > 0 {
		if act.IdMatrikProker != nil {
			q = q.Where("entity_uuid = ? OR id_aktivitas = ? OR id_matrik_proker = ?", rawUuid, act.ID, *act.IdMatrikProker)
		} else {
			q = q.Where("entity_uuid = ? OR id_aktivitas = ?", rawUuid, act.ID)
		}
	} else {
		q = q.Where("entity_uuid = ?", rawUuid)
	}
	_ = q.Order("created_at ASC, id ASC").Find(&history).Error

	if len(history) == 0 {
		currentStatus := "draft"
		currentStatusVerifikator := "draft"
		currentStatusAnggaran := "menunggu_verifikator"
		createdAt := time.Now()
		catatan := ""

		if mp.ID > 0 {
			currentStatus = mp.Status
			currentStatusVerifikator = mp.StatusVerifikator
			currentStatusAnggaran = mp.StatusAnggaran
			createdAt = mp.CreatedAt
			catatan = mp.CatatanPenolakan
			if catatan == "" {
				catatan = mp.CatatanAnggaran
			}
			if catatan == "" {
				catatan = mp.CatatanVerifikator
			}
		} else if act.ID > 0 {
			currentStatus = act.Status
			if act.StatusLpm == "disetujui" {
				currentStatusVerifikator = "terima_verifikator"
			} else if act.StatusLpm == "ditolak" || act.StatusUpml == "ditolak" || act.StatusUpmf == "ditolak" || act.StatusUpms == "ditolak" {
				currentStatusVerifikator = "ditolak"
			} else {
				currentStatusVerifikator = "menunggu"
			}
			if act.IdMatrikProker != nil {
				var parentMp struct {
					StatusAnggaran  string `gorm:"column:status_anggaran"`
					CatatanAnggaran string `gorm:"column:catatan_anggaran"`
				}
				_ = r.db.WithContext(ctx).Table("matrix_proker").Where("id = ?", *act.IdMatrikProker).Select("status_anggaran, catatan_anggaran").Scan(&parentMp).Error
				currentStatusAnggaran = parentMp.StatusAnggaran
				catatan = parentMp.CatatanAnggaran
			}
			createdAt = act.CreatedAt
			if act.CatatanEvaluator != "" {
				catatan = act.CatatanEvaluator
			}
		}

		if currentStatus != "draft" && currentStatus != "" {
			history = append(history, domain.HistoryState{
				UUID:          uuid.New(),
				EntityUUID:    rawUuid,
				FromState:     "draf",
				ToState:       "diajukan",
				Role:          "auditee",
				Action:        "diajukan",
				ActorName:     "Unit Pengusul",
				ActorUsername: "pengusul",
				UserName:      "Unit Pengusul",
				Catatan:       "Pengajuan program kerja untuk diverifikasi",
				CreatedAt:     createdAt.Add(1 * time.Hour),
			})
		}

		if strings.Contains(currentStatusVerifikator, "tolak") || (strings.Contains(currentStatus, "tolak") && currentStatusAnggaran != "ditolak") {
			history = append(history, domain.HistoryState{
				UUID:          uuid.New(),
				EntityUUID:    rawUuid,
				FromState:     "diajukan",
				ToState:       "ditolak verifikator",
				Role:          "upml",
				Action:        "ditolak verifikator",
				ActorName:     "Verifikator UPM",
				ActorUsername: "verifikator",
				UserName:      "Verifikator UPM",
				Catatan:       catatan,
				CreatedAt:     createdAt.Add(2 * time.Hour),
			})
		} else if currentStatusVerifikator == "terima_verifikator" || currentStatusVerifikator == "disetujui" ||
			strings.Contains(currentStatus, "diverifikasi") || currentStatus == "disetujui" || currentStatus == "terima_anggaran" ||
			currentStatusAnggaran == "ditolak" || strings.Contains(currentStatusAnggaran, "tolak") {
			history = append(history, domain.HistoryState{
				UUID:          uuid.New(),
				EntityUUID:    rawUuid,
				FromState:     "diajukan",
				ToState:       "terima verifikator",
				Role:          "upml",
				Action:        "terima verifikator",
				ActorName:     "Verifikator UPM",
				ActorUsername: "verifikator",
				UserName:      "Verifikator UPM",
				Catatan:       "Diverifikasi dan disetujui oleh verifikator UPM",
				CreatedAt:     createdAt.Add(2 * time.Hour),
			})
		}

		if currentStatusAnggaran == "terima_anggaran" || currentStatus == "terima_anggaran" {
			history = append(history, domain.HistoryState{
				UUID:          uuid.New(),
				EntityUUID:    rawUuid,
				FromState:     "terima verifikator",
				ToState:       "terima anggaran",
				Role:          "anggaran",
				Action:        "terima anggaran",
				ActorName:     "Bagian Anggaran",
				ActorUsername: "anggaran",
				UserName:      "Bagian Anggaran",
				Catatan:       "Alokasi anggaran disetujui",
				CreatedAt:     createdAt.Add(3 * time.Hour),
			})
		} else if strings.Contains(currentStatusAnggaran, "tolak") {
			history = append(history, domain.HistoryState{
				UUID:          uuid.New(),
				EntityUUID:    rawUuid,
				FromState:     "terima verifikator",
				ToState:       "ditolak anggaran",
				Role:          "anggaran",
				Action:        "ditolak anggaran",
				ActorName:     "Bagian Anggaran",
				ActorUsername: "anggaran",
				UserName:      "Bagian Anggaran",
				Catatan:       catatan,
				CreatedAt:     createdAt.Add(3 * time.Hour),
			})
		}

		if mp.ID > 0 && mp.DeletedAt.Valid {
			delActor := strings.TrimSpace(mp.DeletedByName)
			if delActor == "" {
				delActor = "Unit Pengusul"
			}
			fromSt := strings.TrimSpace(currentStatus)
			if fromSt == "" || strings.EqualFold(fromSt, "draft") {
				fromSt = "draf"
			}
			history = append(history, domain.HistoryState{
				UUID:          uuid.New(),
				EntityUUID:    rawUuid,
				FromState:     fromSt,
				ToState:       "dihapus",
				Role:          "user",
				Action:        "dihapus",
				ActorID:       mp.DeletedBy,
				ActorName:     delActor,
				ActorUsername: delActor,
				UserID:        mp.DeletedBy,
				UserName:      delActor,
				Catatan:       mp.CatatanHapus,
				CreatedAt:     mp.DeletedAt.Time,
			})
		}
	} else {
		for i := range history {
			if history[i].UserName == "" && history[i].ActorName != "" {
				history[i].UserName = history[i].ActorName
			}
			if history[i].ActorName == "" && history[i].UserName != "" {
				history[i].ActorName = history[i].UserName
			}
		}

		hasInitialDraft := false
		for _, h := range history {
			if strings.EqualFold(h.ToState, "draf") || strings.EqualFold(h.Action, "draf") {
				hasInitialDraft = true
				break
			}
		}
		if !hasInitialDraft {
			history = append([]domain.HistoryState{}, history...)
		}
	}
	return history, nil
}

func (r *ProkerV3Repository) UpdateStatus(ctx context.Context, req domain.UpdateStatusRequest) (*domain.UpdateStatusResult, error) {
	parsedUuid, err := uuid.Parse(req.UUID)
	if err != nil {
		return nil, errors.New("Invalid UUID")
	}

	newStatus := strings.ToLower(strings.TrimSpace(req.Status))
	if newStatus == "" {
		return nil, errors.New("Status tidak boleh kosong")
	}

	catatanPenolakan := strings.TrimSpace(req.CatatanPenolakan)
	level := strings.ToLower(strings.TrimSpace(req.Level))
	if level == "fakultas" {
		level = "upmf"
	}
	isVerifier := level == "upml" || level == "upmf" || level == "upms" || level == "admin" || level == "evaluator"
	isAnggaran := level == "anggaran" || level == "keuangan" || level == "admin"

	userName := req.UserName
	if userName == "" {
		userName = strings.ToUpper(level)
	}

	var mp domain.ProkerV3
	if errMp := r.db.WithContext(ctx).Where("uuid = ?", parsedUuid).First(&mp).Error; errMp != nil {
		// Fallback: jika parsedUuid adalah UUID mata_programv2, cari matrix_proker untuk unit terkait
		var prog struct {
			ID int `gorm:"column:id"`
		}
		if errProg := r.db.WithContext(ctx).Table("mata_programv2").Select("id").Where("uuid = ? AND deleted_at IS NULL", parsedUuid).First(&prog).Error; errProg == nil && prog.ID > 0 {
			fuRaw := strings.TrimSpace(req.UserFU)
			if fuRaw == "" {
				if activeUnitVal := ctx.Value("active_unit"); activeUnitVal != nil {
					if fuStr, ok := activeUnitVal.(string); ok {
						fuRaw = strings.TrimSpace(fuStr)
					} else if fuInt, ok := activeUnitVal.(int); ok && fuInt > 0 {
						fuRaw = strconv.Itoa(fuInt)
					}
				}
			}

			var resolvedFuID int
			if fuRaw != "" {
				if id, errConv := strconv.Atoi(fuRaw); errConv == nil && id > 0 {
					resolvedFuID = id
				} else {
					_ = r.db.WithContext(ctx).Table("v_fakultas_unit").Select("id").Where("uuid = ?", fuRaw).Take(&resolvedFuID).Error
				}
			}

			q := r.db.WithContext(ctx).Where("id_mata_program = ? AND deleted_at IS NULL", prog.ID)
			if resolvedFuID > 0 {
				q = q.Where("id_fakultas_unit = ?", resolvedFuID)
			}
			if errMp2 := q.Order("id DESC").First(&mp).Error; errMp2 != nil {
				if errors.Is(errMp2, gorm.ErrRecordNotFound) {
					return nil, domain.AktivitasKosong()
				}
				return nil, errMp2
			}
		} else {
			return nil, domain.ProkerNotFound()
		}
	}

	if !isVerifier && !isAnggaran && level != "admin" {
		if newStatus != "draft" && newStatus != "diajukan" && newStatus != "revisi" {
			return nil, errors.New("Sebagai auditee, status hanya boleh Draf, Diajukan, atau Revisi")
		}
	}

	if newStatus == "diajukan" {
		var actCount int64
		if err := r.db.WithContext(ctx).Table("aktivitasv2").
			Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0", mp.ID).
			Count(&actCount).Error; err == nil && actCount == 0 {
			return nil, domain.AktivitasKosong()
		}
	}

	// Validasi Jadwal Proker V3 ketika mengajukan program kerja
	if newStatus == "diajukan" && level != "admin" {
		var prokerYear string
		if mp.IdMataProgram != nil {
			var mt struct {
				Tahun string `gorm:"column:tahun"`
			}
			_ = r.db.WithContext(ctx).Table("mata_programv2 prog").
				Select("COALESCE(mt.tahun, '') as tahun").
				Joins("LEFT JOIN master_tahun mt ON prog.id_master_tahun = mt.id").
				Where("prog.id = ?", *mp.IdMataProgram).
				First(&mt).Error
			prokerYear = mt.Tahun
		}

		if prokerYear != "" {
			var jw domain.JadwalProkerV3
			foundSchedule := false

			// 1. Cek jadwal spesifik unit
			if mp.IdFakultasUnit != nil && *mp.IdFakultasUnit > 0 {
				if errJw := r.db.WithContext(ctx).
					Where("tahun = ? AND id_fakultas_unit = ?", prokerYear, *mp.IdFakultasUnit).
					Order("id DESC").First(&jw).Error; errJw == nil {
					foundSchedule = true
				} else {
					// Jika unit adalah prodi, cek jadwal parent fakultas
					var fu struct {
						Type     string
						Fakultas string
					}
					if errFu := r.db.WithContext(ctx).Table("v_fakultas_unit").
						Select("type, fakultas").Where("id = ?", *mp.IdFakultasUnit).Take(&fu).Error; errFu == nil {
						if strings.EqualFold(fu.Type, "prodi") && fu.Fakultas != "" {
							var parentFu struct{ ID uint64 }
							if errP := r.db.WithContext(ctx).Table("v_fakultas_unit").
								Select("id").
								Where("LOWER(TRIM(nama_fak_prod_unit)) = ? AND LOWER(type) = 'fakultas'", strings.ToLower(strings.TrimSpace(fu.Fakultas))).
								Take(&parentFu).Error; errP == nil {
								if errJwP := r.db.WithContext(ctx).
									Where("tahun = ? AND id_fakultas_unit = ?", prokerYear, parentFu.ID).
									Order("id DESC").First(&jw).Error; errJwP == nil {
									foundSchedule = true
								}
							}
						}
					}
				}
			}

			// 2. Fallback ke jadwal global (semua unit)
			if !foundSchedule {
				if errJw := r.db.WithContext(ctx).
					Where("tahun = ? AND (id_fakultas_unit IS NULL OR id_fakultas_unit = 0)", prokerYear).
					Order("id DESC").First(&jw).Error; errJw == nil {
					foundSchedule = true
				}
			}

			if foundSchedule {
				now := time.Now()
				startOfDay := time.Date(jw.TanggalMulai.Year(), jw.TanggalMulai.Month(), jw.TanggalMulai.Day(), 0, 0, 0, 0, jw.TanggalMulai.Location())
				endOfDay := time.Date(jw.TanggalAkhir.Year(), jw.TanggalAkhir.Month(), jw.TanggalAkhir.Day(), 23, 59, 59, 999999999, jw.TanggalAkhir.Location())

				if now.Before(startOfDay) {
					return nil, fmt.Errorf("Pengajuan program kerja tahun %s belum dibuka. Jadwal pengajuan: %s s/d %s", prokerYear, formatTanggalIndo(jw.TanggalMulai), formatTanggalIndo(jw.TanggalAkhir))
				}
				if now.After(endOfDay) {
					return nil, fmt.Errorf("Pengajuan program kerja tahun %s telah ditutup pada %s", prokerYear, formatTanggalIndo(jw.TanggalAkhir))
				}
			}
		}
	}

	if isAnggaran && !isVerifier && level != "admin" {
		var terimaCount int64
		_ = r.db.WithContext(ctx).Table("aktivitasv2").
			Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0 AND status_verifikator IN ('diterima', 'disetujui')", mp.ID).
			Count(&terimaCount).Error
		if terimaCount == 0 && newStatus != "draft" && newStatus != "draf" && newStatus != "revisi" {
			return nil, errors.New("Program kerja belum memiliki aktivitas yang disetujui oleh evaluator")
		}
	}

	updatesMp := map[string]interface{}{
		"updated_at": time.Now(),
	}
	var toStateHistory string
	var fromStateHistory string

	if (level == "anggaran" || level == "keuangan") && !isVerifier {
		if newStatus == "draft" || newStatus == "draf" {
			updatesMp["status_anggaran"] = "draft"
			updatesMp["status"] = "draft"
			fromStateHistory = "terima verifikator"
			toStateHistory = "draf anggaran"
		} else if newStatus == "revisi" || strings.Contains(newStatus, "tolak") {
			updatesMp["status_anggaran"] = "ditolak"
			updatesMp["status"] = "revisi"
			if catatanPenolakan != "" {
				updatesMp["catatan_anggaran"] = catatanPenolakan
				updatesMp["catatan_penolakan"] = catatanPenolakan
			}
			fromStateHistory = "terima verifikator"
			toStateHistory = "revisi anggaran"
		} else {
			updatesMp["status_anggaran"] = "terima_anggaran"
			updatesMp["catatan_anggaran"] = ""
			updatesMp["status"] = "terima_anggaran"
			fromStateHistory = "terima verifikator"
			toStateHistory = "terima anggaran"

			now := time.Now()
			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0 AND terima_anggaran_at IS NULL AND (status_verifikator IN ('diterima', 'disetujui') OR status_evaluator IN ('disetujui', 'diterima'))", mp.ID).
				Updates(map[string]interface{}{
					"terima_anggaran_at": now,
					"updated_at":         now,
				}).Error
		}
	} else if isVerifier && level != "admin" {
		fromStateHistory = mp.Status
		if fromStateHistory == "" {
			fromStateHistory = "diajukan"
		}
		if strings.Contains(newStatus, "tolak") {
			updatesMp["status_anggaran"] = "dibatalkan"
			updatesMp["status"] = "ditolak"
			updatesMp["catatan_penolakan"] = catatanPenolakan

			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0", mp.ID).
				Updates(map[string]interface{}{
					"status_verifikator": "ditolak",
					"catatan_evaluator":  catatanPenolakan,
					"updated_at":         time.Now(),
				}).Error
			toStateHistory = "ditolak verifikator"
		} else if newStatus == "revisi" || strings.Contains(newStatus, "revisi") {
			updatesMp["status_anggaran"] = "menunggu_verifikator"
			updatesMp["status"] = "revisi"
			updatesMp["catatan_penolakan"] = catatanPenolakan

			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0 AND COALESCE(status_verifikator, '') NOT IN ('diterima', 'disetujui')", mp.ID).
				Updates(map[string]interface{}{
					"status_verifikator": "ditolak",
					"catatan_evaluator":  catatanPenolakan,
					"updated_at":         time.Now(),
				}).Error
			toStateHistory = "revisi verifikator"
		} else if newStatus == "draft" || newStatus == "draf" {
			updatesMp["status_anggaran"] = "menunggu_verifikator"
			updatesMp["status"] = "draft"
			updatesMp["catatan_penolakan"] = catatanPenolakan

			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0 AND COALESCE(status_verifikator, '') NOT IN ('diterima', 'disetujui')", mp.ID).
				Updates(map[string]interface{}{
					"status_verifikator": "draft",
					"updated_at":         time.Now(),
				}).Error
			toStateHistory = "draf verifikator"
		} else {
			updatesMp["status_anggaran"] = "menunggu_anggaran"
			updatesMp["status"] = newStatus

			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0", mp.ID).
				Updates(map[string]interface{}{
					"status_evaluator":   "disetujui",
					"status_verifikator": "diterima",
					"catatan_evaluator":  "",
					"updated_at":         time.Now(),
				}).Error
			toStateHistory = "terima verifikator"

			if level == "upml" {
				updatesMp["verified_upml_at"] = time.Now()
			} else if level == "upmf" {
				updatesMp["verified_upmf_at"] = time.Now()
			} else if level == "upms" || level == "evaluator" {
				updatesMp["verified_upms_at"] = time.Now()
			}
		}
	} else {
		if newStatus == "diajukan" {
			updatesMp["status_anggaran"] = "menunggu_verifikator"
			updatesMp["status"] = "diajukan"
			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0 AND COALESCE(status_verifikator, '') NOT IN ('diterima', 'disetujui')", mp.ID).
				Updates(map[string]interface{}{
					"status_evaluator":   "menunggu",
					"status_verifikator": "diajukan",
					"status_upms":        "menunggu",
					"status_upmf":        "menunggu",
					"status_upml":        "menunggu",
					"status_lpm":         "menunggu",
					"updated_at":         time.Now(),
				}).Error
			fromStateHistory = mp.Status
			if fromStateHistory == "" {
				fromStateHistory = "draf"
			}
			toStateHistory = "diajukan"
		} else if newStatus == "draft" {
			updatesMp["status_anggaran"] = "menunggu_verifikator"
			updatesMp["status"] = "draft"
			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0 AND COALESCE(status_verifikator, '') NOT IN ('diterima', 'disetujui')", mp.ID).
				Updates(map[string]interface{}{
					"status_evaluator":   "draft",
					"status_verifikator": "draft",
					"status_upms":        "draft",
					"status_upmf":        "draft",
					"status_upml":        "draft",
					"status_lpm":         "draft",
					"updated_at":         time.Now(),
				}).Error
			fromStateHistory = "diajukan"
			toStateHistory = "draf"
		} else if newStatus == "revisi" {
			fromStateHistory = mp.Status
			if fromStateHistory == "" {
				fromStateHistory = "diajukan"
			}
			updatesMp["status_anggaran"] = "menunggu_verifikator"
			updatesMp["status"] = "revisi"
			if catatanPenolakan != "" {
				updatesMp["catatan_penolakan"] = catatanPenolakan
			}
			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0 AND COALESCE(status_verifikator, '') NOT IN ('diterima', 'disetujui')", mp.ID).
				Updates(map[string]interface{}{
					"status_verifikator": "ditolak",
					"catatan_evaluator":  catatanPenolakan,
					"updated_at":         time.Now(),
				}).Error
			toStateHistory = "revisi"
		} else if newStatus == "terima_anggaran" {
			updatesMp["status_anggaran"] = "terima_anggaran"
			updatesMp["status"] = "terima_anggaran"
			fromStateHistory = "terima verifikator"
			toStateHistory = "terima anggaran"

			now := time.Now()
			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0 AND terima_anggaran_at IS NULL AND (status_verifikator IN ('diterima', 'disetujui') OR status_evaluator IN ('disetujui', 'diterima'))", mp.ID).
				Updates(map[string]interface{}{
					"terima_anggaran_at": now,
					"updated_at":         now,
				}).Error
		} else if strings.Contains(newStatus, "diverifikasi") || newStatus == "disetujui" {
			updatesMp["status_anggaran"] = "menunggu_anggaran"
			updatesMp["status"] = newStatus
			_ = r.db.WithContext(ctx).Table("aktivitasv2").
				Where("id_matrik_proker = ? AND COALESCE(is_batal, 0) = 0", mp.ID).
				Updates(map[string]interface{}{
					"status_verifikator": "diterima",
					"catatan_evaluator":  "",
					"updated_at":         time.Now(),
				}).Error
			fromStateHistory = "diajukan"
			toStateHistory = "terima verifikator"
		} else {
			updatesMp["status"] = newStatus
			toStateHistory = newStatus
		}
	}

	if err := r.db.WithContext(ctx).Model(&domain.ProkerV3{}).Where("id = ?", mp.ID).Updates(updatesMp).Error; err != nil {
		return nil, err
	}

	if newStatus == "diajukan" || newStatus == "draft" {
		if syncedStatus, _, errSync := commoninfra.SyncMatrixProkerStatus(ctx, r.db, mp.ID); errSync == nil && syncedStatus != "" {
			newStatus = syncedStatus
		}
	}

	actorID, actorName, actorUsername := commoninfra.ResolveHistoryActor(
		ctx, r.db, req.UserID, req.ActorUUID, req.UserName, req.ActorUsername,
	)

	mpIDInt := int(mp.ID)
	_ = r.RecordHistoryState(ctx, &domain.HistoryState{
		UUID:           uuid.New(),
		IdMatrikProker: &mpIDInt,
		EntityType:     "proker",
		EntityUUID:     req.UUID,
		FromState:      fromStateHistory,
		ToState:        toStateHistory,
		Role:           level,
		Action:         toStateHistory,
		ActorID:        actorID,
		ActorName:      actorName,
		ActorUsername:  actorUsername,
		UserID:         actorID,
		UserName:       actorName,
		Catatan:        catatanPenolakan,
		CreatedAt:      time.Now(),
	})

	return &domain.UpdateStatusResult{
		Message:          "Status program kerja berhasil diubah",
		Status:           newStatus,
		CatatanPenolakan: catatanPenolakan,
		UUID:             req.UUID,
	}, nil
}

func (r *ProkerV3Repository) EnsureAppSettingsTable(ctx context.Context) error {
	if r.db == nil {
		return nil
	}
	return r.db.WithContext(ctx).Exec(`
		CREATE TABLE IF NOT EXISTS app_settings (
			id bigint(20) unsigned NOT NULL AUTO_INCREMENT,
			setting_key varchar(100) NOT NULL,
			setting_value text DEFAULT NULL,
			updated_by int(11) DEFAULT NULL,
			created_at timestamp NULL DEFAULT current_timestamp(),
			updated_at timestamp NULL DEFAULT current_timestamp() ON UPDATE current_timestamp(),
			PRIMARY KEY (id),
			UNIQUE KEY uk_app_settings_key (setting_key)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci
	`).Error
}

func (r *ProkerV3Repository) GetProkerBatalSettingStatus(ctx context.Context, now time.Time, targetUnitID *int) (*domain.ProkerBatalSettingStatus, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}

	var row domain.AppSetting
	err := r.db.WithContext(ctx).
		Where("setting_key = ?", domain.ProkerBatalAktifTanggalKey).
		Take(&row).Error

	val := ""
	if err == nil && row.SettingValue != nil {
		val = *row.SettingValue
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, err
	}

	status := domain.EvalProkerBatalSettingWithUnit(val, now, targetUnitID)
	if err == nil && !row.UpdatedAt.IsZero() {
		status.UpdatedAt = row.UpdatedAt.Format("2006-01-02 15:04:05")
	}

	if targetUnitID != nil && *targetUnitID > 0 {
		var uUUID string
		_ = r.db.WithContext(ctx).Table("v_fakultas_unit").Select("uuid").Where("id = ?", *targetUnitID).Take(&uUUID).Error
		status.TargetUnitUUID = uUUID
	}

	if len(status.Units) > 0 {
		unitIDs := make([]int, len(status.Units))
		for i, u := range status.Units {
			unitIDs[i] = u.IdFakultasUnit
		}
		var fuRows []struct {
			ID   int    `gorm:"column:id"`
			UUID string `gorm:"column:uuid"`
		}
		if err := r.db.WithContext(ctx).Table("v_fakultas_unit").Select("id, uuid").Where("id IN (?)", unitIDs).Find(&fuRows).Error; err == nil {
			uuidMap := make(map[int]string)
			for _, rRow := range fuRows {
				uuidMap[rRow.ID] = rRow.UUID
			}
			for i := range status.Units {
				status.Units[i].UuidFakultasUnit = uuidMap[status.Units[i].IdFakultasUnit]
			}
		}
	}

	return &status, nil
}

func (r *ProkerV3Repository) GetProkerBatalSettingRaw(ctx context.Context) (string, error) {
	if r.db == nil {
		return "", errors.New("Database tidak tersedia")
	}
	var row domain.AppSetting
	err := r.db.WithContext(ctx).
		Where("setting_key = ?", domain.ProkerBatalAktifTanggalKey).
		Take(&row).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return "", nil
		}
		return "", err
	}
	if row.SettingValue != nil {
		return *row.SettingValue, nil
	}
	return "", nil
}

func (r *ProkerV3Repository) SaveProkerBatalSetting(ctx context.Context, serialized string, updatedBy *int) error {
	if r.db == nil {
		return errors.New("Database tidak tersedia")
	}
	return r.db.WithContext(ctx).Exec(`
		INSERT INTO app_settings (setting_key, setting_value, updated_by, created_at, updated_at)
		VALUES (?, ?, ?, NOW(), NOW())
		ON DUPLICATE KEY UPDATE
			setting_value = VALUES(setting_value),
			updated_by = VALUES(updated_by),
			updated_at = NOW()
	`, domain.ProkerBatalAktifTanggalKey, &serialized, updatedBy).Error
}

func (r *ProkerV3Repository) GetFakultasUnitNamesMap(ctx context.Context, unitIDs []int) (map[int]string, error) {
	namesMap := make(map[int]string)
	if len(unitIDs) == 0 || r.db == nil {
		return namesMap, nil
	}
	var fuRows []struct {
		ID   int    `gorm:"column:id"`
		Nama string `gorm:"column:nama_fak_prod_unit"`
	}
	err := r.db.WithContext(ctx).Table("v_fakultas_unit").
		Where("id IN (?)", unitIDs).
		Select("id, nama_fak_prod_unit").
		Find(&fuRows).Error
	if err != nil {
		return namesMap, err
	}
	for _, row := range fuRows {
		namesMap[row.ID] = row.Nama
	}
	return namesMap, nil
}

func (r *ProkerV3Repository) GetUserIDByUUID(ctx context.Context, uuid string) (*int, error) {
	if r.db == nil || strings.TrimSpace(uuid) == "" {
		return nil, nil
	}
	var uid int
	err := r.db.WithContext(ctx).Table("usersv3").Select("id").Where("uuid = ?", strings.TrimSpace(uuid)).Take(&uid).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &uid, nil
}

func (r *ProkerV3Repository) GetFakultasUnitIDByUUIDOrName(ctx context.Context, key string) (*int, error) {
	trimmed := strings.TrimSpace(key)
	if r.db == nil || trimmed == "" {
		return nil, nil
	}
	var uid int
	q := r.db.WithContext(ctx).Table("v_fakultas_unit").Select("id")
	if _, errParse := uuid.Parse(trimmed); errParse == nil {
		q = q.Where("uuid = ?", trimmed)
	} else {
		q = q.Where("nama_fak_prod_unit = ?", trimmed)
	}
	err := q.Take(&uid).Error
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		return nil, err
	}
	return &uid, nil
}

// =======================================================
// Beban Yayasan & Batal Proker
// =======================================================

func (r *ProkerV3Repository) UpdateBebanYayasan(ctx context.Context, uid uuid.UUID, beban bool) (*domain.ProkerV3, error) {
	proker, err := r.GetByUuid(ctx, uid)
	if err != nil || proker == nil {
		return nil, domain.ProkerNotFound()
	}
	proker.BebanYayasan = beban
	proker.UpdatedAt = time.Now()
	if err := r.db.WithContext(ctx).Model(&domain.ProkerV3{}).Where("id = ?", proker.ID).Updates(map[string]interface{}{
		"beban_yayasan": beban,
		"updated_at":    proker.UpdatedAt,
	}).Error; err != nil {
		return nil, err
	}
	return proker, nil
}

func (r *ProkerV3Repository) UpdateBatalProker(ctx context.Context, uid uuid.UUID, isBatal bool, catatan string) (*domain.ProkerV3, error) {
	proker, err := r.GetByUuid(ctx, uid)
	if err != nil || proker == nil {
		return nil, domain.ProkerNotFound()
	}
	proker.IsBatal = isBatal
	proker.CatatanBatal = catatan
	proker.UpdatedAt = time.Now()

	err = r.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&domain.ProkerV3{}).Where("id = ?", proker.ID).Updates(map[string]interface{}{
			"is_batal":      isBatal,
			"catatan_batal": catatan,
			"updated_at":    proker.UpdatedAt,
		}).Error; err != nil {
			return err
		}

		actUpdates := map[string]interface{}{
			"is_batal":   isBatal,
			"updated_at": time.Now(),
		}
		if isBatal {
			actUpdates["catatan_batal"] = catatan
		} else {
			actUpdates["catatan_batal"] = ""
		}
		return tx.Table("aktivitasv2").Where("id_matrik_proker = ?", proker.ID).Updates(actUpdates).Error
	})
	if err != nil {
		return nil, err
	}
	return proker, nil
}

// =======================================================
// COA
// =======================================================

func (r *ProkerV3Repository) GetCoa(ctx context.Context, search string) ([]domain.CoaItem, error) {
	targetDB := r.dbSiakun
	tableName := "m_coa"
	if targetDB == nil {
		targetDB = r.db
		tableName = "yps_siakun.m_coa"
	}
	if targetDB == nil {
		return nil, errors.New("Database not initialized")
	}

	// shortcut: 10-minute in-memory COA cache; invalidate or shorten if m_coa changes frequently
	const coaCacheTTL = 10 * time.Minute
	r.coaCacheMu.RLock()
	cached := r.coaCache
	fresh := len(cached) > 0 && time.Since(r.coaCacheAt) < coaCacheTTL
	r.coaCacheMu.RUnlock()

	if !fresh {
		var loaded []domain.CoaItem
		err := targetDB.WithContext(ctx).Table(tableName).
			Select("DISTINCT TRIM(no_akun) as no_akun, TRIM(nama_akun_id) as nama_akun").
			Where("kode_unit = 0").
			Where("no_akun LIKE '5%'").
			Where("CHAR_LENGTH(TRIM(no_akun)) >= 6").
			Where("nama_akun_id IS NOT NULL AND nama_akun_id != ''").
			Order("no_akun ASC").
			Find(&loaded).Error
		if err != nil {
			return nil, err
		}
		r.coaCacheMu.Lock()
		r.coaCache = loaded
		r.coaCacheAt = time.Now()
		cached = loaded
		r.coaCacheMu.Unlock()
	}

	q := strings.ToLower(strings.TrimSpace(search))
	if q == "" {
		out := make([]domain.CoaItem, len(cached))
		copy(out, cached)
		return out, nil
	}
	filtered := make([]domain.CoaItem, 0, len(cached))
	for _, it := range cached {
		if strings.Contains(strings.ToLower(it.NoAkun), q) || strings.Contains(strings.ToLower(it.NamaAkun), q) {
			filtered = append(filtered, it)
		}
	}
	return filtered, nil
}

// =======================================================
// Jadwal Proker V3
// =======================================================

func (r *ProkerV3Repository) GetAllJadwalProkerV3(ctx context.Context, filter domain.JadwalFilter) ([]domain.JadwalProkerV3DTO, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}
	var list []domain.JadwalProkerV3Row
	query := r.db.WithContext(ctx).
		Table("jadwal_proker_v3 j").
		Select("j.*, COALESCE(fu.nama_fak_prod_unit, '') as nama_fakultas_unit, COALESCE(fu.type, '') as type_fakultas_unit").
		Joins("LEFT JOIN v_fakultas_unit fu ON j.id_fakultas_unit = fu.id")

	if filter.Tahun != "" && filter.Tahun != "all" {
		query = query.Where("j.tahun = ?", filter.Tahun)
	}
	if filter.FilterUnit == "global" {
		query = query.Where("j.id_fakultas_unit IS NULL OR j.id_fakultas_unit = 0")
	} else if filter.FilterUnit == "specific" {
		query = query.Where("j.id_fakultas_unit IS NOT NULL AND j.id_fakultas_unit > 0")
	} else if filter.FilterUnit != "" && filter.FilterUnit != "all" {
		query = query.Where("j.id_fakultas_unit = ?", filter.FilterUnit)
	}
	if filter.Search != "" {
		likeSearch := "%" + filter.Search + "%"
		query = query.Where("(j.tahun LIKE ? OR fu.nama_fak_prod_unit LIKE ?)", likeSearch, likeSearch)
	}

	if err := query.Order("j.tahun DESC, (j.id_fakultas_unit IS NULL) DESC, j.tanggal_mulai ASC").Find(&list).Error; err != nil {
		return nil, err
	}

	now := time.Now()
	res := make([]domain.JadwalProkerV3DTO, 0, len(list))
	for _, item := range list {
		startOfDay := time.Date(item.TanggalMulai.Year(), item.TanggalMulai.Month(), item.TanggalMulai.Day(), 0, 0, 0, 0, item.TanggalMulai.Location())
		endOfDay := time.Date(item.TanggalAkhir.Year(), item.TanggalAkhir.Month(), item.TanggalAkhir.Day(), 23, 59, 59, 999999999, item.TanggalAkhir.Location())

		status := "berjalan"
		statusLabel := "Sedang Dibuka"
		if now.Before(startOfDay) {
			status = "belum_dibuka"
			statusLabel = "Belum Dibuka"
		} else if now.After(endOfDay) {
			status = "ditutup"
			statusLabel = "Ditutup"
		}

		namaUnit := item.NamaFakultasUnit
		typeUnit := item.TypeFakultasUnit
		if item.IdFakultasUnit == nil || *item.IdFakultasUnit == 0 {
			namaUnit = "Semua Unit / Fakultas (Global)"
			typeUnit = "all"
		}

		res = append(res, domain.JadwalProkerV3DTO{
			ID:               item.ID,
			UUID:             item.UUID.String(),
			Tahun:            item.Tahun,
			TanggalMulai:     item.TanggalMulai.Format("2006-01-02"),
			TanggalAkhir:     item.TanggalAkhir.Format("2006-01-02"),
			IdFakultasUnit:   item.IdFakultasUnit,
			NamaFakultasUnit: namaUnit,
			TypeFakultasUnit: typeUnit,
			Status:           status,
			StatusLabel:      statusLabel,
			CreatedAt:        item.CreatedAt.Format("2006-01-02 15:04:05"),
			UpdatedAt:        item.UpdatedAt.Format("2006-01-02 15:04:05"),
		})
	}
	return res, nil
}

func (r *ProkerV3Repository) GetJadwalProkerV3(ctx context.Context, uid uuid.UUID) (*domain.JadwalProkerV3DTO, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}
	var item domain.JadwalProkerV3Row
	if err := r.db.WithContext(ctx).
		Table("jadwal_proker_v3 j").
		Select("j.*, COALESCE(fu.nama_fak_prod_unit, '') as nama_fakultas_unit, COALESCE(fu.type, '') as type_fakultas_unit").
		Joins("LEFT JOIN v_fakultas_unit fu ON j.id_fakultas_unit = fu.id").
		Where("j.uuid = ?", uid).First(&item).Error; err != nil {
		return nil, err
	}

	now := time.Now()
	startOfDay := time.Date(item.TanggalMulai.Year(), item.TanggalMulai.Month(), item.TanggalMulai.Day(), 0, 0, 0, 0, item.TanggalMulai.Location())
	endOfDay := time.Date(item.TanggalAkhir.Year(), item.TanggalAkhir.Month(), item.TanggalAkhir.Day(), 23, 59, 59, 999999999, item.TanggalAkhir.Location())

	status := "berjalan"
	statusLabel := "Sedang Dibuka"
	if now.Before(startOfDay) {
		status = "belum_dibuka"
		statusLabel = "Belum Dibuka"
	} else if now.After(endOfDay) {
		status = "ditutup"
		statusLabel = "Ditutup"
	}

	namaUnit := item.NamaFakultasUnit
	typeUnit := item.TypeFakultasUnit
	if item.IdFakultasUnit == nil || *item.IdFakultasUnit == 0 {
		namaUnit = "Semua Unit / Fakultas (Global)"
		typeUnit = "all"
	}

	return &domain.JadwalProkerV3DTO{
		ID:               item.ID,
		UUID:             item.UUID.String(),
		Tahun:            item.Tahun,
		TanggalMulai:     item.TanggalMulai.Format("2006-01-02"),
		TanggalAkhir:     item.TanggalAkhir.Format("2006-01-02"),
		IdFakultasUnit:   item.IdFakultasUnit,
		NamaFakultasUnit: namaUnit,
		TypeFakultasUnit: typeUnit,
		Status:           status,
		StatusLabel:      statusLabel,
		CreatedAt:        item.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedAt:        item.UpdatedAt.Format("2006-01-02 15:04:05"),
	}, nil
}

func (r *ProkerV3Repository) CheckJadwalProkerV3(ctx context.Context, req domain.CheckJadwalRequest) (*domain.CheckJadwalResult, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}
	tahun := strings.TrimSpace(req.Tahun)
	if tahun == "" {
		tahun = "2027"
	}
	unitParam := strings.TrimSpace(req.UnitParam)

	var targetUnitID uint64
	var targetUnitName string
	var parentFakultasID uint64

	if unitParam != "" && unitParam != "all" && unitParam != "0" {
		var fu struct {
			ID       uint64 `gorm:"column:id"`
			Nama     string `gorm:"column:nama_fak_prod_unit"`
			Type     string `gorm:"column:type"`
			Fakultas string `gorm:"column:fakultas"`
		}
		var qFu *gorm.DB
		if _, errU := uuid.Parse(unitParam); errU == nil {
			qFu = r.db.WithContext(ctx).Table("v_fakultas_unit").Where("uuid = ?", unitParam)
		} else {
			qFu = r.db.WithContext(ctx).Table("v_fakultas_unit").Where("id = ?", unitParam)
		}
		if errTake := qFu.Take(&fu).Error; errTake == nil {
			targetUnitID = fu.ID
			targetUnitName = fu.Nama

			if strings.EqualFold(fu.Type, "prodi") && fu.Fakultas != "" {
				var parentFu struct {
					ID uint64 `gorm:"column:id"`
				}
				if errP := r.db.WithContext(ctx).Table("v_fakultas_unit").
					Select("id").
					Where("LOWER(TRIM(nama_fak_prod_unit)) = ? AND LOWER(type) = 'fakultas'", strings.ToLower(strings.TrimSpace(fu.Fakultas))).
					Take(&parentFu).Error; errP == nil {
					parentFakultasID = parentFu.ID
				}
			}
		}
	}

	var item domain.JadwalProkerV3
	found := false
	isUnitSpecific := false

	if targetUnitID > 0 {
		if errFind := r.db.WithContext(ctx).
			Where("tahun = ? AND id_fakultas_unit = ?", tahun, targetUnitID).
			Order("id DESC").First(&item).Error; errFind == nil {
			found = true
			isUnitSpecific = true
		}
	}

	if !found && parentFakultasID > 0 {
		if errFind := r.db.WithContext(ctx).
			Where("tahun = ? AND id_fakultas_unit = ?", tahun, parentFakultasID).
			Order("id DESC").First(&item).Error; errFind == nil {
			found = true
			isUnitSpecific = true
		}
	}

	if !found {
		if errFind := r.db.WithContext(ctx).
			Where("tahun = ? AND (id_fakultas_unit IS NULL OR id_fakultas_unit = 0)", tahun).
			Order("id DESC").First(&item).Error; errFind == nil {
			found = true
			isUnitSpecific = false
		}
	}

	if !found {
		return &domain.CheckJadwalResult{
			HasSchedule:    false,
			IsOpen:         true,
			Status:         "tidak_ada_jadwal",
			StatusLabel:    "Tidak Ada Pembatasan Jadwal",
			Tahun:          tahun,
			IsUnitSpecific: false,
			Message:        fmt.Sprintf("Belum ada jadwal khusus pengajuan program kerja untuk tahun %s", tahun),
		}, nil
	}

	now := time.Now()
	startOfDay := time.Date(item.TanggalMulai.Year(), item.TanggalMulai.Month(), item.TanggalMulai.Day(), 0, 0, 0, 0, item.TanggalMulai.Location())
	endOfDay := time.Date(item.TanggalAkhir.Year(), item.TanggalAkhir.Month(), item.TanggalAkhir.Day(), 23, 59, 59, 999999999, item.TanggalAkhir.Location())

	isOpen := true
	status := "berjalan"
	statusLabel := "Sedang Dibuka"

	unitSuffix := ""
	if isUnitSpecific && targetUnitName != "" {
		unitSuffix = fmt.Sprintf(" (%s)", targetUnitName)
	}

	message := fmt.Sprintf("Pengajuan program kerja tahun %s%s dibuka dari %s s/d %s", item.Tahun, unitSuffix, formatTanggalIndo(item.TanggalMulai), formatTanggalIndo(item.TanggalAkhir))

	if now.Before(startOfDay) {
		isOpen = false
		status = "belum_dibuka"
		statusLabel = "Belum Dibuka"
		message = fmt.Sprintf("Pengajuan program kerja tahun %s%s belum dibuka. Jadwal pengajuan: %s s/d %s", item.Tahun, unitSuffix, formatTanggalIndo(item.TanggalMulai), formatTanggalIndo(item.TanggalAkhir))
	} else if now.After(endOfDay) {
		isOpen = false
		status = "ditutup"
		statusLabel = "Ditutup"
		message = fmt.Sprintf("Pengajuan program kerja tahun %s%s telah ditutup pada %s", item.Tahun, unitSuffix, formatTanggalIndo(item.TanggalAkhir))
	}

	return &domain.CheckJadwalResult{
		HasSchedule:      true,
		IsOpen:           isOpen,
		Status:           status,
		StatusLabel:      statusLabel,
		Tahun:            item.Tahun,
		TanggalMulai:     item.TanggalMulai.Format("2006-01-02"),
		TanggalAkhir:     item.TanggalAkhir.Format("2006-01-02"),
		IdFakultasUnit:   item.IdFakultasUnit,
		IsUnitSpecific:   isUnitSpecific,
		NamaFakultasUnit: targetUnitName,
		Message:          message,
	}, nil
}

func (r *ProkerV3Repository) CreateJadwalProkerV3(ctx context.Context, data *domain.JadwalProkerV3) error {
	if r.db == nil {
		return errors.New("Database tidak tersedia")
	}
	return r.db.WithContext(ctx).Create(data).Error
}

func (r *ProkerV3Repository) UpdateJadwalProkerV3(ctx context.Context, uid uuid.UUID, data *domain.JadwalProkerV3) error {
	if r.db == nil {
		return errors.New("Database tidak tersedia")
	}
	var existing domain.JadwalProkerV3
	if err := r.db.WithContext(ctx).Where("uuid = ?", uid).First(&existing).Error; err != nil {
		return err
	}
	data.ID = existing.ID
	data.UUID = existing.UUID
	data.UpdatedAt = time.Now()
	return r.db.WithContext(ctx).Save(data).Error
}

func (r *ProkerV3Repository) DeleteJadwalProkerV3(ctx context.Context, uid uuid.UUID) error {
	if r.db == nil {
		return errors.New("Database tidak tersedia")
	}
	return r.db.WithContext(ctx).Where("uuid = ?", uid).Delete(&domain.JadwalProkerV3{}).Error
}

// =======================================================
// Pagu Anggaran
// =======================================================

func (r *ProkerV3Repository) GetAllPaguAnggaran(ctx context.Context, tahun string, idFu string) ([]domain.PaguAnggaran, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}
	var list []domain.PaguAnggaran
	query := r.db.WithContext(ctx).Table("pagu_anggaran")
	if tahun != "" {
		query = query.Where("tahun = ?", tahun)
	}
	if idFu != "" && idFu != "0" {
		query = query.Where("id_fakultas_unit = ?", idFu)
	}
	err := query.Order("id DESC").Find(&list).Error
	return list, err
}

func (r *ProkerV3Repository) SavePaguAnggaran(ctx context.Context, req domain.SavePaguAnggaranRequest) (*domain.PaguAnggaran, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}
	if req.Tahun == "" {
		return nil, errors.New("Tahun wajib diisi")
	}

	nom := float64(0)
	if req.Pagu != nil {
		nom = *req.Pagu
	}

	fakultasUnit := req.FakultasUnit
	if req.IdFakultasUnit != nil && *req.IdFakultasUnit > 0 && fakultasUnit == "" {
		var fuName string
		_ = r.db.WithContext(ctx).Table("v_fakultas_unit").
			Select("nama_fak_prod_unit").
			Where("id = ?", *req.IdFakultasUnit).
			Scan(&fuName).Error
		fakultasUnit = fuName
	}

	var item domain.PaguAnggaran
	if req.ID > 0 {
		if err := r.db.WithContext(ctx).Where("id = ?", req.ID).First(&item).Error; err != nil {
			return nil, err
		}
		item.IdFakultasUnit = req.IdFakultasUnit
		item.FakultasUnit = fakultasUnit
		item.Tahun = req.Tahun
		item.Pagu = nom
		item.UpdatedAt = time.Now()
		if err := r.db.WithContext(ctx).Save(&item).Error; err != nil {
			return nil, err
		}
	} else {
		var existing domain.PaguAnggaran
		checkQuery := r.db.WithContext(ctx).Where("tahun = ?", req.Tahun)
		if req.IdFakultasUnit != nil {
			checkQuery = checkQuery.Where("id_fakultas_unit = ?", *req.IdFakultasUnit)
		} else if fakultasUnit != "" {
			checkQuery = checkQuery.Where("fakultas_unit = ?", fakultasUnit)
		}
		if err := checkQuery.First(&existing).Error; err == nil {
			existing.Pagu = nom
			existing.UpdatedAt = time.Now()
			if fakultasUnit != "" {
				existing.FakultasUnit = fakultasUnit
			}
			if req.IdFakultasUnit != nil {
				existing.IdFakultasUnit = req.IdFakultasUnit
			}
			if err := r.db.WithContext(ctx).Save(&existing).Error; err != nil {
				return nil, err
			}
			item = existing
		} else {
			item = domain.PaguAnggaran{
				IdFakultasUnit: req.IdFakultasUnit,
				FakultasUnit:   fakultasUnit,
				Tahun:          req.Tahun,
				Pagu:           nom,
				CreatedAt:      time.Now(),
				UpdatedAt:      time.Now(),
			}
			if err := r.db.WithContext(ctx).Create(&item).Error; err != nil {
				return nil, err
			}
		}
	}
	return &item, nil
}

func (r *ProkerV3Repository) DeletePaguAnggaran(ctx context.Context, id string) error {
	if r.db == nil {
		return errors.New("Database tidak tersedia")
	}
	return r.db.WithContext(ctx).Where("id = ?", id).Delete(&domain.PaguAnggaran{}).Error
}

func (r *ProkerV3Repository) GetUnitPaguSummary(ctx context.Context, tahun string, reqFu, userFu string) (*domain.UnitPaguSummaryResult, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}
	if tahun == "" {
		tahun = "2027"
	}
	if reqFu == "" || reqFu == "0" || reqFu == "all" {
		reqFu = userFu
	}

	var fuId int
	var fuName string

	if reqFu != "" {
		var fuRow struct {
			ID              int    `gorm:"column:id"`
			NamaFakProdUnit string `gorm:"column:nama_fak_prod_unit"`
		}
		if parsed, err := strconv.Atoi(reqFu); err == nil && parsed > 0 {
			_ = r.db.WithContext(ctx).Table("v_fakultas_unit").
				Where("id = ?", parsed).
				First(&fuRow).Error
			if fuRow.ID == 0 {
				fuId = parsed
			}
		} else if _, err := uuid.Parse(reqFu); err == nil {
			_ = r.db.WithContext(ctx).Table("v_fakultas_unit").
				Where("uuid = ?", reqFu).
				First(&fuRow).Error
		} else {
			_ = r.db.WithContext(ctx).Table("v_fakultas_unit").
				Where("nama_fak_prod_unit = ?", reqFu).
				First(&fuRow).Error
		}

		if fuRow.ID > 0 {
			fuId = fuRow.ID
			fuName = fuRow.NamaFakProdUnit
		}
	}

	if fuId == 0 && userFu != "" {
		if parsed, err := strconv.Atoi(userFu); err == nil {
			fuId = parsed
		}
	}

	paguVal, hasPagu := r.getUnitPaguValue(ctx, fuId, fuName, tahun)
	totalAnggaran, totalRealisasi, hasAnyRealisasi := r.sumUnitAnggaranRealisasi(ctx, fuId, tahun)

	hasRealDiff := hasAnyRealisasi && (totalRealisasi != totalAnggaran)
	effectiveTotal := totalRealisasi
	if !hasAnyRealisasi {
		effectiveTotal = totalAnggaran
	}
	isMelebihiPagu := hasPagu && (effectiveTotal > paguVal)
	sisaPagu := float64(0)
	if hasPagu {
		sisaPagu = paguVal - effectiveTotal
	}

	return &domain.UnitPaguSummaryResult{
		HasPagu:          hasPagu,
		Pagu:             paguVal,
		TotalAnggaran:    totalAnggaran,
		TotalRealisasi:   totalRealisasi,
		HasRealisasi:     hasAnyRealisasi,
		HasRealDiff:      hasRealDiff,
		IsMelebihiPagu:   isMelebihiPagu,
		SisaPagu:         sisaPagu,
		NamaFakultasUnit: fuName,
		IdFakultasUnit:   fuId,
		Tahun:            tahun,
	}, nil
}

// =======================================================
// Dashboard Monitoring & Sankey Data
// =======================================================

func (r *ProkerV3Repository) GetDashboardProkerMonitoring(ctx context.Context, filter domain.DashboardMonitoringFilter) (*domain.DashboardMonitoringResult, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}

	var userRow struct {
		ID           uint   `gorm:"column:id"`
		UUID         string `gorm:"column:uuid"`
		NidnUsername string `gorm:"column:nidn_username"`
		Level        string `gorm:"column:level"`
		Name         string `gorm:"column:name"`
		FakultasUnit string `gorm:"column:fakultas_unit"`
	}

	if filter.SID != "" {
		_ = r.db.WithContext(ctx).Table("usersv3").Where("uuid = ?", filter.SID).First(&userRow).Error
	}
	if userRow.ID == 0 && filter.UserFU != "" {
		_ = r.db.WithContext(ctx).Table("usersv3").Where("fakultas_unit = ? AND level = ?", filter.UserFU, filter.Level).First(&userRow).Error
	}

	userName := strings.TrimSpace(userRow.NidnUsername)
	userLevel := strings.ToLower(strings.TrimSpace(userRow.Level))
	if filter.Level != "" {
		userLevel = strings.ToLower(strings.TrimSpace(filter.Level))
	}
	fuID := strings.TrimSpace(userRow.FakultasUnit)
	if fuID == "" {
		fuID = strings.TrimSpace(filter.UserFU)
	}

	isAdmin := userLevel == "admin" || strings.EqualFold(userName, "admin")
	isWarek := strings.Contains(strings.ToLower(userName), "wakil rektor") ||
		strings.Contains(strings.ToLower(userName), "warek") ||
		strings.Contains(userLevel, "wakil rektor") ||
		strings.Contains(userLevel, "warek") ||
		fuID == "65" || fuID == "66" || fuID == "67" || fuID == "122"

	var fuInfo struct {
		ID              int    `gorm:"column:id"`
		NamaFakProdUnit string `gorm:"column:nama_fak_prod_unit"`
		Type            string `gorm:"column:type"`
		KodeFakultas    string `gorm:"column:kode_fakultas"`
	}
	if fuID != "" {
		_ = r.db.WithContext(ctx).Table("v_fakultas_unit").
			Where("id = ? OR nama_fak_prod_unit = ?", fuID, fuID).
			First(&fuInfo).Error
	}

	isFakultas := fuInfo.Type == "fakultas" || userLevel == "fakultas"

	if !isAdmin && !isWarek && !isFakultas {
		return nil, errors.New("Fitur monitoring ini hanya dapat diakses oleh Wakil Rektor 1-4 dan Tingkat Fakultas")
	}

	userRoleType := "warek"
	if isFakultas && !isWarek && !isAdmin {
		userRoleType = "fakultas"
	} else if isAdmin {
		userRoleType = "admin"
	}

	var unitOptions []domain.DashboardMonitoringUnitOption
	if isAdmin || isWarek {
		unitOptions = append(unitOptions, domain.DashboardMonitoringUnitOption{
			ID:   "all",
			Nama: "Semua Fakultas & Unit",
			Type: "all",
		})
		var allUnits []struct {
			ID              int    `gorm:"column:id"`
			NamaFakProdUnit string `gorm:"column:nama_fak_prod_unit"`
			Type            string `gorm:"column:type"`
			Jenjang         string `gorm:"column:jenjang"`
		}
		_ = r.db.WithContext(ctx).Table("v_fakultas_unit").
			Order("FIELD(type, 'fakultas', 'prodi', 'unit'), nama_fak_prod_unit ASC").
			Scan(&allUnits).Error

		for _, u := range allUnits {
			label := u.NamaFakProdUnit
			if u.Type == "prodi" && u.Jenjang != "" {
				label = fmt.Sprintf("%s (%s)", u.NamaFakProdUnit, strings.ToUpper(u.Jenjang))
			}
			unitOptions = append(unitOptions, domain.DashboardMonitoringUnitOption{
				ID:   u.ID,
				Nama: label,
				Type: u.Type,
			})
		}
	} else if isFakultas {
		facultyName := fuInfo.NamaFakProdUnit
		if facultyName == "" {
			facultyName = "Fakultas"
		}
		unitOptions = append(unitOptions, domain.DashboardMonitoringUnitOption{
			ID:   "all",
			Nama: fmt.Sprintf("Semua Prodi (%s)", facultyName),
			Type: "all",
		})
		var facUnits []struct {
			ID              int    `gorm:"column:id"`
			NamaFakProdUnit string `gorm:"column:nama_fak_prod_unit"`
			Type            string `gorm:"column:type"`
			Jenjang         string `gorm:"column:jenjang"`
		}
		_ = r.db.WithContext(ctx).Table("v_fakultas_unit").
			Where("kode_fakultas = ?", fuInfo.KodeFakultas).
			Order("FIELD(type, 'fakultas', 'prodi'), nama_fak_prod_unit ASC").
			Scan(&facUnits).Error

		for _, u := range facUnits {
			label := u.NamaFakProdUnit
			if u.Type == "prodi" && u.Jenjang != "" {
				label = fmt.Sprintf("%s (%s)", u.NamaFakProdUnit, strings.ToUpper(u.Jenjang))
			}
			unitOptions = append(unitOptions, domain.DashboardMonitoringUnitOption{
				ID:   u.ID,
				Nama: label,
				Type: u.Type,
			})
		}
	}

	tahun := strings.TrimSpace(filter.Tahun)
	if tahun == "" {
		var activeTahun string
		_ = r.db.WithContext(ctx).Table("master_tahun").
			Where("status = 'active'").
			Order("tahun DESC").
			Pluck("tahun", &activeTahun).Error
		if activeTahun != "" {
			tahun = activeTahun
		} else {
			tahun = "2027"
		}
	}
	selectedUnit := strings.TrimSpace(filter.FilterUnit)
	search := strings.TrimSpace(filter.Search)

	query := r.db.WithContext(ctx).Table("matrix_proker mp").
		Select(`
			mp.id as id,
			mp.uuid as uuid,
			mp.id_fakultas_unit as id_fakultas_unit,
			COALESCE(fu.nama_fak_prod_unit, '') as nama_fakultas_unit,
			COALESCE(fu.type, '') as type_fakultas_unit,
			COALESCE(fu.jenjang, '') as jenjang,
			COALESCE(prog.mata_program, '') as nama_program,
			COALESCE(mt.tahun, '') as tahun,
			COALESCE(mir.indikator, '') as indikator_kinerja,
			COALESCE((SELECT tr2.target FROM mata_programv2_template_renstra mtr2 JOIN template_renstra tr2 ON mtr2.id_template_renstra = tr2.id WHERE mtr2.id_mata_programv2 = mp.id_mata_program ORDER BY tr2.id ASC LIMIT 1), '') as target_unpak,
			COALESCE((SELECT tr2.target FROM mata_programv2_template_renstra mtr2 JOIN template_renstra tr2 ON mtr2.id_template_renstra = tr2.id WHERE mtr2.id_mata_programv2 = mp.id_mata_program AND (tr2.fakultas_unit = mp.id_fakultas_unit OR tr2.fakultas_unit IS NULL) ORDER BY tr2.id ASC LIMIT 1), '') as target_unit,
			COALESCE((SELECT a.output FROM aktivitasv2 a WHERE a.id_matrik_proker = mp.id AND a.output IS NOT NULL AND a.output != '' ORDER BY a.id ASC LIMIT 1), '') as output,
			COALESCE((SELECT a.outcome FROM aktivitasv2 a WHERE a.id_matrik_proker = mp.id AND a.outcome IS NOT NULL AND a.outcome != '' ORDER BY a.id ASC LIMIT 1), '') as outcome,
			COALESCE(NULLIF(mp.pic, ''), '') as pic,
			COALESCE(NULLIF(mp.status, ''), 'draft') as status,
			COALESCE((
				CASE 
					WHEN (SELECT COUNT(*) FROM aktivitasv2 a WHERE a.id_matrik_proker = mp.id AND COALESCE(a.is_batal, 0) = 0) = 0 THEN 'draf evaluator'
					WHEN (SELECT COUNT(*) FROM aktivitasv2 a WHERE a.id_matrik_proker = mp.id AND COALESCE(a.is_batal, 0) = 0 AND a.status_verifikator IN ('diterima', 'disetujui')) = (SELECT COUNT(*) FROM aktivitasv2 a WHERE a.id_matrik_proker = mp.id AND COALESCE(a.is_batal, 0) = 0) THEN 'diterima evaluator'
					WHEN (SELECT COUNT(*) FROM aktivitasv2 a WHERE a.id_matrik_proker = mp.id AND COALESCE(a.is_batal, 0) = 0 AND a.status_verifikator IN ('diterima', 'disetujui')) > 0 THEN 'diterima evaluator (parsial)'
					WHEN (SELECT COUNT(*) FROM aktivitasv2 a WHERE a.id_matrik_proker = mp.id AND COALESCE(a.is_batal, 0) = 0 AND a.status_verifikator IN ('ditolak', 'revisi')) > 0 THEN 'ditolak evaluator'
					ELSE 'draf evaluator'
				END
			), 'draf evaluator') as status_verifikator,
			COALESCE(NULLIF(mp.status_anggaran, ''), 'menunggu_verifikator') as status_anggaran,
			COALESCE(mp.beban_yayasan, 0) as beban_yayasan,
			COALESCE(mp.is_batal, 0) as is_batal,
			COALESCE(mp.catatan_batal, '') as catatan_batal
		`).
		Joins("LEFT JOIN mata_programv2 prog ON mp.id_mata_program = prog.id").
		Joins("LEFT JOIN master_tahun mt ON prog.id_master_tahun = mt.id").
		Joins("LEFT JOIN master_indikator_renstra mir ON mp.id_indikator = mir.id").
		Joins("LEFT JOIN v_fakultas_unit fu ON mp.id_fakultas_unit = fu.id").
		Where("mp.deleted_at IS NULL AND COALESCE(mt.tahun, '') = ?", tahun)

	if selectedUnit != "" && selectedUnit != "all" {
		query = query.Where("mp.id_fakultas_unit = ?", selectedUnit)
	} else if isFakultas && !isAdmin && !isWarek && fuInfo.KodeFakultas != "" {
		query = query.Where("mp.id_fakultas_unit IN (SELECT id FROM v_fakultas_unit WHERE kode_fakultas = ?)", fuInfo.KodeFakultas)
	}

	if search != "" {
		searchPattern := "%" + search + "%"
		query = query.Where("(prog.mata_program LIKE ? OR fu.nama_fak_prod_unit LIKE ? OR mir.indikator LIKE ? OR EXISTS (SELECT 1 FROM aktivitasv2 a_pic WHERE a_pic.id_matrik_proker = mp.id AND COALESCE(a_pic.is_batal, 0) = 0 AND a_pic.pic LIKE ?))", searchPattern, searchPattern, searchPattern, searchPattern)
	}

	var prokerRows []struct {
		Id                uint   `gorm:"column:id"`
		UUID              string `gorm:"column:uuid"`
		IdFakultasUnit    *int   `gorm:"column:id_fakultas_unit"`
		NamaFakultasUnit  string `gorm:"column:nama_fakultas_unit"`
		TypeFakultasUnit  string `gorm:"column:type_fakultas_unit"`
		Jenjang           string `gorm:"column:jenjang"`
		NamaProgram       string `gorm:"column:nama_program"`
		Tahun             string `gorm:"column:tahun"`
		IndikatorKinerja  string `gorm:"column:indikator_kinerja"`
		TargetUnpak       string `gorm:"column:target_unpak"`
		TargetUnit        string `gorm:"column:target_unit"`
		Output            string `gorm:"column:output"`
		Outcome           string `gorm:"column:outcome"`
		PIC               string `gorm:"column:pic"`
		Status            string `gorm:"column:status"`
		StatusVerifikator string `gorm:"column:status_verifikator"`
		StatusAnggaran    string `gorm:"column:status_anggaran"`
		BebanYayasan      int    `gorm:"column:beban_yayasan"`
		IsBatal           int    `gorm:"column:is_batal"`
		CatatanBatal      string `gorm:"column:catatan_batal"`
	}

	if err := query.Order("mp.id DESC").Scan(&prokerRows).Error; err != nil {
		return nil, err
	}

	var prokerIDs []uint
	for _, p := range prokerRows {
		prokerIDs = append(prokerIDs, p.Id)
	}

	var rawAktivitas []struct {
		Id                    uint       `gorm:"column:id"`
		UUID                  string     `gorm:"column:uuid"`
		IdMatrikProker        uint       `gorm:"column:id_matrik_proker"`
		IdFakultasUnit        *uint64    `gorm:"column:id_fakultas_unit"`
		UuidFakultasUnit      string     `gorm:"column:uuid_fakultas_unit"`
		NamaFakultasUnit      string     `gorm:"column:nama_fakultas_unit"`
		TypeFakultasUnit      string     `gorm:"column:type_fakultas_unit"`
		JenjangFakultasUnit   string     `gorm:"column:jenjang_fakultas_unit"`
		Aktivitas             string     `gorm:"column:aktivitas"`
		PIC                   string     `gorm:"column:pic"`
		Capaian               string     `gorm:"column:capaian"`
		Realisasi             *float64   `gorm:"column:realisasi"`
		CatatanRevisiAnggaran string     `gorm:"column:catatan_revisi_anggaran"`
		TerimaAnggaranAt      *time.Time `gorm:"column:terima_anggaran_at"`
		Pencairan             *float64   `gorm:"column:pencairan"`
		Status                string     `gorm:"column:status"`
		StatusAnggaran        string     `gorm:"column:status_anggaran"`
		StatusUpml            string     `gorm:"column:status_upml"`
		StatusUpmf            string     `gorm:"column:status_upmf"`
		StatusUpms            string     `gorm:"column:status_upms"`
		StatusLpm             string     `gorm:"column:status_lpm"`
		IsBatal               int        `gorm:"column:is_batal"`
		CatatanBatal          string     `gorm:"column:catatan_batal"`
	}

	var aktivitasIDs []uint
	if len(prokerIDs) > 0 {
		_ = r.db.WithContext(ctx).Table("aktivitasv2 a").
			Select("a.id, a.uuid, a.id_matrik_proker, a.id_fakultas_unit, COALESCE(afu.uuid, '') as uuid_fakultas_unit, TRIM(COALESCE(afu.nama_fak_prod_unit, '')) as nama_fakultas_unit, COALESCE(afu.type, '') as type_fakultas_unit, COALESCE(afu.jenjang, '') as jenjang_fakultas_unit, a.aktivitas, a.pic, a.capaian, a.realisasi, COALESCE(a.catatan_revisi_anggaran, '') as catatan_revisi_anggaran, a.terima_anggaran_at, a.pencairan, COALESCE(a.status_evaluator, a.status_verifikator, 'diajukan') as status, '' as status_anggaran, a.status_upml, a.status_upmf, a.status_upms, a.status_lpm, a.is_batal, COALESCE(a.catatan_batal, '') as catatan_batal").
			Joins("LEFT JOIN v_fakultas_unit afu ON a.id_fakultas_unit = afu.id").
			Where("a.id_matrik_proker IN (?)", prokerIDs).
			Order("a.id ASC").
			Scan(&rawAktivitas).Error

		for _, a := range rawAktivitas {
			aktivitasIDs = append(aktivitasIDs, a.Id)
		}
	}

	var rawRAB []struct {
		Id            uint    `gorm:"column:id"`
		UUID          string  `gorm:"column:uuid"`
		IdAktivitasv2 uint    `gorm:"column:id_aktivitasv2"`
		NoAkun        string  `gorm:"column:no_akun"`
		NamaAkun      string  `gorm:"column:nama_akun"`
		Kategori      string  `gorm:"column:kategori"`
		Rincian       string  `gorm:"column:rincian"`
		Keterangan    string  `gorm:"column:keterangan"`
		QtySatuan     float64 `gorm:"column:qty_satuan"`
		QtyPaket      float64 `gorm:"column:qty_paket"`
		Sbu           float64 `gorm:"column:sbu"`
		Total         float64 `gorm:"column:total"`
	}

	if len(aktivitasIDs) > 0 {
		_ = r.db.WithContext(ctx).Table("aktivitasv2_rab").
			Where("id_aktivitasv2 IN (?)", aktivitasIDs).
			Order("id ASC").
			Scan(&rawRAB).Error
	}

	var rawTimeline []struct {
		Id               uint       `gorm:"column:id"`
		UUID             string     `gorm:"column:uuid"`
		IdAktivitasv2    uint       `gorm:"column:id_aktivitasv2"`
		NoAktivitas      int        `gorm:"column:no_aktivitas"`
		NamaAktivitas    string     `gorm:"column:nama_aktivitas"`
		TanggalRkAwal    *time.Time `gorm:"column:tanggal_rk_awal"`
		TanggalRkAkhir   *time.Time `gorm:"column:tanggal_rk_akhir"`
		TanggalRAwal     *time.Time `gorm:"column:tanggal_r_awal"`
		TanggalRAkhir    *time.Time `gorm:"column:tanggal_r_akhir"`
		Capaian          string     `gorm:"column:capaian"`
		Masalah          string     `gorm:"column:masalah"`
		PemecahanMasalah string     `gorm:"column:pemecahan_masalah"`
		Status           string     `gorm:"column:status"`
	}

	if len(aktivitasIDs) > 0 {
		_ = r.db.WithContext(ctx).Table("aktivitasv2_timeline").
			Where("id_aktivitasv2 IN (?)", aktivitasIDs).
			Order("no_aktivitas ASC, id ASC").
			Scan(&rawTimeline).Error
	}

	timelineMap := make(map[uint][]domain.DashboardMonitoringTimelineItem)
	for _, t := range rawTimeline {
		var rkAwalStr, rkAkhirStr string
		if t.TanggalRkAwal != nil && !t.TanggalRkAwal.IsZero() {
			rkAwalStr = t.TanggalRkAwal.Format("2006-01-02")
		}
		if t.TanggalRkAkhir != nil && !t.TanggalRkAkhir.IsZero() {
			rkAkhirStr = t.TanggalRkAkhir.Format("2006-01-02")
		}
		var rAwalStr, rAkhirStr *string
		if t.TanggalRAwal != nil && !t.TanggalRAwal.IsZero() {
			s := t.TanggalRAwal.Format("2006-01-02")
			rAwalStr = &s
		}
		if t.TanggalRAkhir != nil && !t.TanggalRAkhir.IsZero() {
			s := t.TanggalRAkhir.Format("2006-01-02")
			rAkhirStr = &s
		}

		item := domain.DashboardMonitoringTimelineItem{
			ID:               t.Id,
			UUID:             t.UUID,
			IdAktivitasv2:    t.IdAktivitasv2,
			NoAktivitas:      t.NoAktivitas,
			NamaAktivitas:    t.NamaAktivitas,
			TanggalRkAwal:    rkAwalStr,
			TanggalRkAkhir:   rkAkhirStr,
			TanggalRAwal:     rAwalStr,
			TanggalRAkhir:    rAkhirStr,
			Capaian:          t.Capaian,
			Masalah:          t.Masalah,
			PemecahanMasalah: t.PemecahanMasalah,
			Status:           t.Status,
		}
		timelineMap[t.IdAktivitasv2] = append(timelineMap[t.IdAktivitasv2], item)
	}

	rabMap := make(map[uint][]domain.DashboardMonitoringRabItem)
	rabTotalMap := make(map[uint]float64)
	for _, rItem := range rawRAB {
		tot := rItem.Total
		if tot == 0 && rItem.QtySatuan > 0 && rItem.QtyPaket > 0 && rItem.Sbu > 0 {
			tot = rItem.QtySatuan * rItem.QtyPaket * rItem.Sbu
		}
		item := domain.DashboardMonitoringRabItem{
			ID:         rItem.Id,
			UUID:       rItem.UUID,
			NoAkun:     rItem.NoAkun,
			NamaAkun:   rItem.NamaAkun,
			Kategori:   rItem.Kategori,
			Rincian:    rItem.Rincian,
			Keterangan: rItem.Keterangan,
			QtySatuan:  rItem.QtySatuan,
			QtyPaket:   rItem.QtyPaket,
			Sbu:        rItem.Sbu,
			Total:      tot,
		}
		rabMap[rItem.IdAktivitasv2] = append(rabMap[rItem.IdAktivitasv2], item)
		rabTotalMap[rItem.IdAktivitasv2] += tot
	}

	aktMap := make(map[uint][]domain.DashboardMonitoringAktivitas)
	prokerAnggaranMap := make(map[uint]float64)
	prokerAnggaranPengajuanMap := make(map[uint]float64)
	prokerIsRevisedMap := make(map[uint]bool)
	prokerPencairanMap := make(map[uint]float64)

	for _, a := range rawAktivitas {
		rabItems := rabMap[a.Id]
		if rabItems == nil {
			rabItems = []domain.DashboardMonitoringRabItem{}
		}
		totRab := rabTotalMap[a.Id]

		targetBanding := totRab
		if a.Realisasi != nil && *a.Realisasi >= 0 {
			targetBanding = *a.Realisasi
		}

		statusPencairan := "belum_dicairkan"
		if a.Pencairan != nil && *a.Pencairan > 0 {
			pencairanVal := *a.Pencairan
			if pencairanVal == targetBanding {
				statusPencairan = "cair"
			} else if pencairanVal < targetBanding {
				statusPencairan = "tidak_penuh"
			} else {
				statusPencairan = "cair_kelebihan"
			}
			if a.IsBatal == 0 {
				prokerPencairanMap[a.IdMatrikProker] += pencairanVal
			}
		}

		actApprovedBudget := totRab
		if a.Realisasi != nil && *a.Realisasi >= 0 {
			actApprovedBudget = *a.Realisasi
		}

		if a.IsBatal == 0 {
			prokerAnggaranMap[a.IdMatrikProker] += actApprovedBudget
			prokerAnggaranPengajuanMap[a.IdMatrikProker] += totRab
			if totRab != actApprovedBudget {
				prokerIsRevisedMap[a.IdMatrikProker] = true
			}
		}

		timelineItems := timelineMap[a.Id]
		if timelineItems == nil {
			timelineItems = []domain.DashboardMonitoringTimelineItem{}
		}

		aktUnitLabel := strings.TrimSpace(a.NamaFakultasUnit)
		if a.TypeFakultasUnit == "prodi" && a.JenjangFakultasUnit != "" && !strings.Contains(strings.ToUpper(aktUnitLabel), "("+strings.ToUpper(a.JenjangFakultasUnit)+")") {
			aktUnitLabel = fmt.Sprintf("%s (%s)", aktUnitLabel, strings.ToUpper(a.JenjangFakultasUnit))
		}

		aktItem := domain.DashboardMonitoringAktivitas{
			ID:                    a.Id,
			UUID:                  a.UUID,
			IdFakultasUnit:        a.IdFakultasUnit,
			UuidFakultasUnit:      a.UuidFakultasUnit,
			NamaFakultasUnit:      aktUnitLabel,
			TypeFakultasUnit:      a.TypeFakultasUnit,
			Aktivitas:             a.Aktivitas,
			PIC:                   a.PIC,
			Capaian:               a.Capaian,
			Realisasi:             a.Realisasi,
			CatatanRevisiAnggaran: a.CatatanRevisiAnggaran,
			Pencairan:             a.Pencairan,
			Status:                a.Status,
			StatusAnggaran:        a.StatusAnggaran,
			StatusUpml:            a.StatusUpml,
			StatusUpmf:            a.StatusUpmf,
			StatusUpms:            a.StatusUpms,
			StatusLpm:             a.StatusLpm,
			IsBatal:               a.IsBatal == 1,
			CatatanBatal:          a.CatatanBatal,
			TerimaAnggaranAt:      a.TerimaAnggaranAt,
			TotalRab:              totRab,
			StatusPencairan:       statusPencairan,
			Rab:                   rabItems,
			Timelines:             timelineItems,
		}
		aktMap[a.IdMatrikProker] = append(aktMap[a.IdMatrikProker], aktItem)
	}

	var prokerList []domain.DashboardMonitoringProker
	var globalTotalProker int
	var globalTotalAktivitas int
	var globalTotalAnggaran float64
	var globalTotalPencairan float64

	for _, p := range prokerRows {
		activities := aktMap[p.Id]
		if activities == nil {
			activities = []domain.DashboardMonitoringAktivitas{}
		}
		totAnggaran := prokerAnggaranMap[p.Id]
		totPengajuan := prokerAnggaranPengajuanMap[p.Id]
		isRevised := prokerIsRevisedMap[p.Id]
		totPencairan := prokerPencairanMap[p.Id]

		unitLabel := p.NamaFakultasUnit
		if p.TypeFakultasUnit == "prodi" && p.Jenjang != "" {
			unitLabel = fmt.Sprintf("%s (%s)", p.NamaFakultasUnit, strings.ToUpper(p.Jenjang))
		}

		picList := make([]string, 0)
		seenPic := make(map[string]struct{})
		for _, act := range activities {
			if act.IsBatal {
				continue
			}
			picVal := strings.TrimSpace(act.PIC)
			if picVal == "" {
				continue
			}
			key := strings.ToLower(picVal)
			if _, dup := seenPic[key]; dup {
				continue
			}
			seenPic[key] = struct{}{}
			picList = append(picList, picVal)
		}

		prokerItem := domain.DashboardMonitoringProker{
			ID:                     p.Id,
			UUID:                   p.UUID,
			IdFakultasUnit:         p.IdFakultasUnit,
			NamaFakultasUnit:       unitLabel,
			TypeFakultasUnit:       p.TypeFakultasUnit,
			Jenjang:                p.Jenjang,
			NamaProgram:            p.NamaProgram,
			Tahun:                  p.Tahun,
			IndikatorKinerja:       p.IndikatorKinerja,
			TargetUnpak:            p.TargetUnpak,
			TargetUnit:             p.TargetUnit,
			Output:                 p.Output,
			Outcome:                p.Outcome,
			PIC:                    strings.Join(picList, ", "),
			PICList:                picList,
			Status:                 p.Status,
			StatusVerifikator:      p.StatusVerifikator,
			StatusAnggaran:         p.StatusAnggaran,
			BebanYayasan:           p.BebanYayasan == 1,
			IsBatal:                p.IsBatal == 1,
			CatatanBatal:           p.CatatanBatal,
			TotalAktivitas:         len(activities),
			TotalAnggaran:          totAnggaran,
			TotalAnggaranPengajuan: totPengajuan,
			IsAnggaranRevised:      isRevised,
			TotalPencairan:         totPencairan,
			Aktivitas:              activities,
		}

		prokerList = append(prokerList, prokerItem)
		globalTotalProker++
		globalTotalAktivitas += len(activities)
		if p.IsBatal == 0 {
			globalTotalAnggaran += totAnggaran
			globalTotalPencairan += totPencairan
		}
	}

	if prokerList == nil {
		prokerList = []domain.DashboardMonitoringProker{}
	}
	if unitOptions == nil {
		unitOptions = []domain.DashboardMonitoringUnitOption{}
	}

	return &domain.DashboardMonitoringResult{
		Meta: map[string]interface{}{
			"allowed":      true,
			"role_type":    userRoleType,
			"user_name":    userName,
			"unit_options": unitOptions,
		},
		Summary: map[string]interface{}{
			"total_proker":    globalTotalProker,
			"total_aktivitas": globalTotalAktivitas,
			"total_anggaran":  globalTotalAnggaran,
			"total_pencairan": globalTotalPencairan,
		},
		Data: prokerList,
	}, nil
}

func (r *ProkerV3Repository) GetSankeyData(ctx context.Context, tahun string) (*domain.SankeyDataResult, error) {
	if r.db == nil {
		return nil, errors.New("Database tidak tersedia")
	}

	if tahun == "" {
		_ = r.db.WithContext(ctx).Table("master_tahun").
			Where("status = 'active'").
			Order("tahun DESC").
			Pluck("tahun", &tahun).Error
		if tahun == "" {
			tahun = "2027"
		}
	}

	var masterIkus []map[string]interface{}
	_ = r.db.WithContext(ctx).Table("master_iku").Order("id asc").Scan(&masterIkus).Error

	var allUnits []map[string]interface{}
	_ = r.db.WithContext(ctx).Table("v_fakultas_unit").
		Order("FIELD(type, 'fakultas', 'prodi', 'unit'), nama_fak_prod_unit ASC").
		Scan(&allUnits).Error

	var prokerRows []struct {
		ID               uint   `gorm:"column:id"`
		UUID             string `gorm:"column:uuid"`
		IdFakultasUnit   *int   `gorm:"column:id_fakultas_unit"`
		IdIndikator      *int   `gorm:"column:id_indikator"`
		NamaFakultasUnit string `gorm:"column:nama_fakultas_unit"`
		TypeFakultasUnit string `gorm:"column:type_fakultas_unit"`
		Jenjang          string `gorm:"column:jenjang"`
		NamaProgram      string `gorm:"column:nama_program"`
		Tahun            string `gorm:"column:tahun"`
		IndikatorKinerja string `gorm:"column:indikator_kinerja"`
		PIC              string `gorm:"column:pic"`
		Status           string `gorm:"column:status"`
		IsBatal          int    `gorm:"column:is_batal"`
	}

	_ = r.db.WithContext(ctx).Table("matrix_proker mp").
		Select(`
			mp.id, mp.uuid, mp.id_fakultas_unit, mp.id_indikator,
			COALESCE(fu.nama_fak_prod_unit, '') as nama_fakultas_unit,
			COALESCE(fu.type, '') as type_fakultas_unit,
			COALESCE(fu.jenjang, '') as jenjang,
			COALESCE(prog.mata_program, '') as nama_program,
			COALESCE(mt.tahun, '') as tahun,
			COALESCE(mir.indikator, '') as indikator_kinerja,
			COALESCE(NULLIF(mp.pic, ''), '') as pic,
			COALESCE(NULLIF(mp.status, ''), 'draft') as status,
			COALESCE(mp.is_batal, 0) as is_batal
		`).
		Joins("LEFT JOIN mata_programv2 prog ON mp.id_mata_program = prog.id").
		Joins("LEFT JOIN master_tahun mt ON prog.id_master_tahun = mt.id").
		Joins("LEFT JOIN master_indikator_renstra mir ON mp.id_indikator = mir.id").
		Joins("LEFT JOIN v_fakultas_unit fu ON mp.id_fakultas_unit = fu.id").
		Where("mp.deleted_at IS NULL AND COALESCE(mt.tahun, '') = ?", tahun).
		Order("mp.id DESC").
		Scan(&prokerRows).Error

	var prokerIDs []uint
	for _, p := range prokerRows {
		prokerIDs = append(prokerIDs, p.ID)
	}

	var rawAktivitas []struct {
		ID                    uint     `gorm:"column:id"`
		UUID                  string   `gorm:"column:uuid"`
		IdMatrikProker        uint     `gorm:"column:id_matrik_proker"`
		IdFakultasUnit        *uint64  `gorm:"column:id_fakultas_unit"`
		UuidFakultasUnit      string   `gorm:"column:uuid_fakultas_unit"`
		NamaFakultasUnit      string   `gorm:"column:nama_fakultas_unit"`
		TypeFakultasUnit      string   `gorm:"column:type_fakultas_unit"`
		JenjangFakultasUnit   string   `gorm:"column:jenjang_fakultas_unit"`
		Aktivitas             string   `gorm:"column:aktivitas"`
		PIC                   string   `gorm:"column:pic"`
		Realisasi             *float64 `gorm:"column:realisasi"`
		Pencairan             *float64 `gorm:"column:pencairan"`
		CatatanRevisiAnggaran string   `gorm:"column:catatan_revisi_anggaran"`
		Status                string   `gorm:"column:status"`
		IsBatal               int      `gorm:"column:is_batal"`
		CatatanBatal          string   `gorm:"column:catatan_batal"`
	}
	var aktivitasIDs []uint
	if len(prokerIDs) > 0 {
		_ = r.db.WithContext(ctx).Table("aktivitasv2 a").
			Select("a.id, a.uuid, a.id_matrik_proker, a.id_fakultas_unit, COALESCE(afu.uuid, '') as uuid_fakultas_unit, TRIM(COALESCE(afu.nama_fak_prod_unit, '')) as nama_fakultas_unit, COALESCE(afu.type, '') as type_fakultas_unit, COALESCE(afu.jenjang, '') as jenjang_fakultas_unit, a.aktivitas, a.pic, a.realisasi, a.pencairan, COALESCE(a.catatan_revisi_anggaran, '') as catatan_revisi_anggaran, COALESCE(a.status_evaluator, a.status_verifikator, 'diajukan') as status, a.is_batal, COALESCE(a.catatan_batal, '') as catatan_batal").
			Joins("LEFT JOIN v_fakultas_unit afu ON a.id_fakultas_unit = afu.id").
			Where("a.id_matrik_proker IN (?)", prokerIDs).
			Order("a.id ASC").
			Scan(&rawAktivitas).Error

		for _, a := range rawAktivitas {
			aktivitasIDs = append(aktivitasIDs, a.ID)
		}
	}

	var rawRAB []struct {
		ID            uint    `gorm:"column:id"`
		UUID          string  `gorm:"column:uuid"`
		IdAktivitasV2 uint    `gorm:"column:id_aktivitasv2"`
		NoAkun        string  `gorm:"column:no_akun"`
		NamaAkun      string  `gorm:"column:nama_akun"`
		Rincian       string  `gorm:"column:rincian"`
		QtySatuan     float64 `gorm:"column:qty_satuan"`
		QtyPaket      float64 `gorm:"column:qty_paket"`
		Sbu           float64 `gorm:"column:sbu"`
		Total         float64 `gorm:"column:total"`
	}
	if len(aktivitasIDs) > 0 {
		_ = r.db.WithContext(ctx).Table("aktivitasv2_rab").
			Where("id_aktivitasv2 IN (?)", aktivitasIDs).
			Order("id ASC").
			Scan(&rawRAB).Error
	}

	rabMap := make(map[uint][]map[string]interface{})
	for _, rItem := range rawRAB {
		tot := rItem.Total
		if tot == 0 && rItem.QtySatuan > 0 && rItem.QtyPaket > 0 && rItem.Sbu > 0 {
			tot = rItem.QtySatuan * rItem.QtyPaket * rItem.Sbu
		}
		rabMap[rItem.IdAktivitasV2] = append(rabMap[rItem.IdAktivitasV2], map[string]interface{}{
			"id":         rItem.ID,
			"uuid":       rItem.UUID,
			"no_akun":    rItem.NoAkun,
			"nama_akun":  rItem.NamaAkun,
			"rincian":    rItem.Rincian,
			"qty_satuan": rItem.QtySatuan,
			"qty_paket":  rItem.QtyPaket,
			"sbu":        rItem.Sbu,
			"total":      tot,
		})
	}

	aktMap := make(map[uint][]map[string]interface{})
	for _, a := range rawAktivitas {
		rabs := rabMap[a.ID]
		if rabs == nil {
			rabs = []map[string]interface{}{}
		}
		var totRab float64
		for _, rItem := range rabs {
			if t, ok := rItem["total"].(float64); ok {
				totRab += t
			}
		}
		aktUnitLabel := strings.TrimSpace(a.NamaFakultasUnit)
		if a.TypeFakultasUnit == "prodi" && a.JenjangFakultasUnit != "" && !strings.Contains(strings.ToUpper(aktUnitLabel), "("+strings.ToUpper(a.JenjangFakultasUnit)+")") {
			aktUnitLabel = fmt.Sprintf("%s (%s)", aktUnitLabel, strings.ToUpper(a.JenjangFakultasUnit))
		}
		aktMap[a.IdMatrikProker] = append(aktMap[a.IdMatrikProker], map[string]interface{}{
			"id":                      a.ID,
			"uuid":                    a.UUID,
			"id_fakultas_unit":        a.IdFakultasUnit,
			"uuid_fakultas_unit":      a.UuidFakultasUnit,
			"nama_fakultas_unit":      aktUnitLabel,
			"type_fakultas_unit":      a.TypeFakultasUnit,
			"aktivitas":               a.Aktivitas,
			"pic":                     a.PIC,
			"realisasi":               a.Realisasi,
			"pencairan":               a.Pencairan,
			"status":                  a.Status,
			"catatan_revisi_anggaran": a.CatatanRevisiAnggaran,
			"catatan_batal":           a.CatatanBatal,
			"is_batal":                a.IsBatal == 1,
			"total_rab":               totRab,
			"rab":                     rabs,
		})
	}

	var monitoringList []map[string]interface{}
	for _, p := range prokerRows {
		acts := aktMap[p.ID]
		if acts == nil {
			acts = []map[string]interface{}{}
		}
		var totAnggaran, totPencairan float64
		for _, act := range acts {
			if rabTot, ok := act["total_rab"].(float64); ok {
				totAnggaran += rabTot
			}
			if pcr, ok := act["pencairan"].(*float64); ok && pcr != nil {
				totPencairan += *pcr
			} else if act["status"] == "terima_anggaran" || act["status"] == "terlaksana" {
				if rabTot, ok := act["total_rab"].(float64); ok {
					totPencairan += rabTot
				}
			}
		}

		picList := make([]string, 0)
		seenPic := make(map[string]struct{})
		for _, act := range acts {
			if isBatal, _ := act["is_batal"].(bool); isBatal {
				continue
			}
			picVal, _ := act["pic"].(string)
			picVal = strings.TrimSpace(picVal)
			if picVal == "" {
				continue
			}
			key := strings.ToLower(picVal)
			if _, dup := seenPic[key]; dup {
				continue
			}
			seenPic[key] = struct{}{}
			picList = append(picList, picVal)
		}

		monitoringList = append(monitoringList, map[string]interface{}{
			"id":                 p.ID,
			"uuid":               p.UUID,
			"id_fakultas_unit":   p.IdFakultasUnit,
			"id_indikator":       p.IdIndikator,
			"nama_fakultas_unit": p.NamaFakultasUnit,
			"type_fakultas_unit": p.TypeFakultasUnit,
			"jenjang":            p.Jenjang,
			"nama_program":       p.NamaProgram,
			"tahun":              p.Tahun,
			"indikator_kinerja":  p.IndikatorKinerja,
			"pic":                strings.Join(picList, ", "),
			"pic_list":           picList,
			"status":             p.Status,
			"is_batal":           p.IsBatal == 1,
			"total_anggaran":     totAnggaran,
			"total_pencairan":    totPencairan,
			"aktivitas":          acts,
		})
	}

	return &domain.SankeyDataResult{
		Tahun:        tahun,
		Monitoring:   monitoringList,
		MasterIkus:   masterIkus,
		FakultasUnit: allUnits,
	}, nil
}

// =======================================================
// Proker V3 Command Helpers
// =======================================================

func (r *ProkerV3Repository) ExistsActiveProker(ctx context.Context, fuID int, tahunStr string, mpID *int, namaProg string, excludeProkerID uint) (bool, error) {
	namaProg = strings.TrimSpace(namaProg)
	hasMpID := mpID != nil && *mpID > 0
	if fuID <= 0 || (!hasMpID && namaProg == "") {
		return false, nil
	}

	tahunStr = strings.TrimSpace(tahunStr)
	if tahunStr == "" && hasMpID {
		var row struct {
			Tahun string `gorm:"column:tahun"`
		}
		_ = r.db.WithContext(ctx).
			Table("mata_programv2 mprog").
			Select("mt.tahun AS tahun").
			Joins("INNER JOIN master_tahun mt ON mt.id = mprog.id_master_tahun").
			Where("mprog.id = ?", *mpID).
			Take(&row).Error
		tahunStr = strings.TrimSpace(row.Tahun)
	}
	if tahunStr == "" {
		return false, nil
	}

	q := r.db.WithContext(ctx).
		Table("matrix_proker mp").
		Joins("INNER JOIN mata_programv2 mprog ON mprog.id = mp.id_mata_program").
		Joins("INNER JOIN master_tahun mt ON mt.id = mprog.id_master_tahun").
		Where("mp.deleted_at IS NULL").
		Where("mp.id_fakultas_unit = ?", fuID).
		Where("mt.tahun = ?", tahunStr)

	if excludeProkerID > 0 {
		q = q.Where("mp.id != ?", excludeProkerID)
	}

	switch {
	case hasMpID && namaProg != "":
		q = q.Where("(mp.id_mata_program = ? OR LOWER(TRIM(mprog.mata_program)) = LOWER(TRIM(?)))", *mpID, namaProg)
	case hasMpID:
		q = q.Where("mp.id_mata_program = ?", *mpID)
	default:
		q = q.Where("LOWER(TRIM(mprog.mata_program)) = LOWER(TRIM(?))", namaProg)
	}

	var count int64
	if err := q.Count(&count).Error; err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *ProkerV3Repository) GetActiveProkerUUID(ctx context.Context, fuID int, tahunStr string, mpID *int, namaProg string) (string, error) {
	namaProg = strings.TrimSpace(namaProg)
	hasMpID := mpID != nil && *mpID > 0
	if fuID <= 0 || (!hasMpID && namaProg == "") {
		return "", nil
	}

	tahunStr = strings.TrimSpace(tahunStr)
	if tahunStr == "" && hasMpID {
		var row struct {
			Tahun string `gorm:"column:tahun"`
		}
		_ = r.db.WithContext(ctx).
			Table("mata_programv2 mprog").
			Select("mt.tahun AS tahun").
			Joins("INNER JOIN master_tahun mt ON mt.id = mprog.id_master_tahun").
			Where("mprog.id = ?", *mpID).
			Take(&row).Error
		tahunStr = strings.TrimSpace(row.Tahun)
	}
	if tahunStr == "" {
		return "", nil
	}

	q := r.db.WithContext(ctx).
		Table("matrix_proker mp").
		Select("mp.uuid").
		Joins("INNER JOIN mata_programv2 mprog ON mprog.id = mp.id_mata_program").
		Joins("INNER JOIN master_tahun mt ON mt.id = mprog.id_master_tahun").
		Where("mp.deleted_at IS NULL").
		Where("mp.id_fakultas_unit = ?", fuID).
		Where("mt.tahun = ?", tahunStr)

	switch {
	case hasMpID && namaProg != "":
		q = q.Where("(mp.id_mata_program = ? OR LOWER(TRIM(mprog.mata_program)) = LOWER(TRIM(?)))", *mpID, namaProg)
	case hasMpID:
		q = q.Where("mp.id_mata_program = ?", *mpID)
	default:
		q = q.Where("LOWER(TRIM(mprog.mata_program)) = LOWER(TRIM(?))", namaProg)
	}

	var res struct {
		UUID string `gorm:"column:uuid"`
	}
	if err := q.Take(&res).Error; err != nil {
		return "", err
	}
	return res.UUID, nil
}

func (r *ProkerV3Repository) ResolveMasterTahun(ctx context.Context, tahunStr string) (int, error) {
	tahunStr = strings.TrimSpace(tahunStr)
	if tahunStr == "" {
		tahunStr = "2026"
	}
	var mt struct {
		ID int
	}
	_ = r.db.WithContext(ctx).Table("master_tahun").Select("id").Where("tahun = ?", tahunStr).Take(&mt).Error
	if mt.ID == 0 {
		newUUID := uuid.New().String()
		_ = r.db.WithContext(ctx).Exec("INSERT INTO master_tahun (uuid, tahun, status) VALUES (?, ?, 'aktif')", newUUID, tahunStr).Error
		_ = r.db.WithContext(ctx).Table("master_tahun").Select("id").Where("tahun = ?", tahunStr).Take(&mt).Error
	}
	if mt.ID == 0 {
		mt.ID = 1
	}
	return mt.ID, nil
}

func (r *ProkerV3Repository) ResolveOrCreateMataProgram(ctx context.Context, namaProg string, masterTahunID int, fuID *int) (*int, error) {
	namaProg = strings.TrimSpace(namaProg)
	if namaProg == "" {
		return nil, nil
	}
	var existingMp struct {
		ID int
	}
	err := r.db.WithContext(ctx).Table("mata_programv2").
		Select("id").
		Where("LOWER(TRIM(mata_program)) = LOWER(TRIM(?)) AND id_master_tahun = ? AND deleted_at IS NULL", namaProg, masterTahunID).
		Take(&existingMp).Error

	if err == nil && existingMp.ID > 0 {
		return &existingMp.ID, nil
	}

	newMpUUID := uuid.New().String()
	res := r.db.WithContext(ctx).Exec(
		"INSERT INTO mata_programv2 (uuid, id_master_tahun, mata_program) VALUES (?, ?, ?)",
		newMpUUID, masterTahunID, namaProg,
	)
	if res.Error == nil {
		var createdMp struct {
			ID int
		}
		_ = r.db.WithContext(ctx).Table("mata_programv2").Select("id").Where("uuid = ?", newMpUUID).Take(&createdMp).Error
		if createdMp.ID > 0 {
			return &createdMp.ID, nil
		}
	}
	return nil, res.Error
}

func (r *ProkerV3Repository) UpdateMataProgramTahun(ctx context.Context, mpID int, masterTahunID int) error {
	return r.db.WithContext(ctx).Table("mata_programv2").Where("id = ?", mpID).Update("id_master_tahun", masterTahunID).Error
}

func (r *ProkerV3Repository) ResolveIndikatorID(ctx context.Context, indKinerja string) (*int, error) {
	indKinerja = strings.TrimSpace(indKinerja)
	if indKinerja == "" {
		return nil, nil
	}
	var mir struct {
		ID int
	}
	if _, err := uuid.Parse(indKinerja); err == nil {
		_ = r.db.WithContext(ctx).Table("master_indikator_renstra").Select("id").Where("uuid = ?", indKinerja).Take(&mir).Error
	} else {
		_ = r.db.WithContext(ctx).Table("master_indikator_renstra").Select("id").Where("indikator = ?", indKinerja).Take(&mir).Error
	}
	if mir.ID > 0 {
		return &mir.ID, nil
	}
	return nil, nil
}

func (r *ProkerV3Repository) SaveMatrixProkerScopes(ctx context.Context, scopes []domain.MatrixProkerScope) error {
	for i := range scopes {
		if err := r.db.WithContext(ctx).Create(&scopes[i]).Error; err != nil {
			return err
		}
	}
	return nil
}

func (r *ProkerV3Repository) SyncMataProgramForUpdate(ctx context.Context, prokerID uint, currentMpID *int, namaProg string, tahunStr string, fuID *int) (*int, error) {
	namaProg = strings.TrimSpace(namaProg)
	if currentMpID != nil && *currentMpID > 0 {
		var currentMp struct {
			ID          int
			MataProgram string
		}
		errMp := r.db.WithContext(ctx).Table("mata_programv2").
			Select("id, mata_program").
			Where("id = ?", *currentMpID).
			Take(&currentMp).Error

		if errMp == nil && currentMp.ID > 0 {
			var mt struct {
				ID int
			}
			tahunStr = strings.TrimSpace(tahunStr)
			if tahunStr != "" {
				_ = r.db.WithContext(ctx).Table("master_tahun").Select("id").Where("tahun = ?", tahunStr).Take(&mt).Error
				if mt.ID == 0 {
					newUUID := uuid.New().String()
					_ = r.db.WithContext(ctx).Exec("INSERT INTO master_tahun (uuid, tahun, status) VALUES (?, ?, 'aktif')", newUUID, tahunStr).Error
					_ = r.db.WithContext(ctx).Table("master_tahun").Select("id").Where("tahun = ?", tahunStr).Take(&mt).Error
				}
			}

			// Check if other prokers or template renstra mappings share this mata_program
			var otherUsageCount int64
			r.db.WithContext(ctx).Table("matrix_proker").
				Where("id_mata_program = ? AND id != ? AND deleted_at IS NULL", currentMp.ID, prokerID).
				Count(&otherUsageCount)

			var templateLinkCount int64
			r.db.WithContext(ctx).Table("mata_programv2_template_renstra").
				Where("id_mata_programv2 = ?", currentMp.ID).
				Count(&templateLinkCount)

			if otherUsageCount == 0 && templateLinkCount == 0 {
				// Only this standalone proker uses it, update in-place
				updateFields := map[string]interface{}{}
				if namaProg != "" {
					updateFields["mata_program"] = namaProg
				}
				if mt.ID > 0 {
					updateFields["id_master_tahun"] = mt.ID
				}
				if len(updateFields) > 0 {
					_ = r.db.WithContext(ctx).Table("mata_programv2").
						Where("id = ?", currentMp.ID).
						Updates(updateFields).Error
				}
				return currentMpID, nil
			} else if (namaProg != "" && !strings.EqualFold(strings.TrimSpace(currentMp.MataProgram), namaProg)) || (mt.ID > 0) {
				if mt.ID == 0 {
					mt.ID = 1
				}
				targetNamaProg := currentMp.MataProgram
				if namaProg != "" {
					targetNamaProg = namaProg
				}
				var existingWithNewName struct {
					ID int
				}
				errFind := r.db.WithContext(ctx).Table("mata_programv2").
					Select("id").
					Where("LOWER(TRIM(mata_program)) = LOWER(TRIM(?)) AND id_master_tahun = ? AND deleted_at IS NULL", targetNamaProg, mt.ID).
					Take(&existingWithNewName).Error

				if errFind == nil && existingWithNewName.ID > 0 {
					return &existingWithNewName.ID, nil
				}
				newMpUUID := uuid.New().String()
				_ = r.db.WithContext(ctx).Exec(
					"INSERT INTO mata_programv2 (uuid, id_master_tahun, mata_program) VALUES (?, ?, ?)",
					newMpUUID, mt.ID, targetNamaProg,
				).Error
				var createdMp struct {
					ID int
				}
				_ = r.db.WithContext(ctx).Table("mata_programv2").Select("id").Where("uuid = ?", newMpUUID).Take(&createdMp).Error
				if createdMp.ID > 0 {
					return &createdMp.ID, nil
				}
				return currentMpID, nil
			}
			return currentMpID, nil
		}
	} else if namaProg != "" {
		// No IdMataProgram on existing proker, find by name or create
		tahunStr = strings.TrimSpace(tahunStr)
		if tahunStr == "" {
			tahunStr = "2027"
		}
		var mt struct {
			ID int
		}
		_ = r.db.WithContext(ctx).Table("master_tahun").Select("id").Where("tahun = ?", tahunStr).Take(&mt).Error
		if mt.ID == 0 {
			mt.ID = 1
		}

		var existingMp struct {
			ID int
		}
		err := r.db.WithContext(ctx).Table("mata_programv2").
			Select("id").
			Where("LOWER(TRIM(mata_program)) = LOWER(TRIM(?)) AND id_master_tahun = ? AND deleted_at IS NULL", namaProg, mt.ID).
			Take(&existingMp).Error
		if err == nil && existingMp.ID > 0 {
			return &existingMp.ID, nil
		}

		newMpUUID := uuid.New().String()
		_ = r.db.WithContext(ctx).Exec(
			"INSERT INTO mata_programv2 (uuid, id_master_tahun, mata_program) VALUES (?, ?, ?)",
			newMpUUID, mt.ID, namaProg,
		).Error
		var createdMp struct {
			ID int
		}
		_ = r.db.WithContext(ctx).Table("mata_programv2").Select("id").Where("uuid = ?", newMpUUID).Take(&createdMp).Error
		if createdMp.ID > 0 {
			return &createdMp.ID, nil
		}
	}
	return currentMpID, nil
}

func (r *ProkerV3Repository) SyncAktivitasPIC(ctx context.Context, prokerID uint, pic string) error {
	return r.db.WithContext(ctx).Table("aktivitasv2").
		Where("id_matrik_proker = ?", prokerID).
		Update("PIC", strings.TrimSpace(pic)).Error
}

func (r *ProkerV3Repository) SyncScopesForUpdate(ctx context.Context, prokerID uint, scopes []domain.MatrixProkerScope, fallbackScope *domain.MatrixProkerScope) error {
	if len(scopes) > 0 {
		_ = r.db.WithContext(ctx).Where("id_matrix_proker = ?", prokerID).Delete(&domain.MatrixProkerScope{}).Error
		for i := range scopes {
			_ = r.db.WithContext(ctx).Create(&scopes[i]).Error
		}
		return nil
	}

	if fallbackScope != nil {
		var existingScope domain.MatrixProkerScope
		if err := r.db.WithContext(ctx).Where("id_matrix_proker = ?", prokerID).First(&existingScope).Error; err == nil {
			existingScope.IdMataProgram = fallbackScope.IdMataProgram
			if fallbackScope.IdIndikator != nil {
				existingScope.IdIndikator = fallbackScope.IdIndikator
			}
			if fallbackScope.TargetUnpak != "" {
				existingScope.TargetUnpak = fallbackScope.TargetUnpak
			}
			if fallbackScope.CapaianTerdahulu != "" {
				existingScope.CapaianTerdahulu = fallbackScope.CapaianTerdahulu
			}
			if fallbackScope.TargetUnit != "" {
				existingScope.TargetUnit = fallbackScope.TargetUnit
			}
			if fallbackScope.Output != "" {
				existingScope.Output = fallbackScope.Output
			}
			if fallbackScope.Outcome != "" {
				existingScope.Outcome = fallbackScope.Outcome
			}
			existingScope.UpdatedAt = time.Now()
			return r.db.WithContext(ctx).Save(&existingScope).Error
		}
		return r.db.WithContext(ctx).Create(fallbackScope).Error
	}
	return nil
}
