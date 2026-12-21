package cashier

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/chargebee/chargebee-go/v4"
)

// ErrInvalidCoupon is returned when Chargebee refuses a checkout's coupon,
// because it doesn't exist, has expired or been used up, or isn't for that plan.
var ErrInvalidCoupon = errors.New("cashier: the coupon can't be used")

// CheckoutURL returns a link to Chargebee's hosted checkout, where the model's
// customer pays for a new subscription. itemPriceIDs are a plan's item price,
// followed by those of any addons and charges to sell with it, one of each.
// For other quantities, use [Checkout].
// Chargebee sends the customer to returnURL when they finish or cancel. It
// returns [ErrCustomerNotFound] if the model has no customer.
//
// Each checkout starts another subscription, even if the customer has one.
// [Subscriptions] returns it once Chargebee's webhook arrives, often a few
// seconds after the visit to returnURL, which anyone can make.
//
// For a free trial, a coupon, or quantities, use [Checkout].
func CheckoutURL(ctx context.Context, m Model, returnURL string, itemPriceIDs ...string) (string, error) {
	return Checkout{ItemPriceIDs: itemPriceIDs, ReturnURL: returnURL}.URL(ctx, m)
}

// Checkout describes a visit to Chargebee's hosted checkout. [CheckoutURL] is
// shorter when you don't need a trial, a coupon, or quantities.
type Checkout struct {
	// ItemPriceIDs are a plan's item price, followed by those of any addons and
	// charges to sell with it.
	ItemPriceIDs []string
	// Quantities are the quantities of some of ItemPriceIDs, by item price ID,
	// such as a plan's seats or an addon's extra storage. The others have 1.
	// Each must be at least 1. Chargebee refuses more than 1 of an item price
	// with a flat fee.
	Quantities map[string]int32
	// ReturnURL is where Chargebee sends the customer when they finish or
	// cancel.
	ReturnURL string
	// TrialEnd is when the subscription's free trial ends and the customer is
	// first charged, such as time.Now().AddDate(0, 0, 14). If it's zero, the
	// trial is the one set for the plan in Chargebee, if any.
	TrialEnd time.Time
	// CouponIDs are the Chargebee coupons to apply. Chargebee refuses two of the
	// same type.
	CouponIDs []string
}

// URL returns a link to the checkout for the model's customer, as [CheckoutURL]
// does. It returns [ErrInvalidCoupon] if one of CouponIDs can't be used.
func (c Checkout) URL(ctx context.Context, m Model) (string, error) {
	if !m.billable().HasChargebeeID() {
		return "", ErrCustomerNotFound
	}
	if len(c.ItemPriceIDs) == 0 {
		return "", errors.New("cashier: a checkout needs a plan's item price ID")
	}
	for id, quantity := range c.Quantities {
		if !slices.Contains(c.ItemPriceIDs, id) {
			return "", fmt.Errorf("cashier: the checkout has a quantity for %s, which isn't one of its item prices", id)
		}
		if quantity < 1 {
			return "", fmt.Errorf("cashier: the checkout's quantity of %s must be at least 1", id)
		}
	}

	request := &chargebee.HostedPageCheckoutNewForItemsRequest{
		Customer:    &chargebee.HostedPageCheckoutNewForItemsCustomer{Id: *m.billable().ChargebeeID},
		RedirectUrl: c.ReturnURL,
		CancelUrl:   c.ReturnURL,
		CouponIds:   c.CouponIDs,
	}
	if !c.TrialEnd.IsZero() {
		request.Subscription = &chargebee.HostedPageCheckoutNewForItemsSubscription{TrialEnd: new(c.TrialEnd.Unix())}
	}
	for _, id := range c.ItemPriceIDs {
		quantity, ok := c.Quantities[id]
		if !ok {
			quantity = 1
		}
		// A flat fee takes 1 or none, and any other price needs one.
		request.SubscriptionItems = append(request.SubscriptionItems, &chargebee.HostedPageCheckoutNewForItemsSubscriptionItem{
			ItemPriceId: id,
			Quantity:    new(quantity),
		})
	}
	request.SetContext(ctx)
	response, err := From(ctx).Client().HostedPage.CheckoutNewForItems(request)
	if isCouponRefused(err) {
		return "", fmt.Errorf("%w: %w", ErrInvalidCoupon, err)
	}
	if err != nil {
		return "", fmt.Errorf("cashier: creating the Chargebee checkout: %w", err)
	}
	if response.HostedPage == nil || response.HostedPage.Url == "" {
		return "", errors.New("cashier: Chargebee's response has no checkout link")
	}

	return response.HostedPage.Url, nil
}

// isCouponRefused reports whether Chargebee answered that a coupon is the
// problem. It names coupon_ids[0] for one that's unknown or expired, and
// subscription[coupon] for one that isn't for the plan.
func isCouponRefused(err error) bool {
	apiErr, ok := errors.AsType[*chargebee.Error](err)

	return ok && (strings.HasPrefix(apiErr.Param, "coupon_ids") || apiErr.Param == "subscription[coupon]")
}
