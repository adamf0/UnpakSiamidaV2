package infrastructure

import (
	"context"

	commoninfra "UnpakSiamida/common/infrastructure"
	commonpresentation "UnpakSiamida/common/presentation"
	login "UnpakSiamida/modules/account/application/Login"
	updateprofile "UnpakSiamida/modules/account/application/UpdateProfile"
	who "UnpakSiamida/modules/account/application/Whoami"
	domain "UnpakSiamida/modules/account/domain"

	"github.com/mehdihadeli/go-mediatr"
	"gorm.io/gorm"
)

func RegisterModuleAccount(db *gorm.DB) error {
	repoAccount := NewAccountRepository(db)

	whoHandler := &who.WhoamiCommandHandler{
		Repo: repoAccount,
	}

	mediatr.RegisterRequestHandler[
		who.WhoamiCommand,
		*domain.Account,
	](whoHandler)

	commonpresentation.RegisterWhoAmIResolver(func(ctx context.Context, sid string) (*commonpresentation.Account, error) {
		acc, err := whoHandler.Handle(ctx, who.WhoamiCommand{SID: sid})
		if err != nil {
			return nil, err
		}
		if acc == nil {
			return nil, nil
		}
		extraRoles := make([]commonpresentation.ExtraRole, 0, len(acc.ExtraRole))
		for _, er := range acc.ExtraRole {
			extraRoles = append(extraRoles, commonpresentation.ExtraRole{
				Tahun:            er.Tahun,
				Role:             er.Role,
				IdFakultasUnit:   er.IdFakultasUnit,
				NamaFakultasUnit: er.NamaFakultasUnit,
			})
		}
		return &commonpresentation.Account{
			UUID:             acc.UUID,
			NidnUsername:     acc.NidnUsername,
			Level:            acc.Level,
			Name:             acc.Name,
			Email:            acc.Email,
			FakultasUnit:     acc.FakultasUnit,
			NamaFakultasUnit: acc.NamaFakultasUnit,
			ExtraRole:        extraRoles,
		}, nil
	})

	mediatr.RegisterRequestHandler[
		login.LoginCommand,
		*domain.LoginResult,
	](&login.LoginCommandHandler{
		Repo: repoAccount,
	})

	mediatr.RegisterRequestHandler[
		updateprofile.UpdateProfileCommand,
		*domain.Account,
	](&updateprofile.UpdateProfileCommandHandler{
		Repo: repoAccount,
	})

	commoninfra.RegisterValidation(login.LoginCommandValidation, "Login.Validation")
	commoninfra.RegisterValidation(updateprofile.UpdateProfileCommandValidation, "Account.UpdateProfile.Validation")

	return nil
}
