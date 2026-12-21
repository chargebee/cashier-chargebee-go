package cashier

import (
	"context"
	"errors"
	"fmt"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Swap moves the subscription to another plan now, given the plan's item price
// ID. The subscription and its row are updated, without waiting for the
// webhook.
//
// Only the plan changes. Addons stay, with their quantities, so they must
// suit the new plan: Chargebee refuses the swap if one doesn't, such as one
// from another product family. Remove it first with
// [Subscription.RemovePrice]. A monthly addon can stay on a yearly plan, and
// is then billed with it, for the whole year.
//
// Chargebee removes the subscription's charges, including one that waits for
// an event, such as a setup fee due when the trial ends: add it again in
// Chargebee if it should still be billed. A scheduled cancellation is undone,
// so the subscription renews.
//
// The rest of a trial is kept, and so is the quantity, unless the new plan has
// a flat fee. Chargebee refuses a plan from another product family.
//
// The site's proration setting decides what the customer pays now, unless you
// pass [Prorate] or [NoProrate]. With proration, they pay for the new plan and
// get credit for the time left on the old one. Without it, a plan with the same
// billing period costs nothing more until the next renewal, and one with
// another period is charged in full, without credit.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) Swap(ctx context.Context, plan string, options ...UpdateOption) error {
	item := &chargebee.SubscriptionUpdateForItemsSubscriptionItem{ItemPriceId: plan}
	// Chargebee refuses a quantity for a flat-fee plan, and needs one for any other.
	price, err := retrieveItemPrice(ctx, plan)
	if err != nil {
		return err
	}
	if price.PricingModel != chargebee.PricingModelFlatFee {
		item.Quantity = new(max(s.Quantity, 1))
	}
	// Without replace_items_list, Chargebee replaces only the plan, and keeps
	// the addons and charges.
	request := &chargebee.SubscriptionUpdateForItemsRequest{
		SubscriptionItems: []*chargebee.SubscriptionUpdateForItemsSubscriptionItem{item},
	}
	// Without this, changing the plan ends the trial and charges the customer.
	keepTrial(s, request)
	for _, option := range options {
		option(request)
	}

	return updateSubscription(ctx, s, request, "plan")
}

func retrieveItemPrice(ctx context.Context, id string) (*chargebee.ItemPrice, error) {
	request := &chargebee.ItemPriceRetrieveRequest{Id: id}
	request.SetContext(ctx)
	response, err := From(ctx).Client().ItemPrice.Retrieve(request)
	if err != nil {
		return nil, fmt.Errorf("cashier: retrieving the Chargebee item price %s: %w", id, err)
	}
	if response.ItemPrice == nil {
		return nil, errors.New("cashier: Chargebee's response has no item price")
	}

	return response.ItemPrice, nil
}

// updateSubscription sends a change of the subscription's items or trial, and
// stores Chargebee's answer.
func updateSubscription(ctx context.Context, s *Subscription, request *chargebee.SubscriptionUpdateForItemsRequest, what string) error {
	request.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.UpdateForItems(s.ChargebeeID, request)
	if err != nil {
		return fmt.Errorf("cashier: changing the Chargebee subscription's %s: %w", what, err)
	}
	if response.Subscription == nil {
		return errors.New("cashier: Chargebee's response has no subscription")
	}

	return db.Transaction(ctx, func(ctx context.Context) error {
		if err := model.Update(ctx, s, subscriptionValues(response.Subscription)); err != nil {
			return err
		}

		return saveItems(ctx, s.ID, response.Subscription.SubscriptionItems)
	})
}
