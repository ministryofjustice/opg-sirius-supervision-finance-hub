package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/finance-api/internal/allpay"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/finance-api/internal/auth"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/finance-api/internal/event"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/finance-api/internal/store"
	"github.com/ministryofjustice/opg-sirius-supervision-finance-hub/shared"
)

func (s *Service) CancelDirectDebitMandate(ctx context.Context, clientID int32, cancelMandate shared.CancelMandate) error {
	client, err := s.store.GetClientById(ctx, clientID)
	if err != nil {
		return err
	}
	if client.PaymentMethod != shared.PaymentMethodDirectDebit.Key() {
		return nil
	}

	tx, err := s.BeginStoreTxForClient(ctx, clientID)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var (
		paymentMethod pgtype.Text
		id            pgtype.Int4
		createdBy     pgtype.Int4
	)

	_ = paymentMethod.Scan(shared.PaymentMethodDemanded.Key())
	_ = store.ToInt4(&id, clientID)
	_ = store.ToInt4(&createdBy, ctx.(auth.Context).User.ID)

	// update payment method first, in case this fails
	err = tx.SetPaymentMethod(ctx, store.SetPaymentMethodParams{
		PaymentMethod: paymentMethod,
		ClientID:      id,
		CreatedBy:     createdBy,
	})
	if err != nil {
		return err
	}

	collections, err := tx.GetPendingCollections(ctx, clientID)
	if err != nil {
		s.Logger(ctx).Error(fmt.Sprintf("Error fetching pending collections for mandate cancellation, rolling back payment method change for client : %d", clientID), slog.String("err", err.Error()))
		return err
	}

	closureDate, err := s.calculateClosureDate(ctx, collections)
	if err != nil {
		s.Logger(ctx).Error(fmt.Sprintf("Error calculating closure date for mandate, rolling back payment method change for client : %d", clientID), slog.String("err", err.Error()))
		return err
	}

	// update allpay
	clientDetails := allpay.ClientDetails{
		ClientReference: cancelMandate.ClientReference,
		Surname:         cancelMandate.Surname,
	}

	if s.env.AllpayEnabled {
		closureDate, err = s.cancelMandate(ctx, &allpay.CancelMandateRequest{
			ClosureDate:   closureDate,
			ClientDetails: clientDetails,
		})

		if err != nil {
			s.Logger(ctx).Error(fmt.Sprintf("Error cancelling mandate with allpay, rolling back payment method change for client : %d", clientID), slog.String("err", err.Error()))
			return err
		}
	} else {
		s.Logger(ctx).Info(
			fmt.Sprintf("Skipping direct debit mandate closure for client id %d as Allpay is disabled in this environment", clientID),
		)
	}

	err = s.dispatch.PaymentMethodChanged(ctx, event.PaymentMethod{
		ClientID:      int(clientID),
		PaymentMethod: shared.PaymentMethodDemanded,
	})
	if err != nil {
		return err
	}

	err = tx.Commit(ctx)
	if err != nil {
		return err
	}

	// remove schedules after committing the transaction, as the mandate has already been cancelled in Allpay, and we are unable to roll that back
	return s.cancelPendingCollections(ctx, closureDate, collections)
}

/**
 * cancelMandate attempts to cancel the mandate with Allpay. If we expect a future closure date but the mandate or schedule
 * has already been closed in Allpay, it will return a validation error. In this case, we retry with today's date.
 */
func (s *Service) cancelMandate(ctx context.Context, request *allpay.CancelMandateRequest) (time.Time, error) {
	err := s.allpay.CancelMandate(ctx, request)
	today := time.Now().UTC().Truncate(24 * time.Hour)
	var validationErr allpay.ErrorValidation
	if request.ClosureDate.After(today) && errors.As(err, &validationErr) && allpay.IsNoPaymentScheduleValidationError(validationErr) {
		s.Logger(ctx).Info("Retrying mandate cancellation with today's date because Allpay has no payment schedule")
		retry := *request
		retry.ClosureDate = today
		return today, s.allpay.CancelMandate(ctx, &retry)
	}
	return request.ClosureDate, err
}

/**
 * calculateClosureDate returns the closure date for the mandate. As BACS takes three working days to process a Direct Debit
 * collection, we have no certainty for whether a pending collection in that period will be collected. To avoid a situation
 * where we record a payment that isn't processed, or fail to process a collection that is collected, this function finds
 * the pending collections that fall within those three working days and sets the closure date to the next working day.
 * If there are no future collections in that period, the mandate is closed today, even on a non-working day.
 */
func (s *Service) calculateClosureDate(ctx context.Context, collections []store.GetPendingCollectionsRow) (time.Time, error) {
	today := time.Now().UTC().Truncate(24 * time.Hour)
	closureDate := today
	bacsDate, err := s.govUK.AddWorkingDays(ctx, today.AddDate(0, 0, 1), 3)
	if err != nil {
		return time.Time{}, err
	}
	for _, pc := range collections {
		collectionTime := pc.CollectionDate.Time.Truncate(24 * time.Hour)
		if !collectionTime.After(today) || collectionTime.Before(closureDate) || collectionTime.After(bacsDate) {
			continue
		}

		closureDate = collectionTime.AddDate(0, 0, 1)
	}
	if closureDate.Equal(today) {
		return today, nil
	}
	return s.govUK.NextWorkingDayOnOrAfterX(ctx, closureDate, closureDate.Day()) // will return the closure date if it is a working day
}

func (s *Service) cancelPendingCollections(ctx context.Context, closureDate time.Time, collections []store.GetPendingCollectionsRow) error {
	for _, pc := range collections {
		if pc.CollectionDate.Time.After(closureDate) {
			err := s.store.CancelPendingCollection(ctx, pc.ID)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
