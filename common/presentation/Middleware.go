package presentation

import (
	"context"
	"errors"
	"html"
	"io"
	"net"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	commoninfra "UnpakSiamida/common/infrastructure"
	"encoding/json"
	"log"
	"net/http"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/gofiber/fiber/v2/middleware/compress"
	"github.com/gofiber/websocket/v2"
	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/text/unicode/norm"
)

// =======================
// CONFIG
// =======================
var jwtSecret = []byte("secret")

type HeaderSecurityConfig struct {
	BlacklistedHeaderNames map[string]bool
	AllowDomains           []string
	MaxHeaderLen           int
	ResolveAndCheck        bool
	LookupTimeout          time.Duration
	BlockedCIDRs           []string
}

func DefaultBlacklistedHeaderNames() map[string]bool {
	names := []string{
		"x-forwarded-for", "x-forwarded-host", "forwarded", "forwarded-host",
		"x-forwarded-proto", "x-forwarded-port", "x-forwarded-scheme",
		"x-real-ip", "client-ip", "true-client-ip", "cf-connecting-ip",
		"x-remote-ip", "x-originating-ip",
		"x-original-host", "via", "x-via",
		"host", "x-host", "x-rewrite-url", "x-original-url",
		"x-request-url", "x-request-uri", "redirect", "location",
		"authorization", "proxy-authorization", "x-api-key",
		"metadata", "x-aws-ec2-metadata", "referer",
	}
	out := map[string]bool{}
	for _, v := range names {
		out[strings.ToLower(v)] = true
	}
	return out
}

func DefaultHeaderSecurityConfig() *HeaderSecurityConfig {
	return &HeaderSecurityConfig{
		BlacklistedHeaderNames: DefaultBlacklistedHeaderNames(),
		AllowDomains: []string{
			"siamida.unpak.ac.id",
			"v3siamida.unpak.ac.id",
			"unpak.ac.id",
			"localhost",
			"localhost:3000",
			"localhost:5173",
			"127.0.0.1",
			"thunderclient.com",
		},
		MaxHeaderLen:    8192,
		ResolveAndCheck: false,
		LookupTimeout:   1 * time.Second,
		BlockedCIDRs:    []string{},
	}
}

// =======================
// REGEX
// =======================

var (
	crlfRe      = regexp.MustCompile(`[\r\n]`)
	nullRe      = regexp.MustCompile(`\x00`)
	protoRe     = regexp.MustCompile(`(?i)^(javascript|data|vbscript|file|view-source):`)
	punyRe      = regexp.MustCompile(`(?i)xn--[a-z0-9-]+`)
	zeroWidthRe = regexp.MustCompile(`[\x{200B}\x{200C}\x{200D}\x{2060}\x{FEFF}]`)
	hostExtract = regexp.MustCompile(`(?i)(?:https?://)?([a-z0-9\.\-]+\.[a-z]{2,})(:\d+)?`)
)

type Account struct {
	UUID             string      `json:"UUID"`
	NidnUsername     string      `json:"Username"`
	Password         string      `json:"Password"`
	Level            string      `json:"Level"`
	Name             string      `json:"Name"`
	Email            string      `json:"Email"`
	FakultasUnit     string      `json:"FakultasUnit"`
	NamaFakultasUnit string      `json:"NamaFakultasUnit,omitempty"`
	ExtraRole        []ExtraRole `gorm:"-" json:"ExtraRole,omitempty"`
}
type ExtraRole struct {
	Tahun            string `json:"tahun"`
	Role             string `json:"role"`
	IdFakultasUnit   uint   `json:"id_fakultas_unit,omitempty"`
	NamaFakultasUnit string `json:"nama_fakultas_unit,omitempty"`
}

func (a *Account) UnmarshalJSON(data []byte) error {
	type Alias Account
	aux := &struct {
		UuidLower             *string     `json:"uuid"`
		NidnUsernameLower     *string     `json:"nidn_username"`
		PasswordLower         *string     `json:"password"`
		LevelLower            *string     `json:"level"`
		NameLower             *string     `json:"name"`
		EmailLower            *string     `json:"email"`
		FakultasUnitLower     *string     `json:"fakultas_unit"`
		NamaFakultasUnitLower *string     `json:"nama_fakultas_unit"`
		ExtraRoleLower        []ExtraRole `json:"extrarole,omitempty"`
		ExtraRoleSnake        []ExtraRole `json:"extra_role,omitempty"`
		*Alias
	}{
		Alias: (*Alias)(a),
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if a.UUID == "" && aux.UuidLower != nil {
		a.UUID = *aux.UuidLower
	}
	if a.NidnUsername == "" && aux.NidnUsernameLower != nil {
		a.NidnUsername = *aux.NidnUsernameLower
	}
	if a.Level == "" && aux.LevelLower != nil {
		a.Level = *aux.LevelLower
	}
	if a.Name == "" && aux.NameLower != nil {
		a.Name = *aux.NameLower
	}
	if a.Email == "" && aux.EmailLower != nil {
		a.Email = *aux.EmailLower
	}
	if a.FakultasUnit == "" && aux.FakultasUnitLower != nil {
		a.FakultasUnit = *aux.FakultasUnitLower
	}
	if a.NamaFakultasUnit == "" && aux.NamaFakultasUnitLower != nil {
		a.NamaFakultasUnit = *aux.NamaFakultasUnitLower
	}
	if len(a.ExtraRole) == 0 && len(aux.ExtraRoleLower) > 0 {
		a.ExtraRole = aux.ExtraRoleLower
	} else if len(a.ExtraRole) == 0 && len(aux.ExtraRoleSnake) > 0 {
		a.ExtraRole = aux.ExtraRoleSnake
	}
	return nil
}

// =======================
// MIDDLEWARE
// =======================
const logCommonTokenLabel = "common.token"
const logCommonRbac = "common.rbac"

func HeaderSecurityMiddleware(cfg *HeaderSecurityConfig) fiber.Handler {
	if cfg == nil {
		cfg = DefaultHeaderSecurityConfig()
	}

	blocked := parseBlockedCIDRs(cfg.BlockedCIDRs)

	return func(c *fiber.Ctx) error {
		isWS := strings.HasPrefix(c.Path(), "/ws")

		for name, vals := range c.GetReqHeaders() {
			for _, val := range vals {

				if err := validateHeaderLength(name, val, cfg); err != nil {
					return badRequest(c, err)
				}

				if err := validateControlChars(name, val); err != nil {
					return badRequest(c, err)
				}

				decoded := normalizeHeader(val)

				if err := validateProtocol(name, decoded); err != nil {
					return badRequest(c, err)
				}

				if err := validatePunycode(name, decoded); err != nil {
					return badRequest(c, err)
				}

				if err := validateZeroWidth(name, val); err != nil {
					return badRequest(c, err)
				}

				if !isWS {
					if err := validateURLDomain(decoded, cfg, blocked); err != nil {
						return badRequest(c, err)
					}
				}

				if err := validateHostHeader(name, decoded, cfg); err != nil {
					return badRequest(c, err)
				}
			}
		}

		if !isWS {
			if err := validateEmbeddedDomains(c, cfg); err != nil {
				return badRequest(c, err)
			}
		}

		return c.Next()
	}
}

// =======================
// VALIDATION HELPERS
// =======================

func validateHeaderLength(name, val string, cfg *HeaderSecurityConfig) error {
	if len(val) > cfg.MaxHeaderLen {
		return commoninfra.NewResponseError("common.check[A+1]", "header too long: "+name)
	}
	return nil
}

func validateControlChars(name, val string) error {
	if crlfRe.MatchString(val) || nullRe.MatchString(val) {
		return commoninfra.NewResponseError("common.check[A+2]", "header ctrl char: "+name)
	}
	return nil
}

func normalizeHeader(val string) string {
	decoded := multiUnescape(html.UnescapeString(val), 3)
	decoded = zeroWidthRe.ReplaceAllString(decoded, "")
	return norm.NFKC.String(decoded)
}

func validateProtocol(name, decoded string) error {
	if protoRe.MatchString(decoded) {
		return commoninfra.NewResponseError("common.check[A+3]", "protocol attack: "+name)
	}
	return nil
}

func validatePunycode(name, decoded string) error {
	if punyRe.MatchString(decoded) {
		return commoninfra.NewResponseError("common.check[A+4]", "punycode forbidden: "+name)
	}
	return nil
}

func validateZeroWidth(name, val string) error {
	if zeroWidthRe.MatchString(val) {
		return commoninfra.NewResponseError("common.check[A+5]", "zero width attack: "+name)
	}
	return nil
}

func validateURLDomain(decoded string, cfg *HeaderSecurityConfig, blocked []*net.IPNet) error {
	u, err := url.Parse(decoded)
	if err != nil || u.Host == "" {
		return nil
	}

	host := u.Hostname()

	if !domainAllowed(host, cfg.AllowDomains) {
		return commoninfra.NewResponseError("common.check[A+6]", "domain not allowed: "+host)
	}

	if cfg.ResolveAndCheck {
		if err := resolveAndCheckIP(host, cfg.LookupTimeout, blocked); err != nil {
			return err
		}
	}

	return nil
}

func resolveAndCheckIP(host string, timeout time.Duration, blocked []*net.IPNet) error {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", host)

	for _, ip := range ips {
		if ipInNets(ip, blocked) {
			return commoninfra.NewResponseError("common.check[A+7]", "domain resolves to forbidden IP: "+host)
		}
	}

	return nil
}

func validateHostHeader(name, decoded string, cfg *HeaderSecurityConfig) error {
	if strings.ToLower(name) != "host" {
		return nil
	}

	if !domainAllowed(decoded, cfg.AllowDomains) {
		return commoninfra.NewResponseError("common.check[A+8]", "host header spoof: "+decoded)
	}
	return nil
}

func validateEmbeddedDomains(c *fiber.Ctx, cfg *HeaderSecurityConfig) error {

	urlHeaders := []string{
		"referer", "origin", "location", "refferer",
		"referrer", "redirect", "url", "http-url",
		"x-rewrite-url", "x-http-destinationurl",
		"x-http-host-override", "x-forwarded-host",
	}

	for _, h := range urlHeaders {
		val := c.Get(h)
		if val == "" {
			continue
		}

		decoded := normalizeHeader(val)
		hosts := extractHostsFromText(decoded)

		for _, host := range hosts {
			if !domainAllowed(host, cfg.AllowDomains) {
				return commoninfra.NewResponseError(
					"common.check[A+9]",
					"embedded domain not allowed: "+host,
				)
			}
		}
	}

	return nil
}

// =======================
// UTILITIES
// =======================

func badRequest(c *fiber.Ctx, err error) error {
	return c.Status(400).JSON(err)
}

func parseBlockedCIDRs(cidrs []string) []*net.IPNet {
	var blocked []*net.IPNet
	for _, c := range cidrs {
		_, ipnet, err := net.ParseCIDR(c)
		if err == nil {
			blocked = append(blocked, ipnet)
		}
	}
	return blocked
}

func JWTMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		tokenStr, err := extractBearerToken(c)
		if err != nil {
			return err
		}
		if tokenStr == "" {
			return nil
		}

		token, err := parseJWT(tokenStr)
		if err != nil {
			return c.Status(400).
				JSON(commoninfra.NewResponseError(logCommonTokenLabel, err.Error()))
		}

		claims, err := validateClaims(token)
		if err != nil {
			return c.Status(400).
				JSON(commoninfra.NewResponseError(logCommonTokenLabel, err.Error()))
		}

		injectRequestValues(c, claims, tokenStr)

		return c.Next()
	}
}

func extractBearerToken(c *fiber.Ctx) (string, error) {
	authHeader := strings.TrimSpace(c.Get("Authorization"))
	log.Printf("Authorization header: %s", authHeader)

	if authHeader == "" {
		log.Println("Authorization header missing")
		return "", c.Status(400).
			JSON(commoninfra.NewResponseError(logCommonRbac, "authorization header missing"))
	}

	parts := strings.Split(authHeader, " ")
	if len(parts) != 2 || strings.ToLower(parts[0]) != "bearer" {
		log.Println("Invalid authorization header format")
		return "", c.Status(400).
			JSON(commoninfra.NewResponseError(logCommonRbac, "authorization header format must be Bearer token"))
	}

	token := strings.TrimSpace(parts[1])
	if token == "" || token == "undefined" || token == "null" {
		log.Println("Authorization token is invalid or missing")
		return "", c.Status(400).
			JSON(commoninfra.NewResponseError(logCommonRbac, "authorization token is invalid"))
	}

	log.Printf("Token: %s", token)
	return token, nil
}

func parseJWT(tokenStr string) (*jwt.Token, error) {
	token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, errors.New("invalid signing method")
		}
		return jwtSecret, nil
	})

	if err != nil {
		return nil, fiber.NewError(400, err.Error())
	}

	if !token.Valid {
		return nil, fiber.NewError(400, "invalid token")
	}

	return token, nil
}

func validateClaims(token *jwt.Token) (jwt.MapClaims, error) {
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return nil, fiber.NewError(400, "invalid token claims")
	}

	if exp, ok := claims["exp"].(float64); ok {
		if int64(exp) < time.Now().Unix() {
			return nil, fiber.NewError(400, "token expired")
		}
	}

	return claims, nil
}

func injectRequestValues(c *fiber.Ctx, claims jwt.MapClaims, tokenStr string) {
	if sid, ok := claims["sid"].(string); ok {
		c.Locals("sid", sid)
		c.Request().PostArgs().Set("sid", sid)
	}

	c.Request().PostArgs().Set("token", tokenStr)
}

func getTahun(c *fiber.Ctx) string {
	if t := c.Params("tahun"); t != "" {
		return t
	}
	if t := c.Query("ctxtahun"); t != "" {
		return t
	}
	if t := c.Query("tahun"); t != "" {
		return t
	}
	if t := c.FormValue("tahun"); t != "" {
		return t
	}
	if t := c.Get("X-Position-Year"); t != "" {
		return t
	}
	if t := c.Get("X-Tahun"); t != "" {
		return t
	}
	return ""
}

func hasAnyRoleInWhitelist(user *Account, whitelist []string) bool {
	if user == nil {
		return false
	}
	if roleInWhitelist(user.Level, whitelist) {
		return true
	}
	for _, r := range user.ExtraRole {
		if roleInWhitelist(r.Role, whitelist) {
			return true
		}
	}
	return false
}

func RBACMiddleware(whitelist []string, whoamiURL string) fiber.Handler {
	return func(c *fiber.Ctx) error {

		token, err := extractBearerToken(c)
		if err != nil {
			return err
		}
		if token == "" {
			return nil
		}

		user, err := resolveWhoAmI(token, whoamiURL, c)
		if err != nil {
			return err
		}
		if user == nil {
			return nil
		}

		path := strings.ToLower(c.Path())
		isUserRoute := strings.HasPrefix(path, "/user") || strings.HasPrefix(path, "/users")
		if !isUserRoute {
			if !isAdmin(user) {
				c.Request().PostArgs().Set("fakultas_unit", user.FakultasUnit)
				c.Request().PostArgs().Set("target", user.FakultasUnit)
			} else {
				if len(c.Request().PostArgs().Peek("fakultas_unit")) == 0 && user.FakultasUnit != "" {
					c.Request().PostArgs().Set("fakultas_unit", user.FakultasUnit)
				}
				if len(c.Request().PostArgs().Peek("target")) == 0 && user.FakultasUnit != "" {
					c.Request().PostArgs().Set("target", user.FakultasUnit)
				}
			}
			if len(c.Request().PostArgs().Peek("level")) == 0 {
				c.Request().PostArgs().Set("level", user.Level)
			}
			if len(c.Request().PostArgs().Peek("username")) == 0 {
				c.Request().PostArgs().Set("username", user.NidnUsername)
			}
			if len(c.Request().PostArgs().Peek("name")) == 0 {
				c.Request().PostArgs().Set("name", user.Name)
			}
			if len(c.Request().PostArgs().Peek("user_uuid")) == 0 {
				c.Request().PostArgs().Set("user_uuid", user.UUID)
			}
		}

		c.Locals("user", user)
		c.Locals("fakultas_unit", user.FakultasUnit)
		c.Locals("target", user.FakultasUnit)
		c.Locals("level", user.Level)

		if activeRole := strings.ToLower(strings.TrimSpace(c.Get("X-Active-Role"))); activeRole != "" {
			c.Locals("level", activeRole)
		} else if activeRole := strings.ToLower(strings.TrimSpace(c.Get("X-Level"))); activeRole != "" {
			c.Locals("level", activeRole)
		}

		currentLevel := ""
		if lvl, ok := c.Locals("level").(string); ok {
			currentLevel = strings.ToLower(strings.TrimSpace(lvl))
		}
		if currentLevel == "" {
			currentLevel = strings.ToLower(strings.TrimSpace(user.Level))
		}

		activeYear := strings.TrimSpace(c.Get("X-Active-Year"))
		if activeYear == "" {
			activeYear = strings.TrimSpace(c.Get("X-Position-Year"))
		}
		if activeYear == "" {
			activeYear = strings.TrimSpace(c.Query("filter_tahun"))
		}
		if activeYear == "" {
			activeYear = strings.TrimSpace(c.Query("tahun"))
		}

		activeUnit := strings.TrimSpace(c.Get("X-Active-Unit"))
		if activeUnit != "" {
			c.Locals("fakultas_unit", activeUnit)
			c.Locals("target", activeUnit)
			c.Request().PostArgs().Set("fakultas_unit", activeUnit)
			c.Request().PostArgs().Set("target", activeUnit)
		} else if len(user.ExtraRole) > 0 {
			matchedExtraRole := false
			for _, r := range user.ExtraRole {
				if currentLevel != "" && !strings.EqualFold(r.Role, currentLevel) && currentLevel != "user" {
					continue
				}
				if activeYear != "" && r.Tahun != "" && r.Tahun != activeYear {
					continue
				}
				if r.IdFakultasUnit > 0 {
					fuStr := strconv.Itoa(int(r.IdFakultasUnit))
					c.Locals("fakultas_unit", fuStr)
					c.Locals("target", fuStr)
					c.Request().PostArgs().Set("fakultas_unit", fuStr)
					c.Request().PostArgs().Set("target", fuStr)
					if r.NamaFakultasUnit != "" {
						c.Locals("nama_fakultas_unit", r.NamaFakultasUnit)
					}
					matchedExtraRole = true
					break
				} else if r.NamaFakultasUnit != "" {
					c.Locals("fakultas_unit", r.NamaFakultasUnit)
					c.Locals("target", r.NamaFakultasUnit)
					c.Request().PostArgs().Set("fakultas_unit", r.NamaFakultasUnit)
					c.Request().PostArgs().Set("target", r.NamaFakultasUnit)
					matchedExtraRole = true
					break
				}
			}
			if !matchedExtraRole && (user.FakultasUnit == "" || c.Locals("fakultas_unit") == "") {
				for _, r := range user.ExtraRole {
					if r.IdFakultasUnit > 0 {
						fuStr := strconv.Itoa(int(r.IdFakultasUnit))
						c.Locals("fakultas_unit", fuStr)
						c.Locals("target", fuStr)
						c.Request().PostArgs().Set("fakultas_unit", fuStr)
						c.Request().PostArgs().Set("target", fuStr)
						break
					}
				}
			}
		}

		if isAdmin(user) {
			log.Println("[RBAC] User is admin, access granted")
			return c.Next()
		}

		tahun := getTahun(c)
		if tahun == "" {
			if len(whitelist) == 0 || hasAnyRoleInWhitelist(user, whitelist) || (currentLevel != "" && roleInWhitelist(currentLevel, whitelist)) {
				log.Println("[RBAC] Access granted without tahun")
				return c.Next()
			}
			log.Println("[RBAC] Access denied: role not in whitelist")
			return c.Status(400).
				JSON(commoninfra.NewResponseError(logCommonRbac, "Access denied"))
		}

		tahun, err = validateTahun(c)
		if err != nil {
			return err
		}

		hasAccess, grantedAccess := checkRoleAccess(user, tahun, whitelist)
		if !hasAccess && (roleInWhitelist(user.Level, whitelist) || (currentLevel != "" && roleInWhitelist(currentLevel, whitelist))) {
			hasAccess = true
		}

		if !hasAccess {
			log.Println("[RBAC] Access denied")
			return c.Status(400).
				JSON(commoninfra.NewResponseError(logCommonRbac, "Access denied"))
		}

		c.Request().PostArgs().Set("grantedaccess", strings.Join(grantedAccess, ", "))
		log.Println("[RBAC] Middleware passed, continue to handler")

		return c.Next()
	}
}

//
// ========================
// WHOAMI RESOLVER & CALL
// ========================
//

type WhoAmIResolver func(ctx context.Context, sid string) (*Account, error)

var (
	whoAmIResolverMu    sync.RWMutex
	localWhoAmIResolver WhoAmIResolver
	whoamiHTTPClient    = &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{
			MaxIdleConns:        100,
			MaxIdleConnsPerHost: 100,
			IdleConnTimeout:     90 * time.Second,
		},
	}
)

// RegisterWhoAmIResolver registers an in-process resolver for modular monolith mode.
// Leave unregistered (or set WHOAMI_REMOTE_URL) when the account module runs as a separate HTTP service.
func RegisterWhoAmIResolver(fn WhoAmIResolver) {
	whoAmIResolverMu.Lock()
	localWhoAmIResolver = fn
	whoAmIResolverMu.Unlock()
}

func getWhoAmIResolver() WhoAmIResolver {
	whoAmIResolverMu.RLock()
	fn := localWhoAmIResolver
	whoAmIResolverMu.RUnlock()
	return fn
}

func resolveWhoAmI(token, whoamiURL string, c *fiber.Ctx) (*Account, error) {
	if remoteURL := strings.TrimSpace(os.Getenv("WHOAMI_REMOTE_URL")); remoteURL != "" {
		return fetchWhoAmI(token, remoteURL, c)
	}

	if resolver := getWhoAmIResolver(); resolver != nil {
		sid, _ := c.Locals("sid").(string)
		sid = strings.TrimSpace(sid)
		if sid == "" {
			parsedToken, err := parseJWT(token)
			if err != nil {
				return nil, c.Status(400).
					JSON(commoninfra.NewResponseError(logCommonTokenLabel, err.Error()))
			}
			claims, err := validateClaims(parsedToken)
			if err != nil {
				return nil, c.Status(400).
					JSON(commoninfra.NewResponseError(logCommonTokenLabel, err.Error()))
			}
			if claimSID, ok := claims["sid"].(string); ok {
				sid = strings.TrimSpace(claimSID)
				if sid != "" {
					c.Locals("sid", sid)
				}
			}
		}
		if sid == "" {
			return nil, c.Status(400).
				JSON(commoninfra.NewResponseError(logCommonTokenLabel, "invalid token claims"))
		}

		ctx := c.UserContext()
		if ctx == nil {
			ctx = context.Background()
		}
		user, err := resolver(ctx, sid)
		if err != nil {
			return nil, commoninfra.HandleError(c, err)
		}
		if user == nil {
			return nil, c.Status(fiber.StatusUnauthorized).
				JSON(commoninfra.NewResponseError(logCommonRbac, "unauthorized"))
		}
		return user, nil
	}

	return fetchWhoAmI(token, whoamiURL, c)
}

func fetchWhoAmI(token, whoamiURL string, c *fiber.Ctx) (*Account, error) {
	ctx := c.UserContext()
	if ctx == nil {
		ctx = context.Background()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", whoamiURL, nil)
	if err != nil {
		log.Printf("[RBAC] Failed to create request: %v", err)
		return nil, c.Status(500).
			JSON(commoninfra.NewResponseError(logCommonRbac, "Failed to create request: "+err.Error()))
	}

	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := whoamiHTTPClient.Do(req)
	if err != nil {
		log.Printf("[RBAC] Failed to call whoami: %v", err)
		return nil, c.Status(500).
			JSON(commoninfra.NewResponseError(logCommonRbac, "Failed to call whoami: "+err.Error()))
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	log.Printf("[RBAC] Whoami response status: %d, body: %s", resp.StatusCode, string(body))

	if resp.StatusCode != 200 {
		return nil, handleWhoAmIError(body, c, resp.StatusCode)
	}

	var user Account
	if err := json.Unmarshal(body, &user); err != nil {
		log.Printf("[RBAC] Failed to parse whoami response: %v", err)
		return nil, c.Status(400).
			JSON(commoninfra.NewResponseError(logCommonRbac, "Failed to parse whoami response"))
	}

	log.Printf("[RBAC] Whoami user: %+v", user)
	return &user, nil
}

func handleWhoAmIError(body []byte, c *fiber.Ctx, statusCode int) error {
	var errResp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}

	if statusCode <= 0 {
		statusCode = fiber.StatusUnauthorized
	}

	if err := json.Unmarshal(body, &errResp); err == nil && errResp.Message != "" {
		log.Printf("[RBAC] Whoami error code: %s, message: %s", errResp.Code, errResp.Message)
		return c.Status(statusCode).
			JSON(commoninfra.NewResponseError(errResp.Code, errResp.Message))
	}

	log.Println("[RBAC] Whoami response not JSON or invalid format")
	return c.Status(statusCode).
		JSON(commoninfra.NewResponseError(logCommonRbac, "Invalid format response"))
}

//
// ========================
// VALIDATION
// ========================
//

func isAdmin(user *Account) bool {
	if user == nil {
		return false
	}
	return user.Level == "admin"
}

func validateTahun(c *fiber.Ctx) (string, error) {
	tahun := getTahun(c)
	log.Printf("[RBAC] Tahun: %s", tahun)

	if tahun == "" {
		return "", c.Status(400).
			JSON(commoninfra.NewResponseError(logCommonRbac, "Query parameter 'tahun' is required"))
	}

	tahunInt, err := strconv.Atoi(tahun)
	if err != nil || tahunInt < 2000 {
		return "", c.Status(400).
			JSON(commoninfra.NewResponseError(logCommonRbac, "Query parameter 'tahun' invalid"))
	}

	return tahun, nil
}

//
// ========================
// ROLE CHECK
// ========================
//

func checkRoleAccess(user *Account, tahun string, whitelist []string) (bool, []string) {
	if user == nil {
		return false, nil
	}
	grantedAccess := []string{}

	for _, r := range user.ExtraRole {
		key := r.Tahun + "#" + r.Role
		grantedAccess = append(grantedAccess, key)

		if r.Tahun != tahun {
			continue
		}

		role := strings.ToLower(strings.TrimSpace(r.Role))
		if roleInWhitelist(role, whitelist) {
			log.Printf("[RBAC] User has role '%s' for tahun %s, access granted", r.Role, r.Tahun)
			return true, grantedAccess
		}
	}

	return false, grantedAccess
}

func roleInWhitelist(role string, whitelist []string) bool {
	roleLower := strings.ToLower(strings.TrimSpace(role))
	for _, w := range whitelist {
		wLower := strings.ToLower(strings.TrimSpace(w))
		if roleLower == wLower {
			return true
		}
		if roleLower == "user" && (wLower == "auditee" || wLower == "unit" || wLower == "fakultas") {
			return true
		}
		if (roleLower == "auditee" || roleLower == "unit" || roleLower == "fakultas") && wLower == "user" {
			return true
		}
	}
	return false
}

func WSError(conn *websocket.Conn, code string, msg string) error {

	conn.WriteJSON(map[string]interface{}{
		"code":        code,
		"description": msg,
	})

	conn.WriteControl(
		websocket.CloseMessage,
		websocket.FormatCloseMessage(
			websocket.ClosePolicyViolation,
			msg,
		),
		time.Now().Add(time.Second),
	)

	conn.Close()
	return errors.New(msg)
}

type WSSession struct {
	Token         string
	SID           string
	User          *Account
	GrantedAccess []string
}

// =======================
// HELPERS
// =======================

//	func domainAllowed(host string, allow []string) bool {
//		host = strings.ToLower(host)
//		for _, a := range allow {
//			if strings.HasSuffix(host, strings.ToLower(a)) {
//				return true
//			}
//		}
//		return false
//	}
func domainAllowed(host string, allow []string) bool {
	host = strings.ToLower(host)
	for _, a := range allow {
		u, err := url.Parse(a)
		var domain string
		if err == nil && u.Host != "" {
			domain = u.Hostname()
		} else {
			domain = strings.ToLower(a)
		}
		if strings.HasSuffix(host, domain) {
			return true
		}
	}
	return false
}

//	func extractHosts(s string) []string {
//		out := []string{}
//		words := strings.Fields(s)
//		for _, w := range words {
//			u, err := url.Parse(w)
//			if err == nil && u.Host != "" {
//				out = append(out, u.Hostname())
//				continue
//			}
//			m := hostExtract.FindStringSubmatch(w)
//			if len(m) > 1 {
//				out = append(out, m[1])
//			}
//		}
//		return out
//	}
func extractHostsFromText(s string) []string {
	out := []string{}

	// Split string berdasarkan spasi, koma, titik koma, newline
	words := regexp.MustCompile(`[ \t\r\n,;]+`).Split(s, -1)

	for _, w := range words {
		if w == "" {
			continue
		}

		// Hanya parsing kata yang terlihat seperti URL
		if strings.Contains(w, "://") {
			u, err := url.Parse(w)
			if err == nil && u.Host != "" {
				out = append(out, u.Hostname())
				continue
			}
		}

		// Fallback regex: cocokkan host sederhana (domain.tld)
		m := hostExtract.FindStringSubmatch(w)
		if len(m) > 1 {
			out = append(out, m[1])
		}
	}

	return out
}

func multiUnescape(s string, n int) string {
	cur := s
	for i := 0; i < n; i++ {
		u, err := url.QueryUnescape(cur)
		if err != nil || u == cur {
			break
		}
		cur = u
	}
	return cur
}

func ipInNets(ip net.IP, nets []*net.IPNet) bool {
	for _, n := range nets {
		if n.Contains(ip) {
			return true
		}
	}
	return false
}

func SmartCompress() fiber.Handler {
	return func(c *fiber.Ctx) error {
		ct := string(c.Response().Header.ContentType())

		// Jangan compress streaming
		if strings.Contains(ct, "text/event-stream") ||
			strings.Contains(ct, "application/x-ndjson") {
			return c.Next()
		}

		return compress.New(compress.Config{
			Level: compress.LevelBestCompression,
		})(c)
	}
}
