package infrastructure

import (
	commondomainTahunRenstra "UnpakSiamida/common/domain"
	domainTahunRenstra "UnpakSiamida/modules/tahunrenstra/domain"
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"gorm.io/gorm"
)

type TahunRenstraRepository struct {
	db             *gorm.DB
	defaultCacheMu sync.RWMutex
	defaultCache   []domainTahunRenstra.TahunRenstra
	defaultTotal   int64
	defaultCacheAt time.Time
}

func NewTahunRenstraRepository(db *gorm.DB) domainTahunRenstra.ITahunRenstraRepository {
	return &TahunRenstraRepository{db: db}
}

// ------------------------
// GET ACTIVE
// ------------------------
func (r *TahunRenstraRepository) GetActive(ctx context.Context) (*domainTahunRenstra.TahunRenstra, error) {
	var TahunRenstra domainTahunRenstra.TahunRenstra

	tahunNow := strconv.Itoa(time.Now().Year())

	err := r.db.WithContext(ctx).
		Where("tahun = ?", tahunNow).
		Order("tahun DESC").
		First(&TahunRenstra).Error

	// if errors.Is(err, gorm.ErrRecordNotFound) {
	// 	return nil, nil
	// }

	if err != nil {
		return nil, err
	}

	return &TahunRenstra, nil
}

var allowedSearchColumns = map[string]string{
	// key:param -> db column
	"tahun":  "tahun",
	"status": "status", //masalah COLLATE utf8mb4_unicode_ci jika filter aktif
}

// ------------------------
// GET ALL
// ------------------------
func (r *TahunRenstraRepository) GetAll(
	ctx context.Context,
	search string,
	searchFilters []commondomainTahunRenstra.SearchFilter,
	page, limit *int,
) ([]domainTahunRenstra.TahunRenstra, int64, error) {

	var TahunRenstras = make([]domainTahunRenstra.TahunRenstra, 0)
	var total int64

	// shortcut: 5-minute in-memory cache for unfiltered GetAll; invalidate if v_tahun_renstra updates need instant visibility
	isDefaultQuery := strings.TrimSpace(search) == "" && len(searchFilters) == 0 && (page == nil || limit == nil || *limit <= 0)
	if isDefaultQuery {
		const tahunCacheTTL = 5 * time.Minute
		r.defaultCacheMu.RLock()
		if len(r.defaultCache) > 0 && time.Since(r.defaultCacheAt) < tahunCacheTTL {
			out := make([]domainTahunRenstra.TahunRenstra, len(r.defaultCache))
			copy(out, r.defaultCache)
			tot := r.defaultTotal
			r.defaultCacheMu.RUnlock()
			return out, tot, nil
		}
		r.defaultCacheMu.RUnlock()
	}

	db := r.db.WithContext(ctx).Model(&domainTahunRenstra.TahunRenstra{})
	db = db.Where("status COLLATE utf8mb4_unicode_ci IN ('active', 'no-active')")
	db = db.Where("tahun IS NOT NULL AND tahun != 0")

	// -------------------------------
	// SEARCH FILTERS (ADVANCED)
	// -------------------------------
	if len(searchFilters) > 0 {
		for _, f := range searchFilters {
			field := strings.TrimSpace(strings.ToLower(f.Field))
			operator := strings.TrimSpace(strings.ToLower(f.Operator))

			var value string
			if f.Value != nil {
				value = strings.TrimSpace(*f.Value)
			} else {
				value = "" // nil dianggap kosong
			}

			// if value == "" {
			// 	continue
			// }

			// Validate allowed column
			col, ok := allowedSearchColumns[field]
			if !ok {
				continue // skip unknown field
			}

			switch operator {
			case "eq":
				db = db.Where(fmt.Sprintf("%s = ?", col), value)
			case "neq":
				db = db.Where(fmt.Sprintf("%s <> ?", col), value)
			case "like":
				db = db.Where(fmt.Sprintf("%s LIKE ?", col), "%"+value+"%")
			case "gt":
				db = db.Where(fmt.Sprintf("%s > ?", col), value)
			case "gte":
				db = db.Where(fmt.Sprintf("%s >= ?", col), value)
			case "lt":
				db = db.Where(fmt.Sprintf("%s < ?", col), value)
			case "lte":
				db = db.Where(fmt.Sprintf("%s <= ?", col), value)
			case "in":
				db = db.Where(fmt.Sprintf("%s IN (?)", col), strings.Split(value, ","))
			default:
				// default fallback → LIKE
				db = db.Where(fmt.Sprintf("%s LIKE ?", col), "%"+value+"%")
			}
		}

	}
	if strings.TrimSpace(search) != "" {

		// -------------------------------
		// GLOBAL SEARCH
		// -------------------------------
		like := "%" + search + "%"
		var orParts []string
		var params []interface{}

		for _, col := range allowedSearchColumns {
			orParts = append(orParts, fmt.Sprintf("%s LIKE ?", col))
			params = append(params, like)
		}

		db = db.Where("("+strings.Join(orParts, " OR ")+")", params...)
	}

	// -------------------------------
	// COUNT & PAGINATION
	// -------------------------------
	isPaginated := page != nil && limit != nil && *limit > 0
	if isPaginated {
		if err := db.Count(&total).Error; err != nil {
			return nil, 0, err
		}
		p := *page
		l := *limit

		if p < 1 {
			p = 1
		}

		offset := (p - 1) * l
		db = db.Offset(offset).Limit(l)
	}

	// -------------------------------
	// EXECUTE QUERY
	// -------------------------------
	if err := db.Order("tahun DESC").Find(&TahunRenstras).Error; err != nil {
		return nil, 0, err
	}
	if !isPaginated {
		total = int64(len(TahunRenstras))
	}

	// Pastikan tahun 2023 selalu muncul di list
	has2023 := false
	for _, t := range TahunRenstras {
		if t.Tahun == "2023" {
			has2023 = true
			break
		}
	}
	if !has2023 {
		TahunRenstras = append(TahunRenstras, domainTahunRenstra.TahunRenstra{
			Tahun:  "2023",
			Status: "no-active",
		})
		total++
	}

	// Pastikan tahun-tahun dari userv3_abac juga muncul di list
	var abacYears []string
	_ = r.db.WithContext(ctx).Table("userv3_abac").
		Distinct("tahun").
		Where("tahun IS NOT NULL AND tahun != '' AND role IN ('upms', 'upmf', 'upml')").
		Pluck("tahun", &abacYears).Error

	existingYearMap := make(map[string]bool)
	for _, t := range TahunRenstras {
		existingYearMap[t.Tahun] = true
	}

	for _, y := range abacYears {
		y = strings.TrimSpace(y)
		if y != "" && !existingYearMap[y] {
			existingYearMap[y] = true
			TahunRenstras = append([]domainTahunRenstra.TahunRenstra{{
				Tahun:  y,
				Status: "active",
			}}, TahunRenstras...)
			total++
		}
	}

	if isDefaultQuery {
		r.defaultCacheMu.Lock()
		r.defaultCache = make([]domainTahunRenstra.TahunRenstra, len(TahunRenstras))
		copy(r.defaultCache, TahunRenstras)
		r.defaultTotal = total
		r.defaultCacheAt = time.Now()
		r.defaultCacheMu.Unlock()
	}

	return TahunRenstras, total, nil
}

