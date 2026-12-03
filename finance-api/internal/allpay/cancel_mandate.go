package allpay

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type CancelMandateRequest struct {
	ClosureDate time.Time
	ClientDetails
}

func (c *Client) CancelMandate(ctx context.Context, data *CancelMandateRequest) error {
	logger := c.logger(ctx)

	req, err := c.newRequest(ctx, http.MethodDelete,
		fmt.Sprintf("/Customers/%s/%s/%s/Mandates/%s",
			c.schemeCode,
			base64.StdEncoding.EncodeToString([]byte(data.ClientReference)),
			base64.StdEncoding.EncodeToString([]byte(trimChars(data.Surname, 19))),
			data.ClosureDate.Format("2006-01-02"),
		), nil)

	if err != nil {
		logger.Error("unable to build cancel mandate request", "error", err)
		return apiError("Direct Debit cannot be cancelled due to an unexpected system error.")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		logger.Error("unable to send cancel mandate request", "error", err)
		return apiError("Direct Debit cannot be cancelled due to an unexpected system error.")
	}

	defer unchecked(resp.Body.Close)

	if resp.StatusCode == http.StatusUnprocessableEntity {
		var ve ErrorValidation

		err = json.NewDecoder(resp.Body).Decode(&ve)
		if err != nil {
			logger.Error("unable to parse cancel mandate validation response", "error", err)
			return apiError("Direct Debit cannot be cancelled due to an unexpected response from AllPay.")
		}

		if isAlreadyCancelledValidationError(ve) {
			logger.Info("mandate already cancelled in Allpay, treating as success", "messages", ve.Messages)
			return nil
		}

		logger.Error("cancel mandate request returned validation errors", "errors", ve)
		return ve
	}

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(resp.Body)
		logger.Error("cancel mandate request returned unexpected status code", "status", resp.Status, "msg", string(msg))
		return apiError("Direct Debit cannot be cancelled due to an unexpected response from AllPay.")
	}

	return nil
}

func isAlreadyCancelledValidationError(err ErrorValidation) bool {
	const mandateNotFound = "A Direct Debit Mandate was not found for this account"
	const directDebitClosed = "This Direct Debit is closed"
	for _, m := range err.Messages {
		message := strings.TrimSpace(m)
		if strings.EqualFold(message, mandateNotFound) || strings.EqualFold(message, directDebitClosed) {
			return true
		}
	}
	return false
}

func IsNoPaymentScheduleValidationError(err ErrorValidation) bool {
	const message = "A future closure cannot be scheduled because this mandate has no payment schedule. Please close the mandate with today's date."
	for _, m := range err.Messages {
		if strings.EqualFold(strings.TrimSpace(m), message) {
			return true
		}
	}
	return false
}
