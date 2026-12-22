package vault

import (
	"context"
	"log/slog"
	"time"

	"muhasabah/server/internal/platform"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Service struct{}

func New(platform.Config, *pgxpool.Pool, *slog.Logger, *platform.Limiter, func()) *Service {
	return &Service{}
}
func (*Service) MayDeleteAccount(context.Context, string, string) (bool, error) { return true, nil }
func (*Service) DeleteAccountLater(context.Context, string) (time.Time, error) {
	return time.Time{}, nil
}
