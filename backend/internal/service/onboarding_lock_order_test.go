//go:build unit

package service

import (
	"context"
	"errors"
	"testing"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"

	dbent "github.com/Wei-Shaw/sub2api/ent"
)

// Subscription assign/switch take the platform lock and then touch the users row
// (FK check or row lock). Reconciliation must take the platform locks first too,
// otherwise the two paths can deadlock.
func TestOnboardingMutateUserLocksPlatformsBeforeUserRow(t *testing.T) {
	database, mock, err := sqlmock.New()
	require.NoError(t, err)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, database)))
	t.Cleanup(func() { _ = client.Close() })
	svc := NewServiceCenterService(client, &onboardingTestAdmin{}, nil, &SubscriptionService{userSubRepo: &onboardingTestSubscriptions{}, groupRepo: onboardingTestGroups()}, nil, nil, nil)

	stop := errors.New("stop after locks")
	mock.ExpectBegin()
	mock.ExpectExec("SELECT id FROM onboarding_config").WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectQuery("SELECT DISTINCT platform FROM groups").WillReturnRows(sqlmock.NewRows([]string{"platform"}).AddRow(PlatformAnthropic).AddRow(PlatformOpenAI))
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs(int64(7), PlatformAnthropic).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("SELECT pg_advisory_xact_lock").WithArgs(int64(7), PlatformOpenAI).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectExec("SELECT id FROM users").WithArgs(int64(7)).WillReturnResult(sqlmock.NewResult(0, 1))
	mock.ExpectRollback()

	err = svc.mutateUser(context.Background(), 7, 0, func(context.Context) error { return stop })
	require.ErrorIs(t, err, stop)
	require.NoError(t, mock.ExpectationsWereMet())
}
