package cashier

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chargebee/chargebee-go/v4"
)

// InvoicePreview is an invoice that Chargebee hasn't created yet. AmountDue is
// what the customer will pay, after any discounts and credits.
type InvoicePreview struct {
	// Date is when Chargebee will create it.
	Date time.Time
	*chargebee.InvoiceEstimate
}

// UpcomingInvoice returns Chargebee's estimate of the subscription's next
// invoice, which is for its renewal, or its first term if it's in a trial. It
// returns nil if there won't be one, because the subscription is paused, has
// ended, or is set to cancel before then.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) UpcomingInvoice(ctx context.Context) (*InvoicePreview, error) {
	if s.Ended() || s.Paused() {
		return nil, nil
	}

	request := &chargebee.EstimateRenewalEstimateRequest{}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Estimate.RenewalEstimate(s.ChargebeeID, request)
	if err != nil {
		return nil, fmt.Errorf("cashier: estimating the Chargebee subscription's next invoice: %w", err)
	}
	estimate := response.Estimate
	if estimate == nil {
		return nil, errors.New("cashier: Chargebee's response has no estimate")
	}
	// Chargebee leaves the invoice out if the subscription won't renew.
	if estimate.InvoiceEstimate == nil || estimate.SubscriptionEstimate == nil {
		return nil, nil
	}

	return &InvoicePreview{
		Date:            time.Unix(estimate.SubscriptionEstimate.NextBillingAt, 0).UTC(),
		InvoiceEstimate: estimate.InvoiceEstimate,
	}, nil
}
