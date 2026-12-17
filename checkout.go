package cashier

import (
	"context"
	"errors"
	"fmt"
	"time"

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
//
// To start with a free trial, use [Checkout].
func CheckoutURL(ctx context.Context, m Model, returnURL string, itemPriceIDs ...string) (string, error) {
	return Checkout{ItemPriceIDs: itemPriceIDs, ReturnURL: returnURL}.URL(ctx, m)
}

// Checkout describes a visit to Chargebee's hosted checkout. [CheckoutURL] is
// shorter when you don't need a trial.
type Checkout struct {
	// ItemPriceIDs are a plan's item price, followed by those of any addons and
	// charges to sell with it, one of each.
	ItemPriceIDs []string
	// ReturnURL is where Chargebee sends the customer when they finish or
	// cancel.
	ReturnURL string
	// TrialEnd is when the subscription's free trial ends and the customer is
	// first charged, such as time.Now().AddDate(0, 0, 14). If it's zero, the
	// trial is the one set for the plan in Chargebee, if any.
	TrialEnd time.Time
}

// URL returns a link to the checkout for the model's customer, as [CheckoutURL]
// does.
func (c Checkout) URL(ctx context.Context, m Model) (string, error) {
	if !m.billable().HasChargebeeID() {
		return "", ErrCustomerNotFound
	}
	if len(c.ItemPriceIDs) == 0 {
		return "", errors.New("cashier: a checkout needs a plan's item price ID")
	}

	request := &chargebee.HostedPageCheckoutNewForItemsRequest{
		Customer:    &chargebee.HostedPageCheckoutNewForItemsCustomer{Id: *m.billable().ChargebeeID},
		RedirectUrl: c.ReturnURL,
		CancelUrl:   c.ReturnURL,
	}
	if !c.TrialEnd.IsZero() {
		request.Subscription = &chargebee.HostedPageCheckoutNewForItemsSubscription{TrialEnd: new(c.TrialEnd.Unix())}
	}
	for _, id := range c.ItemPriceIDs {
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
