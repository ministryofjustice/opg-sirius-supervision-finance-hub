package allpay

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestCancelMandate_Success(t *testing.T) {
	schemeCode := "SCHEME123"

	date := time.Now()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("Expected DELETE, got %s", r.Method)
		}
		today := date.Format("2006-01-02")
		if r.URL.Path != "/AllpayApi/Customers/SCHEME123/MTIzNDU2Nzg=/Q2FuY2VsbWFu/Mandates/"+today {
			t.Errorf("Unexpected URL path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer ts.Close()

	c := &Client{
		http: ts.Client(),
		Envs: Envs{
			schemeCode: schemeCode,
			apiHost:    ts.URL,
		},
	}

	err := c.CancelMandate(testContext(), &CancelMandateRequest{
		ClosureDate: date,
		ClientDetails: ClientDetails{
			ClientReference: "12345678",
			Surname:         " Cancelman ", // whitespace should be stripped before encoding
		},
	})
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestCancelMandate_RequestCreationFails(t *testing.T) {
	c := &Client{
		http: http.DefaultClient,
		Envs: Envs{
			schemeCode: "SCHEME123",
			apiHost:    "http://[::1]:namedport/", // Invalid URL
		},
	}

	err := c.CancelMandate(testContext(), &CancelMandateRequest{
		ClosureDate: time.Now(),
		ClientDetails: ClientDetails{
			ClientReference: "12345678",
			Surname:         "Cancelman",
		},
	})
	if err == nil {
		t.Error("Expected error due to request creation failure")
	}
}

func TestCancelMandate_UnexpectedStatus(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusCreated)
	}))
	defer ts.Close()

	c := &Client{
		http: ts.Client(),
		Envs: Envs{
			schemeCode: "SCHEME123",
			apiHost:    ts.URL,
		},
	}

	err := c.CancelMandate(testContext(), &CancelMandateRequest{
		ClosureDate: time.Now(),
		ClientDetails: ClientDetails{
			ClientReference: "12345678",
			Surname:         "Cancelman",
		},
	})
	if err == nil {
		t.Error("Expected error due to unexpected status code")
	}
}

func TestCancelMandateWhenAlreadyCancelled_ReturnsNil(t *testing.T) {
	schemeCode := "SCHEME123"

	date := time.Now()
	alreadyCancelled := ErrorValidation{Messages: []string{"A Direct Debit Mandate was not found for this account"}}
	body, _ := json.Marshal(alreadyCancelled)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete {
			t.Errorf("Expected DELETE, got %s", r.Method)
		}
		today := date.Format("2006-01-02")
		if r.URL.Path != "/AllpayApi/Customers/SCHEME123/MTIzNDU2Nzg=/Q2FuY2VsbWFu/Mandates/"+today {
			t.Errorf("Unexpected URL path: %s", r.URL.Path)
		}
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write(body)
	}))
	defer ts.Close()

	c := &Client{
		http: ts.Client(),
		Envs: Envs{
			schemeCode: schemeCode,
			apiHost:    ts.URL,
		},
	}

	err := c.CancelMandate(testContext(), &CancelMandateRequest{
		ClosureDate: date,
		ClientDetails: ClientDetails{
			ClientReference: "12345678",
			Surname:         " Cancelman ", // whitespace should be stripped before encoding
		},
	})
	if err != nil {
		t.Errorf("Expected no error, got %v", err)
	}
}

func TestCancelMandate_ValidationErrorValidJSON(t *testing.T) {
	ve := ErrorValidation{Messages: []string{"Some generic validation message"}}
	body, _ := json.Marshal(ve)

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = w.Write(body)
	}))
	defer ts.Close()

	c := &Client{
		http: ts.Client(),
		Envs: Envs{
			schemeCode: "SCHEME123",
			apiHost:    ts.URL,
		},
	}

	err := c.CancelMandate(testContext(), &CancelMandateRequest{
		ClosureDate: time.Now(),
		ClientDetails: ClientDetails{
			ClientReference: "12345678",
			Surname:         "Cancelman",
		},
	})

	var validationErr ErrorValidation
	if !errors.As(err, &validationErr) {

		t.Errorf("Expected ErrorValidation, got %v", err)
	}
}

func TestCancelMandate_NoPaymentScheduleValidationResponse(t *testing.T) {
	message := "A future closure cannot be scheduled because this mandate has no payment schedule. Please close the mandate with today's date."
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_ = json.NewEncoder(w).Encode(ErrorValidation{Messages: []string{message}})
	}))
	defer ts.Close()

	c := &Client{http: ts.Client(), Envs: Envs{schemeCode: "SCHEME123", apiHost: ts.URL}}
	err := c.CancelMandate(testContext(), &CancelMandateRequest{
		ClosureDate: time.Now().AddDate(0, 0, 1),
		ClientDetails: ClientDetails{
			ClientReference: "12345678",
			Surname:         "Cancelman",
		},
	})
	var validationErr ErrorValidation
	if !errors.As(err, &validationErr) || !IsNoPaymentScheduleValidationError(validationErr) {
		t.Errorf("Expected no-payment-schedule validation error, got %v", err)
	}
}

func TestIsAlreadyCancelledValidationError(t *testing.T) {
	testCases := []struct {
		name     string
		messages []string
		want     bool
	}{
		{
			name:     "mandate not found message",
			messages: []string{"A Direct Debit Mandate was not found for this account"},
			want:     true,
		},
		{
			name:     "direct debit closed message",
			messages: []string{"This Direct Debit is closed"},
			want:     true,
		},
		{
			name:     "case and whitespace",
			messages: []string{"other message", "  THIS DIRECT DEBIT IS CLOSED  "},
			want:     true,
		},
		{
			name:     "partial message",
			messages: []string{"This Direct Debit is closed. The details cannot be updated."},
			want:     true,
		},
		{
			name:     "unrelated validation message",
			messages: []string{"Some generic validation message"},
			want:     false,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := isAlreadyCancelledValidationError(ErrorValidation{Messages: tc.messages})
			if got != tc.want {
				t.Errorf("isAlreadyCancelledValidationError() = %t, want %t", got, tc.want)
			}
		})
	}
}

func TestIsNoPaymentScheduleValidationError(t *testing.T) {
	const message = "A future closure cannot be scheduled because this mandate has no payment schedule. Please close the mandate with today's date."
	for _, tc := range []struct {
		name     string
		messages []string
		want     bool
	}{
		{"matching message", []string{"another message", message}, true},
		{"case and whitespace", []string{"  A FUTURE CLOSURE CANNOT BE SCHEDULED BECAUSE THIS MANDATE HAS NO PAYMENT SCHEDULE. PLEASE CLOSE THE MANDATE WITH TODAY'S DATE.  "}, true},
		{"unrelated message", []string{"Some generic validation message"}, false},
		{"partial message", []string{"this mandate has no payment schedule"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := IsNoPaymentScheduleValidationError(ErrorValidation{Messages: tc.messages}); got != tc.want {
				t.Errorf("IsNoPaymentScheduleValidationError() = %t, want %t", got, tc.want)
			}
		})
	}
}
