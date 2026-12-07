package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/ministryofjustice/opg-go-common/telemetry"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/finance-api/internal/allpay"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/finance-api/internal/event"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/finance-api/internal/store"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/shared"
	"github.com/stretchr/testify/assert"
)

func (suite *IntegrationSuite) TestService_CancelDirectDebitMandate() {
	ctx := suite.ctx
	seeder := suite.cm.Seeder(ctx, suite.T())

	today := time.Now().UTC().Truncate(24 * time.Hour)

	seeder.SeedData(
		"INSERT INTO public.persons VALUES (11, NULL, NULL, 'Person', NULL, NULL, NULL, NULL, FALSE, FALSE, NULL, NULL, 'Client', NULL);",
		"INSERT INTO finance_client VALUES (1, 11, '1234', 'DIRECT DEBIT', NULL, '1234567T');",
		`INSERT INTO public.addresses VALUES (1, 11, '["1 Test Street"]', 'Testtown', NULL, 'TE1 1ST', NULL);`,
		fmt.Sprintf("INSERT INTO pending_collection VALUES (1, 1, '%s', 12300, 'PENDING', NULL, '2025-10-10', 1)", today.AddDate(0, 0, 1).Format("2006-01-02")),  // don't cancel but use for closure date calc
		fmt.Sprintf("INSERT INTO pending_collection VALUES (2, 1, '%s', 12300, 'PENDING', NULL, '2025-10-10', 1)", today.AddDate(0, 0, 10).Format("2006-01-02")), // cancel
	)

	Store := store.New(seeder.Conn)
	allpayMock := mockAllpay{}
	dispatchMock := mockDispatch{}
	govUKMock := &mockGovUK{}

	s := &Service{
		store:    Store,
		allpay:   &allpayMock,
		dispatch: &dispatchMock,
		govUK:    govUKMock,
		tx:       seeder.Conn,
		env:      &Env{AllpayEnabled: true},
	}

	err := s.CancelDirectDebitMandate(ctx, 11, shared.CancelMandate{
		AllPayCustomer: shared.AllPayCustomer{
			ClientReference: "1234567T",
			Surname:         "Nameson",
		},
	})
	assert.NoError(suite.T(), err)

	assert.Equal(suite.T(), "CancelMandate", allpayMock.called[0])
	assert.Equal(suite.T(), today.AddDate(0, 0, 2).UTC().Truncate(24*time.Hour), allpayMock.closureDate)

	rows := seeder.QueryRow(ctx, "SELECT payment_method FROM supervision_finance.finance_client WHERE id = 1")
	var paymentMethod string
	_ = rows.Scan(&paymentMethod)

	assert.Equal(suite.T(), "DEMANDED", paymentMethod)

	rows = seeder.QueryRow(ctx, "SELECT id FROM supervision_finance.pending_collection WHERE status = 'CANCELLED'")
	var id int
	_ = rows.Scan(&id)

	assert.Equal(suite.T(), 2, id)

	assert.Equal(suite.T(), event.PaymentMethod{
		ClientID:      11,
		PaymentMethod: shared.PaymentMethodDemanded,
	}, dispatchMock.event)
}

func (suite *IntegrationSuite) TestService_CancelDirectDebitMandate_fails() {
	ctx := suite.ctx
	seeder := suite.cm.Seeder(ctx, suite.T())

	seeder.SeedData(
		"INSERT INTO public.persons VALUES (11, NULL, NULL, 'Person', NULL, NULL, NULL, NULL, FALSE, FALSE, NULL, NULL, 'Client', NULL);",
		"INSERT INTO finance_client VALUES (1, 11, '1234', 'DIRECT DEBIT', NULL, '1234567T');",
		`INSERT INTO public.addresses VALUES (1, 11, '["1 Test Street"]', 'Testtown', NULL, 'TE1 1ST', NULL);`,
	)

	Store := store.New(seeder.Conn)
	allpayMock := mockAllpay{
		errs: map[string]error{"CancelMandate": errors.New("some error")},
	}
	dispatchMock := mockDispatch{}
	govUKMock := &mockGovUK{}

	s := &Service{
		store:    Store,
		allpay:   &allpayMock,
		dispatch: &dispatchMock,
		govUK:    govUKMock,
		tx:       seeder.Conn,
		env:      &Env{AllpayEnabled: true},
	}

	err := s.CancelDirectDebitMandate(ctx, 11, shared.CancelMandate{
		AllPayCustomer: shared.AllPayCustomer{
			ClientReference: "1234567T",
			Surname:         "Nameson",
		},
	})
	assert.Error(suite.T(), err)

	assert.Equal(suite.T(), "CancelMandate", allpayMock.called[0])

	rows := seeder.QueryRow(ctx, "SELECT payment_method FROM supervision_finance.finance_client WHERE id = 1")
	var paymentMethod string
	_ = rows.Scan(&paymentMethod)

	assert.Equal(suite.T(), "DIRECT DEBIT", paymentMethod) // not changed when unable to update in allpay
	assert.Nil(suite.T(), dispatchMock.event)              // event should not have been sent
}

func (suite *IntegrationSuite) TestService_CancelDirectDebitMandate_skips_allpay_when_disabled() {
	ctx := suite.ctx
	seeder := suite.cm.Seeder(ctx, suite.T())

	today := time.Now()

	seeder.SeedData(
		"INSERT INTO public.persons VALUES (11, NULL, NULL, 'Person', NULL, NULL, NULL, NULL, FALSE, FALSE, NULL, NULL, 'Client', NULL);",
		"INSERT INTO finance_client VALUES (1, 11, '1234', 'DIRECT DEBIT', NULL, '1234567T');",
		`INSERT INTO public.addresses VALUES (1, 11, '["1 Test Street"]', 'Testtown', NULL, 'TE1 1ST', NULL);`,
		fmt.Sprintf("INSERT INTO pending_collection VALUES (1, 1, '%s', 12300, 'PENDING', NULL, '2025-10-10', 1)", today.AddDate(0, 0, 10).Format("2006-01-02")),
	)

	Store := store.New(seeder.Conn)
	allpayMock := mockAllpay{errs: map[string]error{"CancelMandate": errors.New("should not be called")}}
	dispatchMock := mockDispatch{}
	govUKMock := &mockGovUK{}

	s := &Service{
		store:    Store,
		allpay:   &allpayMock,
		dispatch: &dispatchMock,
		govUK:    govUKMock,
		tx:       seeder.Conn,
		env:      &Env{AllpayEnabled: false},
	}

	err := s.CancelDirectDebitMandate(ctx, 11, shared.CancelMandate{
		AllPayCustomer: shared.AllPayCustomer{
			ClientReference: "1234567T",
			Surname:         "Nameson",
		},
	})
	assert.NoError(suite.T(), err)
	assert.Empty(suite.T(), allpayMock.called)

	rows := seeder.QueryRow(ctx, "SELECT payment_method FROM supervision_finance.finance_client WHERE id = 1")
	var paymentMethod string
	_ = rows.Scan(&paymentMethod)
	assert.Equal(suite.T(), "DEMANDED", paymentMethod)

	assert.Equal(suite.T(), event.PaymentMethod{
		ClientID:      11,
		PaymentMethod: shared.PaymentMethodDemanded,
	}, dispatchMock.event)
}

func (suite *IntegrationSuite) TestService_CancelDirectDebitMandate_skips_when_not_direct_debit() {
	ctx := suite.ctx
	seeder := suite.cm.Seeder(ctx, suite.T())

	seeder.SeedData(
		"INSERT INTO public.persons VALUES (11, NULL, NULL, 'Person', NULL, NULL, NULL, NULL, FALSE, FALSE, NULL, NULL, 'Client', NULL);",
		`INSERT INTO public.addresses VALUES (1, 11, '["1 Test Street"]', 'Testtown', NULL, 'TE1 1ST', NULL);`,
		"INSERT INTO finance_client VALUES (1, 11, '1234', 'DEMANDED', NULL, '1234567T');",
	)

	Store := store.New(seeder.Conn)
	allpayMock := mockAllpay{}
	dispatchMock := mockDispatch{}
	govUKMock := &mockGovUK{}

	s := &Service{
		store:    Store,
		allpay:   &allpayMock,
		dispatch: &dispatchMock,
		govUK:    govUKMock,
		tx:       seeder.Conn,
		env:      &Env{AllpayEnabled: true},
	}

	err := s.CancelDirectDebitMandate(ctx, 11, shared.CancelMandate{
		AllPayCustomer: shared.AllPayCustomer{
			ClientReference: "1234567T",
			Surname:         "Nameson",
		},
	})
	assert.NoError(suite.T(), err)
	assert.Empty(suite.T(), allpayMock.called)
	assert.Nil(suite.T(), dispatchMock.event)
}

func TestCalculateClosureDate(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	govUKMock := mockGovUK{
		NonWorkingDays: []time.Time{
			today.AddDate(0, 0, 4), // non-working day on day 4
		},
	}
	s := &Service{
		govUK: &govUKMock,
	}

	tests := []struct {
		name        string
		collections []store.GetPendingCollectionsRow
		want        time.Time
	}{
		{
			name:        "no pending collections",
			collections: []store.GetPendingCollectionsRow{},
			want:        today,
		},
		{
			name: "pending collection on day 1",
			collections: []store.GetPendingCollectionsRow{
				{
					ID:     1,
					Amount: 12345,
					CollectionDate: pgtype.Date{
						Time:             today.AddDate(0, 0, 1),
						InfinityModifier: 0,
						Valid:            true,
					},
				},
			},
			want: today.AddDate(0, 0, 2),
		},
		{
			name: "pending collection on day 2",
			collections: []store.GetPendingCollectionsRow{
				{
					ID:     1,
					Amount: 12345,
					CollectionDate: pgtype.Date{
						Time:             today.AddDate(0, 0, 2),
						InfinityModifier: 0,
						Valid:            true,
					},
				},
			},
			want: today.AddDate(0, 0, 3),
		},
		{
			name: "pending collection on day 3",
			collections: []store.GetPendingCollectionsRow{
				{
					ID:     1,
					Amount: 12345,
					CollectionDate: pgtype.Date{
						Time:             today.AddDate(0, 0, 3),
						InfinityModifier: 0,
						Valid:            true,
					},
				},
			},
			want: today.AddDate(0, 0, 5), // non-working day on day 4
		},
		{
			name: "pending collection on day 4",
			collections: []store.GetPendingCollectionsRow{
				{
					ID:     1,
					Amount: 12345,
					CollectionDate: pgtype.Date{
						Time:             today.AddDate(0, 0, 4),
						InfinityModifier: 0,
						Valid:            true,
					},
				},
			},
			want: today.AddDate(0, 0, 5),
		},
		{
			name: "pending collection in past",
			collections: []store.GetPendingCollectionsRow{
				{
					ID:     1,
					Amount: 12345,
					CollectionDate: pgtype.Date{
						Time:             today.AddDate(0, -1, 0),
						InfinityModifier: 0,
						Valid:            true,
					},
				},
			},
			want: today,
		},
		{
			name: "pending collection today",
			collections: []store.GetPendingCollectionsRow{
				{CollectionDate: pgtype.Date{Time: today, Valid: true}},
			},
			want: today,
		},
		{
			name: "future collection beyond BACS window",
			collections: []store.GetPendingCollectionsRow{
				{CollectionDate: pgtype.Date{Time: today.AddDate(0, 0, 20), Valid: true}},
			},
			want: today,
		},
		{
			name: "multiple pending collections",
			collections: []store.GetPendingCollectionsRow{
				{
					ID:     1,
					Amount: 12345,
					CollectionDate: pgtype.Date{
						Time:             today.AddDate(0, 0, 1),
						InfinityModifier: 0,
						Valid:            true,
					},
				},
				{
					ID:     2,
					Amount: 12345,
					CollectionDate: pgtype.Date{
						Time:             today.AddDate(0, 0, 2),
						InfinityModifier: 0,
						Valid:            true,
					},
				},
				{
					ID:     3,
					Amount: 12345,
					CollectionDate: pgtype.Date{
						Time:             today.AddDate(0, 0, 20),
						InfinityModifier: 0,
						Valid:            true,
					},
				},
			},
			want: today.AddDate(0, 0, 3),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			actual, err := s.calculateClosureDate(context.Background(), tt.collections)
			assert.NoError(t, err)
			assert.Equalf(t, tt.want.UTC().Truncate(24*time.Hour), actual.UTC().Truncate(24*time.Hour), tt.name)
		})
	}
}

func TestCalculateClosureDateWithoutFutureCollectionsDoesNotAdjustToday(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	govUK := &mockGovUK{
		NonWorkingDays: []time.Time{today},
		errs:           map[string]error{"NextWorkingDayOnOrAfterX": errors.New("unavailable")},
	}
	s := &Service{govUK: govUK}
	date, err := s.calculateClosureDate(context.Background(), nil)
	assert.NoError(t, err)
	assert.Equal(t, today, date)
	assert.Equal(t, []string{"AddWorkingDays"}, govUK.called)
}

func TestCalculateClosureDateFutureCollectionsRequiresBACSDate(t *testing.T) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	expectedErr := errors.New("unavailable")
	govUK := &mockGovUK{errs: map[string]error{"AddWorkingDays": expectedErr}}
	s := &Service{govUK: govUK}
	date, err := s.calculateClosureDate(context.Background(), []store.GetPendingCollectionsRow{
		{CollectionDate: pgtype.Date{Time: today, Valid: true}},
		{CollectionDate: pgtype.Date{Time: today.AddDate(0, 0, 1), Valid: true}},
	})
	assert.ErrorIs(t, err, expectedErr)
	assert.True(t, date.IsZero())
	assert.Equal(t, []string{"AddWorkingDays"}, govUK.called)
}

type cancelMandateSequence struct {
	mockAllpay
	requests []allpay.CancelMandateRequest
	errors   []error
}

func (m *cancelMandateSequence) CancelMandate(_ context.Context, request *allpay.CancelMandateRequest) error {
	m.requests = append(m.requests, *request)
	if len(m.requests) > len(m.errors) {
		return nil
	}
	return m.errors[len(m.requests)-1]
}

func TestCancelMandateRetry(t *testing.T) {
	ctx := telemetry.ContextWithLogger(context.Background(), telemetry.NewLogger("test"))
	today := time.Now().UTC().Truncate(24 * time.Hour)
	future := today.AddDate(0, 0, 3)
	noSchedule := allpay.ErrorValidation{Messages: []string{"A future closure cannot be scheduled because this mandate has no payment schedule. Please close the mandate with today's date."}}
	otherValidation := allpay.ErrorValidation{Messages: []string{"Another validation error"}}
	retryError := errors.New("retry failed")
	for _, tc := range []struct {
		name      string
		date      time.Time
		errors    []error
		wantDates []time.Time
		wantErr   error
	}{
		{"retry matching validation", future, []error{noSchedule, nil}, []time.Time{future, today}, nil},
		{"retry wrapped validation", future, []error{fmt.Errorf("allpay: %w", noSchedule), nil}, []time.Time{future, today}, nil},
		{"retry failure is returned", future, []error{noSchedule, retryError}, []time.Time{future, today}, retryError},
		{"no repeated retry", future, []error{noSchedule, noSchedule}, []time.Time{future, today}, noSchedule},
		{"no retry for today", today, []error{noSchedule}, []time.Time{today}, noSchedule},
		{"no retry for other validation", future, []error{otherValidation}, []time.Time{future}, otherValidation},
		{"no retry on success", future, nil, []time.Time{future}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &cancelMandateSequence{errors: tc.errors}
			s := &Service{allpay: mock}
			request := &allpay.CancelMandateRequest{
				ClosureDate: tc.date,
				ClientDetails: allpay.ClientDetails{
					ClientReference: "1234567T",
					Surname:         "Nameson",
				},
			}
			date, err := s.cancelMandate(ctx, request)
			assert.Equal(t, tc.wantErr, err)
			assert.Equal(t, tc.wantDates[len(tc.wantDates)-1], date)
			assert.Equal(t, tc.date, request.ClosureDate)
			if assert.Len(t, mock.requests, len(tc.wantDates)) {
				for i, want := range tc.wantDates {
					assert.Equal(t, want, mock.requests[i].ClosureDate)
					assert.Equal(t, request.ClientDetails, mock.requests[i].ClientDetails)
				}
			}
		})
	}
}

func (suite *IntegrationSuite) TestService_CancelDirectDebitMandate_retriesWithoutSchedule() {
	ctx := suite.ctx
	seeder := suite.cm.Seeder(ctx, suite.T())
	today := time.Now().UTC().Truncate(24 * time.Hour)
	seeder.SeedData(
		"INSERT INTO public.persons VALUES (11, NULL, NULL, 'Person', NULL, NULL, NULL, NULL, FALSE, FALSE, NULL, NULL, 'Client', NULL);",
		"INSERT INTO finance_client VALUES (1, 11, '1234', 'DIRECT DEBIT', NULL, '1234567T');",
		`INSERT INTO public.addresses VALUES (1, 11, '["1 Test Street"]', 'Testtown', NULL, 'TE1 1ST', NULL);`,
		fmt.Sprintf("INSERT INTO pending_collection VALUES (1, 1, '%s', 12300, 'PENDING', NULL, '2025-10-10', 1)", today.AddDate(0, 0, 1).Format("2006-01-02")),
		fmt.Sprintf("INSERT INTO pending_collection VALUES (2, 1, '%s', 12300, 'PENDING', NULL, '2025-10-10', 1)", today.AddDate(0, 0, 10).Format("2006-01-02")),
	)
	mock := &cancelMandateSequence{errors: []error{
		allpay.ErrorValidation{Messages: []string{"A future closure cannot be scheduled because this mandate has no payment schedule. Please close the mandate with today's date."}},
		nil,
	}}
	dispatch := &mockDispatch{}
	s := &Service{store: store.New(seeder.Conn), allpay: mock, dispatch: dispatch, govUK: &mockGovUK{}, tx: seeder.Conn, env: &Env{AllpayEnabled: true}}

	err := s.CancelDirectDebitMandate(ctx, 11, shared.CancelMandate{AllPayCustomer: shared.AllPayCustomer{
		ClientReference: "1234567T",
		Surname:         "Nameson",
	}})
	assert.NoError(suite.T(), err)
	if assert.Len(suite.T(), mock.requests, 2) {
		assert.Equal(suite.T(), today.AddDate(0, 0, 2), mock.requests[0].ClosureDate)
		assert.Equal(suite.T(), today, mock.requests[1].ClosureDate)
	}
	var cancelled int
	err = seeder.QueryRow(ctx, "SELECT count(*) FROM supervision_finance.pending_collection WHERE status = 'CANCELLED'").Scan(&cancelled)
	assert.NoError(suite.T(), err)
	assert.Equal(suite.T(), 2, cancelled)
	assert.Equal(suite.T(), event.PaymentMethod{ClientID: 11, PaymentMethod: shared.PaymentMethodDemanded}, dispatch.event)
}
