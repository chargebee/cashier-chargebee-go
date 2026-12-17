package cashier

import (
	"context"
	"errors"
	"fmt"

	"github.com/chargebee/chargebee-go/v4"
)

// PaymentURL returns a link to Chargebee's hosted page where the model's
// customer pays their unpaid invoices. It returns [ErrCustomerNotFound] if the
// model has no customer.
//
// returnURL is optional. Chargebee sends the customer there once they've paid.
// If it's empty, they stay on Chargebee's page, so open the link in a new tab.
//
// Chargebee accepts only the ports 80, 443, 8080, and 8443 in returnURL, and
// answers with an error for any other, such as http://localhost:8000. This
// applies only to this page: [CheckoutURL] and [BillingPortalURL] take any port.
//
// Anyone with the link can see what's due. Redirect the user to it right away,
// and don't store it.
func PaymentURL(ctx context.Context, m Model, returnURL string) (string, error) {
	if !m.billable().HasChargebeeID() {
		return "", ErrCustomerNotFound
	}

	request := &chargebee.HostedPageCollectNowRequest{
		Customer:    &chargebee.HostedPageCollectNowCustomer{Id: *m.billable().ChargebeeID},
		RedirectUrl: returnURL,
	}
	request.SetContext(ctx)
	response, err := From(ctx).Client().HostedPage.CollectNow(request)
	if isNotFound(err) {
		return "", fmt.Errorf("%w: %w", ErrCustomerNotFound, err)
	}
	if err != nil {
		return "", fmt.Errorf("cashier: creating the Chargebee payment page: %w", err)
	}
	if response.HostedPage == nil || response.HostedPage.Url == "" {
		return "", errors.New("cashier: Chargebee's response has no payment link")
	}

	return response.HostedPage.Url, nil
}
