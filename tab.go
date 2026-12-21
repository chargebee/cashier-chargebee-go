package cashier

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/chargebee/chargebee-go/v4"
)

// ErrNoPaymentMethod is returned when Chargebee refuses to invoice a customer
// whose automatic collection is on, because they have no card or other payment
// method to charge. No invoice is created. Send them to
// [BillingPortalURL] to add one.
var ErrNoPaymentMethod = errors.New("cashier: the customer has no payment method to charge")

// InvoicePrice invoices the model's customer now for quantity of a charge item
// price, such as a setup fee, outside any subscription, as [Tab] does. For
// several, custom amounts, a coupon, or protection against charging twice, use
// [Tab].
func InvoicePrice(ctx context.Context, m Model, itemPriceID string, quantity int32) (*chargebee.Invoice, error) {
	return Tab{ItemPriceIDs: []string{itemPriceID}, Quantities: map[string]int32{itemPriceID: quantity}}.Invoice(ctx, m)
}

// Tab describes one-off charges to invoice now, outside any subscription:
// charge item prices from Chargebee's catalog, and custom amounts.
type Tab struct {
	// ItemPriceIDs are charge item prices, such as a setup fee. Chargebee
	// refuses plans and addons, and item prices in different currencies.
	ItemPriceIDs []string
	// Quantities are the quantities of some of ItemPriceIDs, by item price ID.
	// The others have 1. Each must be at least 1. Chargebee refuses more than 1
	// of an item price with a flat fee.
	Quantities map[string]int32
	// Charges are custom amounts, which need CurrencyCode.
	Charges []Charge
	// CurrencyCode is the currency of Charges, such as "USD". Chargebee needs
	// it whenever there are Charges, even with ItemPriceIDs.
	CurrencyCode string
	// CouponIDs are the Chargebee coupons to apply.
	CouponIDs []string
	// IdempotencyKey makes Chargebee answer a repeated request with the invoice
	// that the first one created, rather than charging again. Use a key that's
	// the same each time the user asks for the same thing, such as an order's
	// ID. Without one, every call creates an invoice.
	IdempotencyKey string
}

// Charge is a custom amount on a [Tab]'s invoice.
type Charge struct {
	// Amount is in the currency's smallest unit, such as cents: 500 is $5.00.
	Amount int64
	// Description is the invoice line's text, such as "Gift wrapping".
	Description string
}

// Invoice creates the tab's invoice for the model's customer, and returns it.
//
// The invoice isn't always paid. Check its Status:
//
//   - chargebee.InvoiceStatusPaid: the customer's automatic collection is on,
//     and their payment method was charged.
//   - chargebee.InvoiceStatusPaymentDue: their automatic collection is off, or
//     the charge was declined. Chargebee returns no error for a declined
//     charge, and retries it as the site's dunning settings say. The customer
//     can pay at [PaymentURL].
//
// It returns [ErrCustomerNotFound] if the model has no customer,
// [ErrNoPaymentMethod] if their automatic collection is on but they have no
// payment method, and [ErrInvalidCoupon] if one of CouponIDs can't be used. In
// those cases, no invoice is created.
func (t Tab) Invoice(ctx context.Context, m Model) (*chargebee.Invoice, error) {
	if !m.billable().HasChargebeeID() {
		return nil, ErrCustomerNotFound
	}
	if err := t.validate(); err != nil {
		return nil, err
	}

	request := &chargebee.InvoiceCreateForChargeItemsAndChargesRequest{
		CustomerId:   *m.billable().ChargebeeID,
		CurrencyCode: t.CurrencyCode,
		CouponIds:    t.CouponIDs,
	}
	for _, id := range t.ItemPriceIDs {
		quantity, ok := t.Quantities[id]
		if !ok {
			quantity = 1
		}
		// A flat fee takes 1 or none, and any other price needs one.
		request.ItemPrices = append(request.ItemPrices, &chargebee.InvoiceCreateForChargeItemsAndChargesItemPrice{
			ItemPriceId: id,
			Quantity:    new(quantity),
		})
	}
	for _, charge := range t.Charges {
		request.Charges = append(request.Charges, &chargebee.InvoiceCreateForChargeItemsAndChargesCharge{
			Amount:      new(charge.Amount),
			Description: charge.Description,
		})
	}
	if t.IdempotencyKey != "" {
		request.SetIdempotencyKey(t.IdempotencyKey)
	}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Invoice.CreateForChargeItemsAndCharges(request)
	if apiErr, ok := errors.AsType[*chargebee.Error](err); ok && apiErr.APIErrorCode == "payment_method_not_present" {
		return nil, fmt.Errorf("%w: %w", ErrNoPaymentMethod, err)
	}
	if isCouponRefused(err) {
		return nil, fmt.Errorf("%w: %w", ErrInvalidCoupon, err)
	}
	if err != nil {
		return nil, fmt.Errorf("cashier: creating the Chargebee invoice: %w", err)
	}
	if response.Invoice == nil {
		return nil, errors.New("cashier: Chargebee's response has no invoice")
	}

	return response.Invoice, nil
}

// validate refuses what Chargebee would, before calling it.
func (t Tab) validate() error {
	if len(t.ItemPriceIDs) == 0 && len(t.Charges) == 0 {
		return errors.New("cashier: a tab needs an item price or a charge")
	}
	for id, quantity := range t.Quantities {
		if !slices.Contains(t.ItemPriceIDs, id) {
			return fmt.Errorf("cashier: the tab has a quantity for %s, which isn't one of its item prices", id)
		}
		if quantity < 1 {
			return fmt.Errorf("cashier: the tab's quantity of %s must be at least 1", id)
		}
	}
	for _, charge := range t.Charges {
		if charge.Amount < 1 {
			return fmt.Errorf("cashier: the charge %q needs an amount of at least 1", charge.Description)
		}
		if charge.Description == "" {
			return errors.New("cashier: a charge needs a description, which is its invoice line's text")
		}
	}
	if len(t.Charges) > 0 && t.CurrencyCode == "" {
		return errors.New("cashier: a tab with charges needs a CurrencyCode")
	}

	return nil
}
