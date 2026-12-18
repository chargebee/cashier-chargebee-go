package cashier

import (
	"context"

	"github.com/chargebee/chargebee-go/v4"
)

// UpdateOption changes what [Subscription.Swap] and
// [Subscription.UpdateQuantity] charge or credit.
type UpdateOption func(*chargebee.SubscriptionUpdateForItemsRequest)

// Prorate charges or credits the customer for the rest of the term, whatever
// the site's proration setting is.
func Prorate(request *chargebee.SubscriptionUpdateForItemsRequest) { request.Prorate = new(true) }

// NoProrate neither charges nor credits the customer for the rest of the term,
// whatever the site's proration setting is.
func NoProrate(request *chargebee.SubscriptionUpdateForItemsRequest) { request.Prorate = new(false) }

// UpdateQuantity changes the quantity of the subscription's plan now, such as
// its number of seats. Addons, a trial, and a scheduled cancellation stay as
// they are. The subscription and its row are updated, without waiting for the
// webhook.
//
// The site's proration setting decides whether the customer pays for the rest
// of the term. If it's off, a higher quantity is free until the next renewal.
// Pass [Prorate] or [NoProrate] to decide that yourself.
//
// Chargebee refuses a quantity below 1, and any for a plan with a flat fee.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) UpdateQuantity(ctx context.Context, quantity int32, options ...UpdateOption) error {
	request := &chargebee.SubscriptionUpdateForItemsRequest{
		SubscriptionItems: []*chargebee.SubscriptionUpdateForItemsSubscriptionItem{
			{ItemPriceId: s.ChargebeePrice, Quantity: new(quantity)},
		},
	}
	for _, option := range options {
		option(request)
	}

	return updateSubscription(ctx, s, request, "quantity")
}
