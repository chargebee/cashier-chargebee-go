package cashier

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Cancel cancels the subscription in Chargebee at the end of its term, or of
// its trial. Until then it stays [Subscription.Valid], and EndsAt is when it
// ends. The subscription and its row are updated, without waiting for the
// webhook. [Subscription.RemoveScheduledCancellation] undoes it. To end it at
// another time, use [Subscription.CancelAt] or [Subscription.CancelNow].
//
// It doesn't check whose subscription it is. Find it among the current user's
// with [Subscriptions].
func (s *Subscription) Cancel(ctx context.Context) error {
	request := &chargebee.SubscriptionCancelForItemsRequest{EndOfTerm: new(true)}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.CancelForItems(s.ChargebeeID, request)
	if err != nil {
		return fmt.Errorf("cashier: cancelling the Chargebee subscription: %w", err)
	}

	return saveEnd(ctx, s, response.Subscription)
}

// CancelAt cancels the subscription in Chargebee at a time in the future. Until
// then it stays [Subscription.Valid], and renews if its term ends first. The
// subscription and its row are updated, without waiting for the webhook.
// [Subscription.RemoveScheduledCancellation] undoes it.
//
// If it ends partway through a term or a trial, the customer gets no credit for
// the rest.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) CancelAt(ctx context.Context, at time.Time) error {
	request := &chargebee.SubscriptionCancelForItemsRequest{
		CancelOption:                      chargebee.CancelOptionSpecificDate,
		CancelAt:                          new(at.Unix()),
		CreditOptionForCurrentTermCharges: chargebee.CreditOptionForCurrentTermChargesNone,
	}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.CancelForItems(s.ChargebeeID, request)
	if err != nil {
		return fmt.Errorf("cashier: scheduling the Chargebee subscription's cancellation: %w", err)
	}

	return saveEnd(ctx, s, response.Subscription)
}

// CancelNowOption changes what [Subscription.CancelNow] charges or credits.
type CancelNowOption func(*chargebee.SubscriptionCancelForItemsRequest)

// CreditUnusedTime gives the customer credit for the rest of the term. It
// lowers what they owe on an unpaid invoice. If they've paid, it becomes
// refundable credit in Chargebee, which isn't money back on their card.
func CreditUnusedTime(request *chargebee.SubscriptionCancelForItemsRequest) {
	request.CreditOptionForCurrentTermCharges = chargebee.CreditOptionForCurrentTermChargesProrate
}

// InvoiceUnbilledCharges invoices the charges that Chargebee hasn't billed yet.
// Without it, the site's cancellation settings decide whether they're invoiced
// or deleted.
func InvoiceUnbilledCharges(request *chargebee.SubscriptionCancelForItemsRequest) {
	request.UnbilledChargesOption = chargebee.UnbilledChargesOptionInvoice
}

// CancelNow ends the subscription in Chargebee straight away, even if it's in a
// trial or already set to cancel. It can't be undone. The subscription and its
// row are updated, without waiting for the webhook. Chargebee refuses if the
// subscription has ended.
//
// The customer still owes any unpaid invoice, and gets no refund or credit for
// the rest of the term unless you pass [CreditUnusedTime]. To bill what's
// pending, pass [InvoiceUnbilledCharges]. They can be used together.
//
// It isn't for subscriptions with a contract term, which Chargebee cancels with
// other options.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) CancelNow(ctx context.Context, options ...CancelNowOption) error {
	request := &chargebee.SubscriptionCancelForItemsRequest{
		CancelOption:                      chargebee.CancelOptionImmediately,
		CreditOptionForCurrentTermCharges: chargebee.CreditOptionForCurrentTermChargesNone,
	}
	for _, option := range options {
		option(request)
	}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.CancelForItems(s.ChargebeeID, request)
	if err != nil {
		return fmt.Errorf("cashier: cancelling the Chargebee subscription now: %w", err)
	}

	return saveEnd(ctx, s, response.Subscription)
}

// RemoveScheduledCancellation keeps a subscription that's set to cancel, so it
// renews as before. The subscription and its row are updated, without waiting
// for the webhook. Chargebee refuses once the subscription has ended.
//
// Like [Subscription.Cancel], it doesn't check whose subscription it is.
func (s *Subscription) RemoveScheduledCancellation(ctx context.Context) error {
	request := &chargebee.SubscriptionRemoveScheduledCancellationRequest{}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.RemoveScheduledCancellation(s.ChargebeeID, request)
	if err != nil {
		return fmt.Errorf("cashier: removing the Chargebee subscription's scheduled cancellation: %w", err)
	}

	return saveEnd(ctx, s, response.Subscription)
}

// saveEnd stores the status and end that Chargebee answered with.
func saveEnd(ctx context.Context, s *Subscription, answer *chargebee.Subscription) error {
	if answer == nil {
		return errors.New("cashier: Chargebee's response has no subscription")
	}

	return model.Update(ctx, s, db.Values{
		"chargebee_status": answer.Status,
		"ends_at":          timeOrNil(answer.CancelledAt),
	})
}
