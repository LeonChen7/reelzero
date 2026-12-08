package svc

import (
	"go_zero-tiktok/app/communication/rpc/internal/config"
	followdomain "go_zero-tiktok/app/communication/rpc/internal/domain"
	applicationmessage "go_zero-tiktok/app/communication/rpc/internal/application/message"
	"go_zero-tiktok/pkg/dbx"

	"gorm.io/gorm"
)

type ServiceContext struct {
	Config            config.Config
	DB                *gorm.DB
	Dal               *Repositories
	UserFollowService *followdomain.UserFollowService
	MessageService    *applicationmessage.Service
}

func NewServiceContext(c config.Config) *ServiceContext {
	db := dbx.MustOpen(c.DataSource, c.DBPool) // 配好连接池（s04 修复）

	dalRepo := NewRepositories(db)

	return &ServiceContext{
		Config:            c,
		DB:                db,
		Dal:               dalRepo,
		UserFollowService: followdomain.NewUserFollowService(dalRepo.Follow),
		MessageService:    applicationmessage.New(dalRepo.Message),
	}
}
