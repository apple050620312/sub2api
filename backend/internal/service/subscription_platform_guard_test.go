//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/stretchr/testify/require"
)

type platformGroupRepoStub struct {
	groupRepoNoop
	groups map[int64]*Group
}

func (s *platformGroupRepoStub) GetByID(_ context.Context, id int64) (*Group, error) {
	g := s.groups[id]
	if g == nil {
		return nil, ErrGroupNotFound
	}
	cp := *g
	return &cp, nil
}

type platformSubRepoStub struct {
	*subscriptionUserSubRepoStub
	groups      map[int64]*Group
	lockCalls   int
	restoreCall int
	deleted     map[int64]bool
}

func (s *platformSubRepoStub) LockUserPlatform(context.Context, int64, string) error {
	s.lockCalls++
	return nil
}

func (s *platformSubRepoStub) ListByUserAndPlatform(_ context.Context, userID int64, platform string) ([]UserSubscription, error) {
	var out []UserSubscription
	for id, sub := range s.byID {
		if sub.UserID != userID || s.deleted[id] {
			continue
		}
		g := s.groups[sub.GroupID]
		if g == nil || g.Platform != platform {
			continue
		}
		cp := *sub
		cp.Group = g
		out = append(out, cp)
	}
	return out, nil
}

func (s *platformSubRepoStub) GetByIDIncludeDeleted(ctx context.Context, id int64) (*UserSubscription, error) {
	sub, err := s.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.deleted[id] {
		now := time.Now()
		sub.DeletedAt = &now
	}
	return sub, nil
}

func (s *platformSubRepoStub) ExistsActiveByUserIDAndGroupID(_ context.Context, userID, groupID int64) (bool, error) {
	for id, sub := range s.byID {
		if sub.UserID == userID && sub.GroupID == groupID && !s.deleted[id] {
			return true, nil
		}
	}
	return false, nil
}

func (s *platformSubRepoStub) Restore(ctx context.Context, id int64, status string) (*UserSubscription, error) {
	s.restoreCall++
	delete(s.deleted, id)
	s.byID[id].Status = status
	return s.GetByID(ctx, id)
}

func newPlatformGuardFixture() (*SubscriptionService, *platformSubRepoStub) {
	groups := map[int64]*Group{
		1: {ID: 1, Name: "OpenAI Plus", Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeSubscription},
		2: {ID: 2, Name: "OpenAI Pro", Platform: PlatformOpenAI, SubscriptionType: SubscriptionTypeSubscription},
		3: {ID: 3, Name: "Claude Max", Platform: PlatformAnthropic, SubscriptionType: SubscriptionTypeSubscription},
	}
	subRepo := &platformSubRepoStub{subscriptionUserSubRepoStub: newSubscriptionUserSubRepoStub(), groups: groups, deleted: map[int64]bool{}}
	svc := NewSubscriptionService(&platformGroupRepoStub{groups: groups}, subRepo, nil, nil, nil)
	return svc, subRepo
}

func seedPlatformSub(repo *platformSubRepoStub, id, userID, groupID int64, status string) {
	now := time.Now()
	repo.seed(&UserSubscription{ID: id, UserID: userID, GroupID: groupID, StartsAt: now.Add(-time.Hour), ExpiresAt: now.AddDate(0, 0, 30), Status: status, Notes: "seed"})
}

func TestCreateSubscription_RejectsOtherGroupSamePlatform(t *testing.T) {
	svc, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)

	_, err := svc.AssignSubscription(context.Background(), &AssignSubscriptionInput{UserID: 7, GroupID: 2, ValidityDays: 30})
	require.True(t, errors.Is(err, ErrSubscriptionPlatformConflict), "got %v", err)
	md := infraerrors.FromError(err).Metadata
	require.Equal(t, "1", md["existing_group_id"])
	require.Equal(t, "10", md["existing_subscription_id"])
	require.Equal(t, "OpenAI Plus", md["existing_group_name"])
	require.Equal(t, PlatformOpenAI, md["platform"])
	require.Equal(t, 0, repo.createCalls)
	require.Equal(t, 1, repo.lockCalls)
}

func TestCreateSubscription_AllowsDifferentPlatform(t *testing.T) {
	svc, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)

	sub, err := svc.AssignSubscription(context.Background(), &AssignSubscriptionInput{UserID: 7, GroupID: 3, ValidityDays: 30})
	require.NoError(t, err)
	require.Equal(t, int64(3), sub.GroupID)
	require.Equal(t, 1, repo.createCalls)
}

func TestCreateSubscription_ExpiredAndSuspendedStillConflict(t *testing.T) {
	for _, status := range []string{SubscriptionStatusExpired, SubscriptionStatusSuspended} {
		svc, repo := newPlatformGuardFixture()
		seedPlatformSub(repo, 10, 7, 1, status)
		_, err := svc.AssignSubscription(context.Background(), &AssignSubscriptionInput{UserID: 7, GroupID: 2, ValidityDays: 30})
		require.True(t, errors.Is(err, ErrSubscriptionPlatformConflict), "status %s: %v", status, err)
	}
}

func TestCreateSubscription_SoftDeletedDoesNotConflict(t *testing.T) {
	svc, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)
	repo.deleted[10] = true
	delete(repo.byUserGroup, repo.key(7, 1))

	sub, err := svc.AssignSubscription(context.Background(), &AssignSubscriptionInput{UserID: 7, GroupID: 2, ValidityDays: 30})
	require.NoError(t, err)
	require.Equal(t, int64(2), sub.GroupID)
}

func TestAssignOrExtend_SameGroupStillRenews(t *testing.T) {
	svc, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)
	before := repo.byID[10].ExpiresAt

	sub, extended, err := svc.AssignOrExtendSubscription(context.Background(), &AssignSubscriptionInput{UserID: 7, GroupID: 1, ValidityDays: 5})
	require.NoError(t, err)
	require.True(t, extended)
	require.Equal(t, int64(10), sub.ID)
	require.True(t, sub.ExpiresAt.After(before))
}

func TestRestoreSubscription_RejectsWhenOtherGroupSamePlatformExists(t *testing.T) {
	svc, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)
	repo.deleted[10] = true
	seedPlatformSub(repo, 11, 7, 2, SubscriptionStatusActive)

	_, err := svc.RestoreSubscription(context.Background(), 10)
	require.True(t, errors.Is(err, ErrSubscriptionPlatformConflict), "got %v", err)
	require.Equal(t, 0, repo.restoreCall)
}

func (s *platformSubRepoStub) ExtendExpiry(_ context.Context, id int64, expiresAt time.Time) error {
	s.byID[id].ExpiresAt = expiresAt
	return nil
}

func (s *platformSubRepoStub) UpdateNotes(_ context.Context, id int64, notes string) error {
	s.byID[id].Notes = notes
	return nil
}

// A user who already held two same-platform groups before the rule existed can
// still renew either of them (spec: same-group renewal keeps working).
func TestCheckPlatformSlot_AllowsHeldGroupForExistingDuplicates(t *testing.T) {
	svc, repo := newPlatformGuardFixture()
	seedPlatformSub(repo, 10, 7, 1, SubscriptionStatusActive)
	seedPlatformSub(repo, 11, 7, 2, SubscriptionStatusActive)

	require.NoError(t, svc.CheckPlatformSlot(context.Background(), 7, &Group{ID: 1, Platform: PlatformOpenAI}))
	require.NoError(t, svc.CheckPlatformSlot(context.Background(), 7, &Group{ID: 2, Platform: PlatformOpenAI}))
}
