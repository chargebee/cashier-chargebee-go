package cashier

import (
	"context"
	"errors"
	"fmt"

	"github.com/chargebee/chargebee-go/v4"
)

// BillingPortalURL returns a link to Chargebee's self-serve portal, already
// logged in as the model's customer. Chargebee sends them to returnURL when
// they log out of the portal. It returns [ErrCustomerNotFound] if the model has
// no customer.
//
// The link works once, within an hour, and gives access to the customer's
// billing. Redirect the user to it right away, and don't store it.
func BillingPortalURL(ctx context.Context, m Model, returnURL string) (string, error) {
	if !m.billable().HasChargebeeID() {
		return "", ErrCustomerNotFound
	}

	request := &chargebee.PortalSessionCreateRequest{
		Customer:    &chargebee.PortalSessionCreateCustomer{Id: *m.billable().ChargebeeID},
		RedirectUrl: returnURL,
	}
	request.SetContext(ctx)
	response, err := From(ctx).Client().PortalSession.Create(request)
	if isNotFound(err) {
		return "", fmt.Errorf("%w: %w", ErrCustomerNotFound, err)
	}
	if err != nil {
		return "", fmt.Errorf("cashier: creating the Chargebee portal session: %w", err)
	}
	if response.PortalSession == nil || response.PortalSession.AccessUrl == "" {
		return "", errors.New("cashier: Chargebee's response has no portal link")
	}

	return response.PortalSession.AccessUrl, nil
}

// isNotFound reports whether Chargebee answered that the resource, such as the
// customer, doesn't exist.
func isNotFound(err error) bool {
	apiErr, ok := errors.AsType[*chargebee.Error](err)

	return ok && apiErr.APIErrorCode == "resource_not_found"
}
