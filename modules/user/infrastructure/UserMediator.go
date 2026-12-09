package infrastructure

import (
	commondomain "UnpakSiamida/common/domain"
	create "UnpakSiamida/modules/user/application/CreateUser"
	delete "UnpakSiamida/modules/user/application/DeleteUser"
	getAllOptions "UnpakSiamida/modules/user/application/GetAllUserOptions"
	getAll "UnpakSiamida/modules/user/application/GetAllUsers"
	get "UnpakSiamida/modules/user/application/GetUser"
	merge "UnpakSiamida/modules/user/application/MergeUser"
	setupUuid "UnpakSiamida/modules/user/application/SetupUuidUser"
	update "UnpakSiamida/modules/user/application/UpdateUser"
	domainuser "UnpakSiamida/modules/user/domain"

	createAbac "UnpakSiamida/modules/user/application/CreateUserAbac"
	deleteAbac "UnpakSiamida/modules/user/application/DeleteUserAbac"
	getAllAbac "UnpakSiamida/modules/user/application/GetAllUserAbac"
	getEmailHistories "UnpakSiamida/modules/user/application/GetEmailHistories"
	getEmailStatus "UnpakSiamida/modules/user/application/GetEmailStatus"
	getGoogleAuthStatus "UnpakSiamida/modules/user/application/GetGoogleAuthStatus"
	sendAccountEmail "UnpakSiamida/modules/user/application/SendAccountEmail"
	updateAbac "UnpakSiamida/modules/user/application/UpdateUserAbac"
	verifyEmailHistory "UnpakSiamida/modules/user/application/VerifyEmailHistory"

	"github.com/mehdihadeli/go-mediatr"

	// "gorm.io/driver/mysql"
	"gorm.io/gorm"
	// "fmt"

	commoninfra "UnpakSiamida/common/infrastructure"
	eventUser "UnpakSiamida/modules/user/event"

	infraFakultasUnit "UnpakSiamida/modules/fakultasunit/infrastructure"
)

func RegisterModuleUser(db *gorm.DB, tg commoninfra.TelegramSender) error {
	// dsn := "root:@tcp(127.0.0.1:3306)/unpak_sijamu_server?charset=utf8mb4&parseTime=true&loc=Local"

	// db, err := gorm.Open(mysql.Open(dsn), &gorm.Config{})
	// if err != nil {
	//     return fmt.Errorf("User DB connection failed: %w", err)
	// 	// panic(err)
	// }

	repoUser := NewUserRepository(db)
	repoFakultasUnit := infraFakultasUnit.NewFakultasUnitRepository(db)

	// Pipeline behavior
	// mediatr.RegisterRequestPipelineBehaviors(NewValidationBehaviorUser())

	// Register request handler
	mediatr.RegisterRequestHandler[
		create.CreateUserCommand,
		string,
	](&create.CreateUserCommandHandler{
		Repo:             repoUser,
		RepoFakultasUnit: repoFakultasUnit,
	})

	mediatr.RegisterRequestHandler[
		update.UpdateUserCommand,
		string,
	](&update.UpdateUserCommandHandler{
		Repo:             repoUser,
		RepoFakultasUnit: repoFakultasUnit,
	})

	mediatr.RegisterRequestHandler[
		delete.DeleteUserCommand,
		string,
	](&delete.DeleteUserCommandHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		get.GetUserByUuidQuery,
		*domainuser.User,
	](&get.GetUserByUuidQueryHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		getAll.GetAllUsersQuery,
		commondomain.Paged[domainuser.User],
	](&getAll.GetAllUsersQueryHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		getAllOptions.GetAllUserOptionsQuery,
		[]domainuser.UserOptions,
	](&getAllOptions.GetAllUserOptionsQueryHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		setupUuid.SetupUuidUserCommand,
		string,
	](&setupUuid.SetupUuidUserCommandHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		merge.MergeUserCommand,
		string,
	](&merge.MergeUserCommandHandler{
		Repo: repoUser,
	})

	// User ABAC Handlers
	mediatr.RegisterRequestHandler[
		getAllAbac.GetAllUserAbacQuery,
		[]domainuser.UserAbac,
	](&getAllAbac.GetAllUserAbacQueryHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		createAbac.CreateUserAbacCommand,
		*createAbac.CreateUserAbacResult,
	](&createAbac.CreateUserAbacCommandHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		updateAbac.UpdateUserAbacCommand,
		string,
	](&updateAbac.UpdateUserAbacCommandHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		deleteAbac.DeleteUserAbacCommand,
		string,
	](&deleteAbac.DeleteUserAbacCommandHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		sendAccountEmail.SendAccountEmailCommand,
		*sendAccountEmail.SendAccountEmailResult,
	](&sendAccountEmail.SendAccountEmailCommandHandler{
		Repo: repoUser,
	})

	// Email Status, History & Verification Handlers
	mediatr.RegisterRequestHandler[
		getEmailStatus.GetEmailStatusQuery,
		*getEmailStatus.GetEmailStatusResult,
	](&getEmailStatus.GetEmailStatusQueryHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		getEmailHistories.GetEmailHistoriesQuery,
		*getEmailHistories.GetEmailHistoriesResult,
	](&getEmailHistories.GetEmailHistoriesQueryHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		verifyEmailHistory.VerifyEmailHistoryCommand,
		*verifyEmailHistory.VerifyEmailHistoryResult,
	](&verifyEmailHistory.VerifyEmailHistoryCommandHandler{
		Repo: repoUser,
	})

	mediatr.RegisterRequestHandler[
		getGoogleAuthStatus.GetGoogleAuthStatusQuery,
		*getGoogleAuthStatus.GetGoogleAuthStatusResult,
	](&getGoogleAuthStatus.GetGoogleAuthStatusQueryHandler{})

	// =========================
	// Domain Event Handler
	// =========================
	commoninfra.RegisterDomainEvent(&eventUser.UserUpdatedEvent{})

	mediatr.RegisterNotificationHandler[eventUser.UserUpdatedEvent](
		eventUser.NewUserUpdatedEventHandler(tg),
	)

	commoninfra.RegisterDomainEvent(&eventUser.UserCreatedEvent{})

	mediatr.RegisterNotificationHandler[eventUser.UserCreatedEvent](
		eventUser.NewUserCreatedEventHandler(tg),
	)

	// _ = db.AutoMigrate(&domainuser.HistoryEmail{})

	commoninfra.RegisterDomainEvent(&eventUser.UserSendAccountEmailEvent{})

	mediatr.RegisterNotificationHandler[eventUser.UserSendAccountEmailEvent](
		eventUser.NewUserSendAccountEmailEventHandler(db, tg),
	)

	commoninfra.RegisterValidation(create.CreateUserCommandValidation, "UserCreate.Validation")
	commoninfra.RegisterValidation(update.UpdateUserCommandValidation, "UserUpdate.Validation")
	commoninfra.RegisterValidation(delete.DeleteUserCommandValidation, "UserDelete.Validation")
	commoninfra.RegisterValidation(sendAccountEmail.SendAccountEmailCommandValidation, "UserSendAccountEmail.Validation")

	return nil
}
