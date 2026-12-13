package stripe

import (
	"context"
	"net/http"
)

// Customer is a Stripe customer (one per Red-XAI Account that has paid or saved a method).
type Customer struct {
	ID      string `json:"id"`
	Balance int64  `json:"balance"` // Stripe customer balance (cents, negative = credit)
}

// CreateCustomer makes a customer. Only the account id goes to Stripe as metadata; the email is optional.
func (c *Client) CreateCustomer(ctx context.Context, account, email, idem string) (*Customer, error) {
	var out Customer
	f := NewForm().Set("email", email).Meta(map[string]string{"account": account})
	return &out, c.Do(ctx, http.MethodPost, "/v1/customers", f, idem, &out)
}

// Subscription is the part of a Stripe subscription the store keeps.
type Subscription struct {
	ID                string            `json:"id"`
	Status            string            `json:"status"`
	Customer          string            `json:"customer"`
	CurrentPeriodEnd  int64             `json:"current_period_end"`
	CancelAtPeriodEnd bool              `json:"cancel_at_period_end"`
	Metadata          map[string]string `json:"metadata"`
}

// CancelAtPeriodEnd stops renewal; access runs to the end of the paid period.
func (c *Client) CancelAtPeriodEnd(ctx context.Context, subID string, cancel bool, idem string) (*Subscription, error) {
	var out Subscription
	v := "true"
	if !cancel {
		v = "false"
	}
	return &out, c.Do(ctx, http.MethodPost, "/v1/subscriptions/"+subID, NewForm().Set("cancel_at_period_end", v), idem, &out)
}

// GetSubscription reads a subscription.
func (c *Client) GetSubscription(ctx context.Context, subID string) (*Subscription, error) {
	var out Subscription
	return &out, c.Do(ctx, http.MethodGet, "/v1/subscriptions/"+subID, nil, "", &out)
}

// BillingPortal returns a Stripe-hosted page where the person manages their subscriptions and methods.
func (c *Client) BillingPortal(ctx context.Context, customer, returnURL, idem string) (string, error) {
	var out struct {
		URL string `json:"url"`
	}
	err := c.Do(ctx, http.MethodPost, "/v1/billing_portal/sessions", NewForm().Set("customer", customer).Set("return_url", returnURL), idem, &out)
	return out.URL, err
}
