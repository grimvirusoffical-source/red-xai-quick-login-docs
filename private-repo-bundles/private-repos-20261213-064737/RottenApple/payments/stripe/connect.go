package stripe

import (
	"context"
	"net/http"
)

// ConnectAccount is a developer's Express account (Stripe does KYC, tax forms and bank payouts).
type ConnectAccount struct {
	ID               string `json:"id"`
	ChargesEnabled   bool   `json:"charges_enabled"`
	PayoutsEnabled   bool   `json:"payouts_enabled"`
	DetailsSubmitted bool   `json:"details_submitted"`
}

// CreateExpressAccount makes an Express account for a developer team.
func (c *Client) CreateExpressAccount(ctx context.Context, team, email, idem string) (*ConnectAccount, error) {
	f := NewForm().Set("type", "express").Set("email", email).Set("capabilities[transfers][requested]", "true").
		Meta(map[string]string{"team": team})
	var out ConnectAccount
	return &out, c.Do(ctx, http.MethodPost, "/v1/accounts", f, idem, &out)
}

// OnboardingLink returns a one-time Stripe-hosted onboarding URL.
func (c *Client) OnboardingLink(ctx context.Context, account, refreshURL, returnURL, idem string) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	f := NewForm().Set("account", account).Set("refresh_url", refreshURL).Set("return_url", returnURL).Set("type", "account_onboarding")
	return out.URL, c.Do(ctx, http.MethodPost, "/v1/account_links", f, idem, &out)
}

// GetAccount reads onboarding state.
func (c *Client) GetAccount(ctx context.Context, id string) (*ConnectAccount, error) {
	var out ConnectAccount
	return &out, c.Do(ctx, http.MethodGet, "/v1/accounts/"+id, nil, "", &out)
}

// PaymentMethod is the display part of a saved method (never a number: brand + last4 only).
type PaymentMethod struct {
	ID   string `json:"id"`
	Type string `json:"type"`
	Card *struct {
		Brand string `json:"brand"`
		Last4 string `json:"last4"`
	} `json:"card"`
	USBank *struct {
		BankName string `json:"bank_name"`
		Last4    string `json:"last4"`
	} `json:"us_bank_account"`
	PayPal *struct {
		PayerEmail string `json:"payer_email"`
	} `json:"paypal"`
	Customer string `json:"customer"`
}

// GetPaymentMethod reads a payment method for display.
func (c *Client) GetPaymentMethod(ctx context.Context, id string) (*PaymentMethod, error) {
	var out PaymentMethod
	return &out, c.Do(ctx, http.MethodGet, "/v1/payment_methods/"+id, nil, "", &out)
}

// AttachPaymentMethod attaches a method to a customer.
func (c *Client) AttachPaymentMethod(ctx context.Context, pm, customer, idem string) (*PaymentMethod, error) {
	var out PaymentMethod
	return &out, c.Do(ctx, http.MethodPost, "/v1/payment_methods/"+pm+"/attach", NewForm().Set("customer", customer), idem, &out)
}

// DetachPaymentMethod removes a saved method.
func (c *Client) DetachPaymentMethod(ctx context.Context, pm, idem string) error {
	return c.Do(ctx, http.MethodPost, "/v1/payment_methods/"+pm+"/detach", NewForm(), idem, nil)
}
