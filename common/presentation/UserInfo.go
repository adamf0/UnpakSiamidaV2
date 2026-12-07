package presentation

import (
	"strconv"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// extractActiveYear resolves the active year from headers, query params, or form values.
func extractActiveYear(c *fiber.Ctx) string {
	for _, h := range []string{"X-Active-Year", "X-Position-Year", "X-Tahun"} {
		if y := strings.TrimSpace(c.Get(h)); y != "" {
			return y
		}
	}
	for _, q := range []string{"filter_tahun", "tahun"} {
		if y := strings.TrimSpace(c.Query(q)); y != "" {
			return y
		}
	}
	if y := strings.TrimSpace(c.FormValue("tahun")); y != "" {
		return y
	}
	return ""
}

// resolveExtraRoleUnit picks a numeric IdFakultasUnit (> 0) matching the active role and year.
// Entries with IdFakultasUnit == 0 (e.g. university-wide evaluator/anggaran roles labeled
// "Seluruh Unit (Tingkat Universitas)") are ignored so they never overwrite a real unit ID.
func resolveExtraRoleUnit(extraRoles []ExtraRole, activeRole, activeYear string) (unitID string, unitName string) {
	role := strings.ToLower(strings.TrimSpace(activeRole))
	year := strings.TrimSpace(activeYear)

	match := func(targetRole string, requireYear bool) (string, string) {
		for _, r := range extraRoles {
			if r.IdFakultasUnit == 0 {
				continue
			}
			rRole := strings.ToLower(strings.TrimSpace(r.Role))
			if targetRole != "" && rRole != targetRole {
				continue
			}
			if requireYear && year != "" && strings.TrimSpace(r.Tahun) != "" && strings.TrimSpace(r.Tahun) != year {
				continue
			}
			return strconv.Itoa(int(r.IdFakultasUnit)), strings.TrimSpace(r.NamaFakultasUnit)
		}
		return "", ""
	}

	if role == "" {
		for _, candidate := range []string{"user", "auditee"} {
			if id, name := match(candidate, true); id != "" {
				return id, name
			}
		}
		for _, candidate := range []string{"user", "auditee"} {
			if id, name := match(candidate, false); id != "" {
				return id, name
			}
		}
		return "", ""
	}

	if id, name := match(role, true); id != "" {
		return id, name
	}
	if id, name := match(role, false); id != "" {
		return id, name
	}

	// Legacy auditee accounts have usersv3.level == "user" with renstra role "auditee".
	if role == "user" {
		if id, name := match("auditee", true); id != "" {
			return id, name
		}
		if id, name := match("auditee", false); id != "" {
			return id, name
		}
	}

	return "", ""
}

// GetUserInfo extracts the active user role/level and fakultas_unit from Fiber context, headers, locals, or request params.
func GetUserInfo(c *fiber.Ctx) (level string, fakultasUnit string) {
	explicitRole := false
	if hLevel := strings.ToLower(strings.TrimSpace(c.Get("X-Active-Role"))); hLevel != "" {
		level = hLevel
		explicitRole = true
	} else if hLevel := strings.ToLower(strings.TrimSpace(c.Get("X-Level"))); hLevel != "" {
		level = hLevel
		explicitRole = true
	}

	if level == "" {
		if lvl, ok := c.Locals("level").(string); ok && lvl != "" {
			level = strings.ToLower(strings.TrimSpace(lvl))
		}
	}
	if fu, ok := c.Locals("fakultas_unit").(string); ok && fu != "" {
		fakultasUnit = strings.TrimSpace(fu)
	}

	if level == "" {
		level = strings.ToLower(strings.TrimSpace(c.FormValue("level")))
		if level == "" {
			level = strings.ToLower(strings.TrimSpace(c.Query("level")))
		}
	}

	if u, ok := c.Locals("user").(*Account); ok && u != nil {
		if !explicitRole && (level == "" || level == "user") {
			for _, r := range u.ExtraRole {
				rRole := strings.ToLower(strings.TrimSpace(r.Role))
				if rRole == "upml" || rRole == "upmf" || rRole == "upms" {
					level = rRole
					break
				}
			}
		}

		if fakultasUnit == "" || fakultasUnit == "0" || fakultasUnit == "-1" {
			if fuID, _ := resolveExtraRoleUnit(u.ExtraRole, level, extractActiveYear(c)); fuID != "" {
				fakultasUnit = fuID
			}
		}
		return level, fakultasUnit
	}

	if fakultasUnit == "" {
		fakultasUnit = strings.TrimSpace(c.FormValue("fakultas_unit"))
		if fakultasUnit == "" {
			fakultasUnit = strings.TrimSpace(c.FormValue("target"))
		}
		if fakultasUnit == "" {
			fakultasUnit = strings.TrimSpace(c.Query("filter_fakultas_unit"))
		}
		if fakultasUnit == "" {
			fakultasUnit = strings.TrimSpace(c.Query("fakultas_unit"))
		}
		if fakultasUnit == "" {
			fakultasUnit = strings.TrimSpace(c.Query("target"))
		}
	}

	return level, fakultasUnit
}
