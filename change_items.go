package cashier

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chargebee/chargebee-go/v4"
)

// ErrDuplicatePrice is returned by [Subscription.AddPrice] for an item price
// that the subscription already has. Change its quantity with
// [Subscription.UpdateItemQuantity] instead.
var ErrDuplicatePrice = errors.New("cashier: the subscription already has the item price")

// AddPrice adds an addon to the subscription now, given its item price ID, with
// the quantity. The subscription and its rows are updated, without waiting for
// the webhook.
//
// The plan, other addons, a trial, and a scheduled cancellation stay as they
// are. The site's proration setting decides whether the customer pays for the
// rest of the term now. Pass [Prorate] or [NoProrate] to decide that yourself.
//
// Chargebee refuses an addon that doesn't suit the plan, such as one from
// another product family. AddPrice returns [ErrDuplicatePrice] if the
// subscription already has the addon, and an error for a plan, which
// [Subscription.Swap] changes, or a charge. An addon with a flat fee takes only
// a quantity of 1.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) AddPrice(ctx context.Context, itemPriceID string, quantity int32, options ...UpdateOption) error {
	if quantity < 1 {
		return errors.New("cashier: an addon's quantity must be at least 1")
	}
	has, err := s.HasPrice(ctx, itemPriceID)
	if err != nil {
		return err
	}
	if has {
		return fmt.Errorf("%w: %s", ErrDuplicatePrice, itemPriceID)
	}
	price, err := retrieveItemPrice(ctx, itemPriceID)
	if err != nil {
		return err
	}
	switch price.ItemType {
	case chargebee.ItemTypePlan:
		return fmt.Errorf("cashier: %s is a plan: change the plan with Swap", itemPriceID)
	case chargebee.ItemTypeCharge:
		return fmt.Errorf("cashier: %s is a charge: AddPrice adds addons", itemPriceID)
	}

	item := &chargebee.SubscriptionUpdateForItemsSubscriptionItem{ItemPriceId: itemPriceID}
	// Chargebee refuses a quantity for a flat fee.
	if price.PricingModel == chargebee.PricingModelFlatFee {
		if quantity != 1 {
			return fmt.Errorf("cashier: %s has a flat fee, so its quantity can only be 1", itemPriceID)
		}
	} else {
		item.Quantity = new(quantity)
	}
	request := &chargebee.SubscriptionUpdateForItemsRequest{
		SubscriptionItems: []*chargebee.SubscriptionUpdateForItemsSubscriptionItem{item},
	}
	keepTrial(s, request)
	for _, option := range options {
		option(request)
	}

	return updateSubscription(ctx, s, request, "addons")
}

// UpdateItemQuantity changes the quantity of one of the subscription's items
// now, given its item price ID. For the plan, it's [Subscription.UpdateQuantity].
// The subscription and its rows are updated, without waiting for the webhook.
//
// The other items, a trial, and a scheduled cancellation stay as they are. The
// site's proration setting decides whether the customer pays for the rest of
// the term now. Pass [Prorate] or [NoProrate] to decide that yourself.
//
// It returns [ErrSubscriptionItemNotFound] if the subscription doesn't have the
// item, and an error for a quantity below 1, which [Subscription.RemovePrice]
// is for, or for a charge. Chargebee refuses any quantity for an item with a
// flat fee.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) UpdateItemQuantity(ctx context.Context, itemPriceID string, quantity int32, options ...UpdateOption) error {
	if quantity < 1 {
		return errors.New("cashier: an item's quantity must be at least 1: remove it with RemovePrice")
	}
	if itemPriceID == s.ChargebeePrice {
		return s.UpdateQuantity(ctx, quantity, options...)
	}
	item, err := s.FindItem(ctx, itemPriceID)
	if err != nil {
		return err
	}
	if item.ItemType == chargebee.ItemTypeCharge {
		return fmt.Errorf("cashier: %s is a charge, whose quantity can't change", itemPriceID)
	}

	request := &chargebee.SubscriptionUpdateForItemsRequest{
		SubscriptionItems: []*chargebee.SubscriptionUpdateForItemsSubscriptionItem{
			{ItemPriceId: itemPriceID, Quantity: new(quantity)},
		},
	}
	keepTrial(s, request)
	for _, option := range options {
		option(request)
	}

	return updateSubscription(ctx, s, request, "quantity")
}

// RemovePrice removes an addon or a charge from the subscription now, given its
// item price ID. The subscription and its rows are updated, without waiting for
// the webhook.
//
// Chargebee can only remove an item by replacing all of them, so RemovePrice
// retrieves the subscription and sends back every other item as it is: its
// quantity, and a charge's event, so a charge isn't billed again. Custom
// prices, a trial, and a scheduled cancellation stay. The site's proration
// setting decides whether the customer gets credit for the rest of the term.
// Pass [Prorate] or [NoProrate] to decide that yourself.
//
// It returns [ErrSubscriptionItemNotFound] if the subscription doesn't have the
// item in Chargebee, and an error for the plan, which can only be cancelled. It
// also refuses, without changing anything, when another item is billed for a
// limited number of terms, or is a charge without an event: sending those back
// could bill them again. Remove the item in Chargebee then.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) RemovePrice(ctx context.Context, itemPriceID string, options ...UpdateOption) error {
	if itemPriceID == s.ChargebeePrice {
		return fmt.Errorf("cashier: %s is the subscription's plan, which can't be removed: cancel the subscription instead", itemPriceID)
	}
	retrieve := &chargebee.SubscriptionRetrieveRequest{Id: s.ChargebeeID}
	retrieve.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.Retrieve(retrieve)
	if err != nil {
		return fmt.Errorf("cashier: retrieving the Chargebee subscription: %w", err)
	}
	if response.Subscription == nil {
		return errors.New("cashier: Chargebee's response has no subscription")
	}

	kept, found, err := itemsWithout(response.Subscription.SubscriptionItems, itemPriceID)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("%w: %s", ErrSubscriptionItemNotFound, itemPriceID)
	}
	request := &chargebee.SubscriptionUpdateForItemsRequest{SubscriptionItems: kept, ReplaceItemsList: new(true)}
	keepTrial(s, request)
	for _, option := range options {
		option(request)
	}

	return updateSubscription(ctx, s, request, "addons")
}

// itemsWithout returns the items to send back to Chargebee, to keep every item
// but the one with the item price ID as it is, and whether that one was there.
func itemsWithout(items []*chargebee.SubscriptionSubscriptionItem, itemPriceID string) ([]*chargebee.SubscriptionUpdateForItemsSubscriptionItem, bool, error) {
	kept := []*chargebee.SubscriptionUpdateForItemsSubscriptionItem{}
	found := false
	for _, item := range items {
		if item.ItemPriceId == itemPriceID {
			found = true
			continue
		}
		if item.BillingCycles > 0 {
			return nil, false, fmt.Errorf("cashier: %s is billed for %d terms, which sending it back to Chargebee could restart: remove %s in Chargebee", item.ItemPriceId, item.BillingCycles, itemPriceID)
		}
		send := &chargebee.SubscriptionUpdateForItemsSubscriptionItem{ItemPriceId: item.ItemPriceId}
		switch {
		case item.ItemType == chargebee.ItemTypeCharge:
			// Without its event, Chargebee bills a charge again straight away.
			if item.ChargeOnEvent == "" {
				return nil, false, fmt.Errorf("cashier: the charge %s has no event, so sending it back to Chargebee would bill it again: remove %s in Chargebee", item.ItemPriceId, itemPriceID)
			}
			send.ChargeOnOption = chargebee.ChargeOnOptionOnEvent
			send.ChargeOnEvent = item.ChargeOnEvent
			send.ChargeOnce = new(item.ChargeOnce)
		case item.QuantityInDecimal != "":
			send.QuantityInDecimal = item.QuantityInDecimal
		case item.Quantity > 1:
			// Without one, the quantity is 1. A flat fee refuses any.
			send.Quantity = new(item.Quantity)
		}
		if item.TrialEnd > time.Now().Unix() {
			send.TrialEnd = new(item.TrialEnd)
		}
		kept = append(kept, send)
	}

	return kept, found, nil
}

// keepTrial stops a change from ending the subscription's trial.
func keepTrial(s *Subscription, request *chargebee.SubscriptionUpdateForItemsRequest) {
	if s.TrialEndsAt != nil && s.TrialEndsAt.After(time.Now()) {
		request.TrialEnd = new(s.TrialEndsAt.Unix())
	}
}
