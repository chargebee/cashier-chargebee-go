package cashier

import (
	"context"
	"errors"
	"fmt"

	"github.com/chargebee/chargebee-go/v4"
)

// CheckoutURL returns a link to Chargebee's hosted checkout, where the model's
// customer pays for a new subscription. itemPriceIDs are a plan's item price,
// followed by those of any addons and charges to sell with it, one of each.
// Chargebee sends the customer to returnURL when they finish or cancel. It
// returns [ErrCustomerNotFound] if the model has no customer.
//
// Each checkout starts another subscription, even if the customer has one.
// [Subscriptions] returns it once Chargebee's webhook arrives, often a few
// seconds after the visit to returnURL, which anyone can make.
func CheckoutURL(ctx context.Context, m Model, returnURL string, itemPriceIDs ...string) (string, error) {
	if !m.billable().HasChargebeeID() {
		return "", ErrCustomerNotFound
	}
	if len(itemPriceIDs) == 0 {
		return "", errors.New("cashier: a checkout needs a plan's item price ID")
	}

	request := &chargebee.HostedPageCheckoutNewForItemsRequest{
		Customer:    &chargebee.HostedPageCheckoutNewForItemsCustomer{Id: *m.billable().ChargebeeID},
		RedirectUrl: returnURL,
		CancelUrl:   returnURL,
	}
	for _, id := range itemPriceIDs {
		request.SubscriptionItems = append(request.SubscriptionItems, &chargebee.HostedPageCheckoutNewForItemsSubscriptionItem{
			ItemPriceId: id,
			Quantity:    new(int32(1)),
		})
	}
	request.SetContext(ctx)
	response, err := From(ctx).Client().HostedPage.CheckoutNewForItems(request)
	if err != nil {
		return "", fmt.Errorf("cashier: creating the Chargebee checkout: %w", err)
	}
	if response.HostedPage == nil || response.HostedPage.Url == "" {
		return "", errors.New("cashier: Chargebee's response has no checkout link")
	}

	return response.HostedPage.Url, nil
}
