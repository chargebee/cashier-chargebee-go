package cashier

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/model"
)

// SwapSubscription moves the subscription to another plan now, given the plan's
// item price ID. Both s and its row are updated, without waiting for the
// webhook.
//
// The quantity and the rest of a trial are kept. Addons and charges are removed.
// A scheduled cancellation is undone, so the subscription renews. Chargebee
// refuses a plan from another product family.
//
// The site's proration setting decides what the customer pays now, unless you
// pass [Prorate] or [NoProrate]. With proration, they pay for the new plan and
// get credit for the time left on the old one. Without it, a plan with the same
// billing period costs nothing more until the next renewal, and one with another
// period is charged in full, without credit.
//
// Like [CancelSubscription], it doesn't check whose subscription it is.
func SwapSubscription(ctx context.Context, s *Subscription, plan string, options ...UpdateOption) error {
	item := &chargebee.SubscriptionUpdateForItemsSubscriptionItem{ItemPriceId: plan}
	// Chargebee's default is 1, and it refuses any quantity for a flat-fee plan.
	if s.Quantity > 1 {
		item.Quantity = new(s.Quantity)
	}
	request := &chargebee.SubscriptionUpdateForItemsRequest{
		SubscriptionItems: []*chargebee.SubscriptionUpdateForItemsSubscriptionItem{item},
		ReplaceItemsList:  new(true),
	}
	// Without this, changing the plan ends the trial and charges the customer.
	if s.TrialEndsAt != nil && s.TrialEndsAt.After(time.Now()) {
		request.TrialEnd = new(s.TrialEndsAt.Unix())
	}
	for _, option := range options {
		option(request)
	}

	return updateSubscription(ctx, s, request, "plan")
}

// updateSubscription sends a change of the subscription's plan, quantity, or
// trial, and stores Chargebee's answer.
func updateSubscription(ctx context.Context, s *Subscription, request *chargebee.SubscriptionUpdateForItemsRequest, what string) error {
	request.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.UpdateForItems(s.ChargebeeID, request)
	if err != nil {
		return fmt.Errorf("cashier: changing the Chargebee subscription's %s: %w", what, err)
	}
	if response.Subscription == nil {
		return errors.New("cashier: Chargebee's response has no subscription")
	}

	return model.Update(ctx, s, subscriptionValues(response.Subscription))
}
