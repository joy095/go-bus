package service

import (
	"context"
	"fmt"
	"time"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/location"
	"github.com/bus-tracker/api/internal/domain/user"
	"github.com/bus-tracker/api/internal/domain/vote"
	"github.com/bus-tracker/api/internal/platform/pubsub"
	"github.com/google/uuid"
)

type AdminStore interface {
	CreateBan(ctx context.Context, b user.Ban, audit *user.AuditLog) (user.Ban, error)
	RevokeBan(ctx context.Context, targetType string, targetID uuid.UUID, audit user.AuditLog) error
	SetCatalogStatus(ctx context.Context, targetType vote.TargetType, targetID uuid.UUID, status domain.Status, approverID uuid.UUID, audit user.AuditLog) error
	SoftDeleteCatalogItem(ctx context.Context, targetType vote.TargetType, targetID uuid.UUID, audit user.AuditLog) error
	SetBusQuarantine(ctx context.Context, busID uuid.UUID, quarantined bool, reason string, audit user.AuditLog) error
	CreateFlag(ctx context.Context, f user.Flag) (user.Flag, error)
	ListFlags(ctx context.Context, status string, limit int) ([]user.Flag, error)
	ResolveFlag(ctx context.Context, flagID uuid.UUID, status string, actorID uuid.UUID, audit user.AuditLog) error
	GetRejectedReportStats(ctx context.Context, since time.Time) ([]location.RejectedReportStat, error)
	ListAuditLogs(ctx context.Context, limit int) ([]user.AuditLog, error)
}

type AdminService struct {
	store     AdminStore
	liveStore pubsub.LivePositionStore
}

func NewAdminService(store AdminStore, liveStore pubsub.LivePositionStore) *AdminService {
	return &AdminService{store: store, liveStore: liveStore}
}

func (s *AdminService) ModerateItem(ctx context.Context, actorID uuid.UUID, targetType vote.TargetType, targetID uuid.UUID, approve bool) error {
	status := domain.StatusRejected
	action := "reject_" + string(targetType)
	if approve {
		status = domain.StatusActive
		action = "approve_" + string(targetType)
	}
	return s.store.SetCatalogStatus(ctx, targetType, targetID, status, actorID, user.AuditLog{
		ActorUserID: actorID,
		Action:      action,
		TargetType:  string(targetType),
		TargetID:    targetID,
	})
}

func (s *AdminService) SoftDeleteItem(ctx context.Context, actorID uuid.UUID, targetType vote.TargetType, targetID uuid.UUID) error {
	return s.store.SoftDeleteCatalogItem(ctx, targetType, targetID, user.AuditLog{
		ActorUserID: actorID,
		Action:      "delete_" + string(targetType),
		TargetType:  string(targetType),
		TargetID:    targetID,
	})
}

func (s *AdminService) BanDevice(ctx context.Context, actorID, deviceID uuid.UUID, reason string, duration *time.Duration) (user.Ban, error) {
	cleanReason, _, err := SanitizeText(reason, 3, 500)
	if err != nil {
		return user.Ban{}, err
	}
	var expiresAt *time.Time
	if duration != nil && *duration > 0 {
		t := time.Now().UTC().Add(*duration)
		expiresAt = &t
	}
	audit := &user.AuditLog{
		ActorUserID: actorID,
		Action:      "ban_device",
		TargetType:  "device",
		TargetID:    deviceID,
		Metadata:    map[string]any{"reason": cleanReason},
	}
	return s.store.CreateBan(ctx, user.Ban{
		TargetType:     "device",
		TargetID:       deviceID,
		Reason:         cleanReason,
		BannedByUserID: &actorID,
		ExpiresAt:      expiresAt,
	}, audit)
}

func (s *AdminService) UnbanDevice(ctx context.Context, actorID, deviceID uuid.UUID) error {
	return s.store.RevokeBan(ctx, "device", deviceID, user.AuditLog{
		ActorUserID: actorID,
		Action:      "unban_device",
		TargetType:  "device",
		TargetID:    deviceID,
	})
}

func (s *AdminService) BanUser(ctx context.Context, actorID, userID uuid.UUID, reason string, duration *time.Duration) (user.Ban, error) {
	cleanReason, _, err := SanitizeText(reason, 3, 500)
	if err != nil {
		return user.Ban{}, err
	}
	var expiresAt *time.Time
	if duration != nil && *duration > 0 {
		t := time.Now().UTC().Add(*duration)
		expiresAt = &t
	}
	audit := &user.AuditLog{
		ActorUserID: actorID,
		Action:      "ban_user",
		TargetType:  "user",
		TargetID:    userID,
		Metadata:    map[string]any{"reason": cleanReason},
	}
	return s.store.CreateBan(ctx, user.Ban{
		TargetType:     "user",
		TargetID:       userID,
		Reason:         cleanReason,
		BannedByUserID: &actorID,
		ExpiresAt:      expiresAt,
	}, audit)
}

func (s *AdminService) UnbanUser(ctx context.Context, actorID, userID uuid.UUID) error {
	return s.store.RevokeBan(ctx, "user", userID, user.AuditLog{
		ActorUserID: actorID,
		Action:      "unban_user",
		TargetType:  "user",
		TargetID:    userID,
	})
}

func (s *AdminService) QuarantineBus(ctx context.Context, actorID, busID uuid.UUID, quarantine bool, reason string) error {
	cleanReason := ""
	if quarantine {
		var err error
		cleanReason, _, err = SanitizeText(reason, 3, 500)
		if err != nil {
			return err
		}
	}
	action := "unquarantine_bus"
	if quarantine {
		action = "quarantine_bus"
	}
	if err := s.store.SetBusQuarantine(ctx, busID, quarantine, cleanReason, user.AuditLog{
		ActorUserID: actorID,
		Action:      action,
		TargetType:  "bus",
		TargetID:    busID,
		Metadata:    map[string]any{"reason": cleanReason},
	}); err != nil {
		return err
	}
	if quarantine && s.liveStore != nil {
		_ = s.liveStore.Delete(ctx, busID)
	}
	return nil
}

func (s *AdminService) CreateFlag(ctx context.Context, deviceID uuid.UUID, targetType, reason, details string, targetID uuid.UUID) (user.Flag, error) {
	cleanDetails := ""
	if details != "" {
		var err error
		cleanDetails, _, err = SanitizeText(details, 1, 500)
		if err != nil {
			return user.Flag{}, err
		}
	}
	return s.store.CreateFlag(ctx, user.Flag{
		ReporterDeviceID: &deviceID,
		TargetType:       targetType,
		TargetID:         targetID,
		Reason:           reason,
		Details:          cleanDetails,
	})
}

func (s *AdminService) ListFlags(ctx context.Context, status string, limit int) ([]user.Flag, error) {
	if status == "" {
		status = "open"
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	return s.store.ListFlags(ctx, status, limit)
}

func (s *AdminService) ResolveFlag(ctx context.Context, actorID, flagID uuid.UUID, status string) error {
	if status != "resolved" && status != "dismissed" {
		return fmt.Errorf("%w: flag status must be resolved or dismissed", domain.ErrValidation)
	}
	return s.store.ResolveFlag(ctx, flagID, status, actorID, user.AuditLog{
		ActorUserID: actorID,
		Action:      "resolve_flag",
		TargetType:  "flag",
		TargetID:    flagID,
		Metadata:    map[string]any{"status": status},
	})
}

func (s *AdminService) RejectedReportStats(ctx context.Context, since time.Time) ([]location.RejectedReportStat, error) {
	return s.store.GetRejectedReportStats(ctx, since)
}

func (s *AdminService) ListAuditLogs(ctx context.Context, limit int) ([]user.AuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	return s.store.ListAuditLogs(ctx, limit)
}