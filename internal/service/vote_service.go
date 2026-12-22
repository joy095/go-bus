package service

import (
	"context"
	"fmt"

	"github.com/bus-tracker/api/internal/domain"
	"github.com/bus-tracker/api/internal/domain/device"
	"github.com/bus-tracker/api/internal/domain/vote"
	"github.com/google/uuid"
)

type VoteStore interface {
	CastAndMaybeActivate(ctx context.Context, v vote.Vote, requiredTrustedVoters int) (vote.Tally, bool, error)
}

type VoteDeviceStore interface {
	GetTrust(ctx context.Context, deviceID uuid.UUID) (device.Trust, error)
}

type VoteBanStore interface {
	IsBanned(ctx context.Context, targetType string, targetID uuid.UUID) (bool, error)
}

type VoteResult struct {
	Tally     vote.Tally
	Activated bool
	Weight    float64
}

type VoteService struct {
	votes                 VoteStore
	devices               VoteDeviceStore
	bans                  VoteBanStore
	requiredTrustedVoters int
}

func NewVoteService(votes VoteStore, devices VoteDeviceStore, bans VoteBanStore, requiredTrustedVoters int) *VoteService {
	return &VoteService{
		votes:                 votes,
		devices:               devices,
		bans:                  bans,
		requiredTrustedVoters: requiredTrustedVoters,
	}
}

func (s *VoteService) CastVote(
	ctx context.Context,
	deviceID uuid.UUID,
	targetType vote.TargetType,
	targetID uuid.UUID,
	choice vote.Choice,
) (VoteResult, error) {
	if choice != vote.ChoiceConfirm && choice != vote.ChoiceReject {
		return VoteResult{}, fmt.Errorf("%w: invalid vote choice", domain.ErrValidation)
	}
	banned, err := s.bans.IsBanned(ctx, "device", deviceID)
	if err != nil {
		return VoteResult{}, err
	}
	if banned {
		return VoteResult{}, domain.ErrBanned
	}

	trust, err := s.devices.GetTrust(ctx, deviceID)
	if err != nil {
		return VoteResult{}, err
	}

	weight := trust.Tier.VoteWeight()
	tally, activated, err := s.votes.CastAndMaybeActivate(ctx, vote.Vote{
		DeviceID:   deviceID,
		TargetType: targetType,
		TargetID:   targetID,
		Choice:     choice,
		Weight:     weight,
		DeviceTier: trust.Tier,
	}, s.requiredTrustedVoters)
	if err != nil {
		return VoteResult{}, err
	}
	return VoteResult{Tally: tally, Activated: activated, Weight: weight}, nil
}