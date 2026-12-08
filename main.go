package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/mehdihadeli/go-mediatr"
	"github.com/redis/go-redis/v9"

	"github.com/gofiber/fiber/v2/middleware/cors"
	"github.com/gofiber/fiber/v2/middleware/helmet"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	commondomain "UnpakSiamida/common/domain"

	tahunprokerInfrastructure "UnpakSiamida/modules/tahunproker/infrastructure"

	tahunprokerPresentation "UnpakSiamida/modules/tahunproker/presentation"

	mataprogramInfrastructure "UnpakSiamida/modules/mataprogram/infrastructure"

	mataprogramPresentation "UnpakSiamida/modules/mataprogram/presentation"

	jadwalprokerInfrastructure "UnpakSiamida/modules/jadwalproker/infrastructure"

	jadwalprokerPresentation "UnpakSiamida/modules/jadwalproker/presentation"

	aktivitasprokerInfrastructure "UnpakSiamida/modules/aktivitasproker/infrastructure"

	aktivitasprokerPresentation "UnpakSiamida/modules/aktivitasproker/presentation"

	dokumenprokerInfrastructure "UnpakSiamida/modules/dokumenproker/infrastructure"

	dokumenprokerPresentation "UnpakSiamida/modules/dokumenproker/presentation"

	laporanInfrastructure "UnpakSiamida/modules/laporan/infrastructure"

	laporanPresentation "UnpakSiamida/modules/laporan/presentation"

	beritaacaraInfrastructure "UnpakSiamida/modules/beritaacara/infrastructure"

	beritaacaraPresentation "UnpakSiamida/modules/beritaacara/presentation"

	userInfrastructure "UnpakSiamida/modules/user/infrastructure"

	userPresentation "UnpakSiamida/modules/user/presentation"

	standarrenstraInfrastructure "UnpakSiamida/modules/standarrenstra/infrastructure"

	standarrenstraPresentation "UnpakSiamida/modules/standarrenstra/presentation"

	indikatorrenstraInfrastructure "UnpakSiamida/modules/indikatorrenstra/infrastructure"

	indikatorrenstraPresentation "UnpakSiamida/modules/indikatorrenstra/presentation"

	tahunrenstraInfrastructure "UnpakSiamida/modules/tahunrenstra/infrastructure"

	tahunrenstraPresentation "UnpakSiamida/modules/tahunrenstra/presentation"

	templaterenstraInfrastructure "UnpakSiamida/modules/templaterenstra/infrastructure"

	templaterenstraPresentation "UnpakSiamida/modules/templaterenstra/presentation"

	templatedokumentambahanInfrastructure "UnpakSiamida/modules/templatedokumentambahan/infrastructure"

	templatedokumentambahanPresentation "UnpakSiamida/modules/templatedokumentambahan/presentation"

	fakultasunitInfrastructure "UnpakSiamida/modules/fakultasunit/infrastructure"

	fakultasunitPresentation "UnpakSiamida/modules/fakultasunit/presentation"

	jenisfileInfrastructure "UnpakSiamida/modules/jenisfile/infrastructure"

	jenisfilePresentation "UnpakSiamida/modules/jenisfile/presentation"

	renstraInfrastructure "UnpakSiamida/modules/renstra/infrastructure"

	renstraPresentation "UnpakSiamida/modules/renstra/presentation"

	generaterenstraInfrastructure "UnpakSiamida/modules/generaterenstra/infrastructure"

	generaterenstraPresentation "UnpakSiamida/modules/generaterenstra/presentation"

	previewtemplateInfrastructure "UnpakSiamida/modules/previewtemplate/infrastructure"

	previewtemplatePresentation "UnpakSiamida/modules/previewtemplate/presentation"

	accountInfrastructure "UnpakSiamida/modules/account/infrastructure"

	accountPresentation "UnpakSiamida/modules/account/presentation"

	renstranilaiInfrastructure "UnpakSiamida/modules/renstranilai/infrastructure"

	renstranilaiPresentation "UnpakSiamida/modules/renstranilai/presentation"

	dokumentambahanInfrastructure "UnpakSiamida/modules/dokumentambahan/infrastructure"

	dokumentambahanPresentation "UnpakSiamida/modules/dokumentambahan/presentation"

	ktsInfrastructure "UnpakSiamida/modules/kts/infrastructure"

	ktsPresentation "UnpakSiamida/modules/kts/presentation"

	swotInfrastructure "UnpakSiamida/modules/swot/infrastructure"

	swotPresentation "UnpakSiamida/modules/swot/presentation"

	riskassessmentInfrastructure "UnpakSiamida/modules/riskassessment/infrastructure"

	riskassessmentPresentation "UnpakSiamida/modules/riskassessment/presentation"

	prokerv3Infrastructure "UnpakSiamida/modules/prokerv3/infrastructure"

	prokerv3Presentation "UnpakSiamida/modules/prokerv3/presentation"

	aktivitasv2Infrastructure "UnpakSiamida/modules/aktivitasv2/infrastructure"

	aktivitasv2Presentation "UnpakSiamida/modules/aktivitasv2/presentation"

	mataprogramv2Infrastructure "UnpakSiamida/modules/mataprogramv2/infrastructure"
	mataprogramv2Presentation "UnpakSiamida/modules/mataprogramv2/presentation"

	/////////

	commoninfra "UnpakSiamida/common/infrastructure"

	commonpresentation "UnpakSiamida/common/presentation"

	//////////

	eventBeritaAcara "UnpakSiamida/modules/beritaacara/event"
	eventKts "UnpakSiamida/modules/kts/event"
	eventRenstra "UnpakSiamida/modules/renstra/event"
	eventUser "UnpakSiamida/modules/user/event"

	_ "UnpakSiamida/docs"

	"github.com/gofiber/swagger"
	_ "github.com/swaggo/files"
)

var startupErrors []fiber.Map

func mustStart(name string, fn func() error) {
	if err := fn(); err != nil {
		startupErrors = append(startupErrors, fiber.Map{
			"module": name,
			"error":  err.Error(),
		})
	}
}

// @title UnpakSiamidaV2 API
// @version 1.0
// @description All Module Siamida
// @host localhost:3000
// @BasePath /
func main() {
	loadEnv(".env")
	cfg := commonpresentation.DefaultHeaderSecurityConfig()
	cfg.ResolveAndCheck = false

	app := fiber.New(fiber.Config{
		// BodyLimit 150 MB to prevent 413 Request Entity Too Large during document uploads
		BodyLimit:      150 * 1024 * 1024,
		ReadBufferSize: 32 * 1024,
		// Prefork:        true, // gunakan semua CPU cores
		ReadTimeout:  60 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	})
	// app.Use(recover())
	app.Use(cors.New(cors.Config{
		AllowOrigins: "*",
		AllowMethods: "GET,POST,PUT,PATCH,DELETE,OPTIONS",
		AllowHeaders: "*",
	}))
	app.Use(helmet.New(helmet.Config{
		XSSProtection:             "1; mode=block",
		ContentTypeNosniff:        "nosniff",     // X-Content-Type-Options
		XFrameOptions:             "DENY",        // X-Frame-Options
		ReferrerPolicy:            "no-referrer", // Referrer-Policy
		ContentSecurityPolicy:     "default-src 'self'; script-src 'self'; object-src 'none'; base-uri 'none'",
		CrossOriginEmbedderPolicy: "require-corp",
		CrossOriginOpenerPolicy:   "same-origin",
		CrossOriginResourcePolicy: "same-origin",
	}))
	app.Use(commonpresentation.LoggerMiddleware)
	app.Use(commonpresentation.HeaderSecurityMiddleware(cfg))
	app.Use(func(c *fiber.Ctx) error {
		c.Response().Header.Del("X-Powered-By")
		return c.Next()
	})

	mediatr.RegisterRequestPipelineBehaviors(NewValidationBehavior())

	var db *gorm.DB
	var dbIku *gorm.DB
	var dbSiakun *gorm.DB
	var redis commondomain.IRedisStore
	mustStart("Database", func() error {
		var err error
		db, err = NewMySQL()
		return err
	})
	mustStart("IKU Database", func() error {
		var err error
		dbIku, err = NewMySQLIku()
		return err
	})
	mustStart("Siakun Database", func() error {
		var err error
		dbSiakun, err = NewMySQLSiakun()
		return err
	})
	mustStart("Redis", func() error {
		var err error
		redis = NewRedisStore()
		return err
	})

	var tg commoninfra.TelegramSender
	modeTelegram := os.Getenv("TELEGRAM_MODE")

	mustStart("Telegram Service", func() error {
		factory := &commoninfra.DefaultTelegramFactory{
			UseFake: modeTelegram != "dev",
		}

		client, err := factory.Create()
		if err != nil {
			return err
		}

		tg = client
		return nil
	})

	//berlaku untuk startup bukan hot reload
	mustStart("User Module", func() error {
		return userInfrastructure.RegisterModuleUser(db, tg)
	})

	mustStart("Berita Acara Module", func() error {
		return beritaacaraInfrastructure.RegisterModuleBeritaAcara(db, &redis)
	})

	mustStart("Standar Renstra Module", func() error {
		return standarrenstraInfrastructure.RegisterModuleStandarRenstra(db)
	})

	mustStart("Indikator Renstra Module", func() error {
		return indikatorrenstraInfrastructure.RegisterModuleIndikatorRenstra(db, dbIku)
	})

	mustStart("Tahun Renstra Module", func() error {
		return tahunrenstraInfrastructure.RegisterModuleTahunRenstra(db)
	})

	mustStart("Template Renstra Module", func() error {
		return templaterenstraInfrastructure.RegisterModuleTemplateRenstra(db)
	})

	mustStart("Template Dokumen Tambahan Module", func() error {
		return templatedokumentambahanInfrastructure.RegisterModuleTemplateDokumenTambahan(db)
	})

	mustStart("Fakultas Unit Module", func() error {
		return fakultasunitInfrastructure.RegisterModuleFakultasUnit(db)
	})

	mustStart("Jenis File Module", func() error {
		return jenisfileInfrastructure.RegisterModuleJenisFile(db)
	})

	mustStart("Renstra Module", func() error {
		return renstraInfrastructure.RegisterModuleRenstra(db, tg)
	})

	mustStart("Generate Renstra Module", func() error {
		return generaterenstraInfrastructure.RegisterModuleGenerateRenstra(db)
	})

	mustStart("Preview Template Module", func() error {
		return previewtemplateInfrastructure.RegisterModulePreviewTemplate(db)
	})

	mustStart("Account Module", func() error {
		return accountInfrastructure.RegisterModuleAccount(db)
	})

	mustStart("Renstra Nilai Module", func() error { //buat audit
		return renstranilaiInfrastructure.RegisterModuleRenstraNilai(db)
	})

	mustStart("Dokumen Tambahan Module", func() error { //buat audit
		return dokumentambahanInfrastructure.RegisterModuleDokumenTambahan(db)
	})

	mustStart("Kts Module", func() error { //buat audit
		return ktsInfrastructure.RegisterModuleKts(db, &redis, tg)
	})

	mustStart("Tahun Proker Module", func() error { //buat audit
		return tahunprokerInfrastructure.RegisterModuleTahunProker(db)
	})

	mustStart("Mata Program Module", func() error { //buat audit
		return mataprogramInfrastructure.RegisterModuleMataProgram(db)
	})

	mustStart("Jadwal Proker Module", func() error { //buat audit
		return jadwalprokerInfrastructure.RegisterModuleJadwalProker(db)
	})

	mustStart("Aktivitas Proker Module", func() error { //buat audit
		return aktivitasprokerInfrastructure.RegisterModuleAktivitasProker(db)
	})

	mustStart("Dokumen Proker Module", func() error { //buat pelaporan dokumen
		return dokumenprokerInfrastructure.RegisterModuleDokumenProker(db)
	})

	mustStart("Laporan Module", func() error { //buat audit
		return laporanInfrastructure.RegisterModuleLaporan(db)
	})

	mustStart("Swot Module", func() error {
		return swotInfrastructure.RegisterModuleSwot(db)
	})

	mustStart("Risk Assessment Module", func() error {
		return riskassessmentInfrastructure.RegisterModuleRiskAssessment(db)
	})

	mustStart("Proker V3 Module", func() error {
		return prokerv3Infrastructure.RegisterModuleProkerV3(db, dbIku, dbSiakun)
	})

	mustStart("Aktivitas V2 Module", func() error {
		return aktivitasv2Infrastructure.RegisterModuleAktivitasV2(db)
	})

	mustStart("Mata Program V2 Module", func() error {
		return mataprogramv2Infrastructure.RegisterModuleMataProgramV2(db)
	})

	if len(startupErrors) > 0 {
		app.Use(func(c *fiber.Ctx) error {
			return c.Status(500).JSON(fiber.Map{
				"Code":    "INTERNAL_SERVER_ERROR",
				"Message": "Startup module failed",
				"Trace":   startupErrors,
			})
		})
	}

	dispatcher := commoninfra.NewEventDispatcher()
	commoninfra.RegisterEvent[eventKts.KtsCreatedEvent](dispatcher)
	commoninfra.RegisterEvent[eventKts.KtsUpdatedEvent](dispatcher)
	commoninfra.RegisterEvent[eventUser.UserCreatedEvent](dispatcher)
	commoninfra.RegisterEvent[eventUser.UserUpdatedEvent](dispatcher)
	commoninfra.RegisterEvent[eventUser.UserSendAccountEmailEvent](dispatcher)
	commoninfra.RegisterEvent[eventBeritaAcara.BeritaAcaraPdfRequestedEvent](dispatcher)
	commoninfra.RegisterEvent[eventKts.KtsPdfRequestedEvent](dispatcher)
	commoninfra.RegisterEvent[eventRenstra.RenstraSendEmailEvent](dispatcher)

	beritaacaraPresentation.ModuleBeritaAcara(app)
	userPresentation.ModuleUser(app)
	standarrenstraPresentation.ModuleStandarRenstra(app)
	indikatorrenstraPresentation.ModuleIndikatorRenstra(app, db, dbIku)
	tahunrenstraPresentation.ModuleTahunRenstra(app)
	templaterenstraPresentation.ModuleTemplateRenstra(app)
	templatedokumentambahanPresentation.ModuleTemplateDokumenTambahan(app)
	fakultasunitPresentation.ModuleFakultasUnit(app)
	jenisfilePresentation.ModuleJenisFile(app)
	renstraPresentation.ModuleRenstra(app, db)
	generaterenstraPresentation.ModuleGenerateRenstra(app, db)
	previewtemplatePresentation.ModulePreviewTemplate(app)
	accountPresentation.ModuleAccount(app)
	renstranilaiPresentation.ModuleRenstraNilai(app)
	dokumentambahanPresentation.ModuleDokumenTambahan(app)
	ktsPresentation.ModuleKts(app)
	tahunprokerPresentation.ModuleTahunProker(app)
	mataprogramPresentation.ModuleMataProgram(app)
	jadwalprokerPresentation.ModuleJadwalProker(app)
	aktivitasprokerPresentation.ModuleAktivitasProker(app)
	dokumenprokerPresentation.ModuleDokumenProker(app, db)
	laporanPresentation.ModuleMonitoringProker(app)
	swotPresentation.ModuleSwot(app)
	riskassessmentPresentation.ModuleRiskAssessment(app, db)
	prokerv3Presentation.ModuleProkerV3(app, db, dbIku, dbSiakun)
	aktivitasv2Presentation.ModuleAktivitasV2(app, db)
	mataprogramv2Presentation.ModuleMataProgramV2(app)

	app.Static("/upload", "./upload")
	app.Get("/upload/*", func(c *fiber.Ctx) error {
		path := os.Getenv("PATH")
		if path == "" {
			path = "/Applications/XAMPP/xamppfiles/htdocs/unpak_jamintu_lpmi/public/upload"
		}
		legacyPath := filepath.Join(path, c.Params("*"))
		if _, err := os.Stat(legacyPath); err == nil {
			return c.SendFile(legacyPath)
		}
		return c.Status(404).SendString("File not found")
	})

	ctx, stop := signal.NotifyContext(
		context.Background(),
		os.Interrupt,
		syscall.SIGTERM,
	)
	defer stop()

	outboxProcessor := &commoninfra.OutboxProcessor{
		DB:         db,
		Dispatcher: dispatcher,
	}

	app.Get("/swagger/*", swagger.HandlerDefault)
	go commoninfra.StartOutboxWorker(ctx, outboxProcessor)
	if err := app.Listen(":3000"); err != nil {
		fmt.Printf("Server listen error: %v\n", err)
	}
}

type ValidationBehavior struct{}

func NewValidationBehavior() *ValidationBehavior {
	return &ValidationBehavior{}
}

func (b *ValidationBehavior) Handle(
	ctx context.Context,
	request interface{},
	next mediatr.RequestHandlerFunc,
) (interface{}, error) {

	if err := commoninfra.Validate(request); err != nil {
		return nil, err
	}

	return next(ctx)
}

var (
	db   *gorm.DB
	once sync.Once
)

func NewMySQL() (*gorm.DB, error) {
	var err error

	once.Do(func() {
		loadEnv(".env")
		dsn := os.Getenv("MYSQL_DSN")
		if dsn == "" {
			dsn = os.Getenv("DB_DSN")
		}
		if dsn == "" && (os.Getenv("DB_HOST") != "" || os.Getenv("DB_NAME") != "") {
			user := os.Getenv("DB_USER")
			if user == "" {
				user = "root"
			}
			pass := os.Getenv("DB_PASS")
			if pass == "" {
				pass = os.Getenv("DB_PASSWORD")
			}
			host := os.Getenv("DB_HOST")
			if host == "" {
				host = "127.0.0.1"
			}
			port := os.Getenv("DB_PORT")
			if port == "" {
				port = "3306"
			}
			name := os.Getenv("DB_NAME")
			dsn = fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=true&loc=Local", user, pass, host, port, name)
		}
		if dsn == "" {
			err = errors.New("mysql dsn env (MYSQL_DSN) not configured")
			return
		}

		db, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Info),
		})
		if err != nil {
			return
		}

		sqlDB, _ := db.DB()

		sqlDB.SetMaxOpenConns(20)
		sqlDB.SetMaxIdleConns(10)
		sqlDB.SetConnMaxLifetime(10 * time.Minute)
		sqlDB.SetConnMaxIdleTime(2 * time.Minute)
	})

	return db, err
}

var (
	dbIkuConnection *gorm.DB
	onceIku         sync.Once
)

func NewMySQLIku() (*gorm.DB, error) {
	var err error

	onceIku.Do(func() {
		loadEnv(".env")
		dsn := os.Getenv("MYSQL_IKU_DSN")
		if dsn == "" {
			dsn = os.Getenv("DB_IKU_DSN")
		}
		if dsn == "" && (os.Getenv("DB_IKU_HOST") != "" || os.Getenv("DB_IKU_DATABASE") != "" || os.Getenv("DB_IKU_NAME") != "") {
			user := os.Getenv("DB_IKU_USER")
			if user == "" {
				user = "root"
			}
			pass := os.Getenv("DB_IKU_PASS")
			if pass == "" {
				pass = os.Getenv("DB_IKU_PASSWORD")
			}
			host := os.Getenv("DB_IKU_HOST")
			if host == "" {
				host = "127.0.0.1"
			}
			port := os.Getenv("DB_IKU_PORT")
			if port == "" {
				port = "3306"
			}
			name := os.Getenv("DB_IKU_DATABASE")
			if name == "" {
				name = os.Getenv("DB_IKU_NAME")
			}
			dsn = fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=true&loc=Local", user, pass, host, port, name)
		}
		if dsn == "" {
			mainDsn := os.Getenv("MYSQL_DSN")
			if mainDsn != "" && strings.Contains(mainDsn, "/") {
				parts := strings.Split(mainDsn, "/")
				prefix := strings.Join(parts[:len(parts)-1], "/")
				dsn = prefix + "/unpak_iku?charset=utf8mb4&parseTime=true&loc=Local"
			} else {
				dsn = "root:@tcp(127.0.0.1:3306)/unpak_iku?charset=utf8mb4&parseTime=true&loc=Local"
			}
		}

		dbIkuConnection, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Info),
		})
		if err != nil {
			return
		}

		sqlDB, _ := dbIkuConnection.DB()
		sqlDB.SetMaxOpenConns(10)
		sqlDB.SetMaxIdleConns(5)
		sqlDB.SetConnMaxLifetime(10 * time.Minute)
		sqlDB.SetConnMaxIdleTime(2 * time.Minute)
	})

	return dbIkuConnection, err
}

var (
	dbSiakunConnection *gorm.DB
	onceSiakun         sync.Once
)

func NewMySQLSiakun() (*gorm.DB, error) {
	var err error

	onceSiakun.Do(func() {
		loadEnv(".env")
		dsn := os.Getenv("MYSQL_SIAKUN_DSN")
		if dsn == "" {
			dsn = os.Getenv("DB_SIAKUN_DSN")
		}
		if dsn == "" && (os.Getenv("DB_SIAKUN_HOST") != "" || os.Getenv("DB_SIAKUN_DATABASE") != "" || os.Getenv("DB_SIAKUN_NAME") != "") {
			user := os.Getenv("DB_SIAKUN_USER")
			if user == "" {
				user = "root"
			}
			pass := os.Getenv("DB_SIAKUN_PASS")
			if pass == "" {
				pass = os.Getenv("DB_SIAKUN_PASSWORD")
			}
			host := os.Getenv("DB_SIAKUN_HOST")
			if host == "" {
				host = "127.0.0.1"
			}
			port := os.Getenv("DB_SIAKUN_PORT")
			if port == "" {
				port = "3306"
			}
			name := os.Getenv("DB_SIAKUN_DATABASE")
			if name == "" {
				name = os.Getenv("DB_SIAKUN_NAME")
			}
			dsn = fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?charset=utf8mb4&parseTime=true&loc=Local", user, pass, host, port, name)
		}
		if dsn == "" {
			mainDsn := os.Getenv("MYSQL_DSN")
			if mainDsn != "" && strings.Contains(mainDsn, "/") {
				parts := strings.Split(mainDsn, "/")
				prefix := strings.Join(parts[:len(parts)-1], "/")
				dsn = prefix + "/yps_siakun?charset=utf8mb4&parseTime=true&loc=Local"
			} else {
				dsn = "root:@tcp(127.0.0.1:3306)/yps_siakun?charset=utf8mb4&parseTime=true&loc=Local"
			}
		}

		dbSiakunConnection, err = gorm.Open(mysql.Open(dsn), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Info),
		})
		if err != nil {
			return
		}

		sqlDB, _ := dbSiakunConnection.DB()
		sqlDB.SetMaxOpenConns(10)
		sqlDB.SetMaxIdleConns(5)
		sqlDB.SetConnMaxLifetime(10 * time.Minute)
		sqlDB.SetConnMaxIdleTime(2 * time.Minute)
	})

	return dbSiakunConnection, err
}

func loadEnv(filename string) {
	data, err := os.ReadFile(filename)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		val = strings.Trim(val, `"'`)
		if key != "" && os.Getenv(key) == "" {
			_ = os.Setenv(key, val)
		}
	}
}

func NewRedisStore() *commoninfra.RedisStore {
	redisAddr := os.Getenv("REDIS_ADDR")
	if redisAddr == "" {
		host := os.Getenv("REDIS_HOST")
		if host == "" {
			host = "127.0.0.1"
		}
		port := os.Getenv("REDIS_PORT")
		if port == "" {
			port = "6379"
		}
		redisAddr = host + ":" + port
	}

	client := redis.NewClient(&redis.Options{
		Addr: redisAddr,
		DB:   0,
	})

	return commoninfra.NewRedisStore(client)
}
