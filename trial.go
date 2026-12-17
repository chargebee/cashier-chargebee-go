package cashier

import (
	"context"
	"errors"
	"time"

	"github.com/chargebee/chargebee-go/v4"
)

// ExtendTrial moves the end of the subscription's trial, which can also make it
// shorter. The customer is first charged then. Both s and its row are updated,
// without waiting for the webhook.
//
// It returns an error if s isn't [Subscription.OnTrial], because Chargebee
// ignores a new end for a trial that's over, or if s is set to cancel. Call
// [RemoveScheduledCancellation] first for that.
//
// Like [CancelSubscription], it doesn't check whose subscription it is.
func ExtendTrial(ctx context.Context, s *Subscription, until time.Time) error {
	if !until.After(time.Now()) {
		return errors.New("cashier: a trial's new end must be in the future")
	}

	return changeTrialEnd(ctx, s, until.Unix())
}

// EndTrial ends the subscription's trial now, and starts its first paid term.
// Chargebee invoices the customer straight away. Both s and its row are
// updated, without waiting for the webhook.
//
// It returns an error for the same subscriptions as [ExtendTrial].
//
// Like [CancelSubscription], it doesn't check whose subscription it is.
func EndTrial(ctx context.Context, s *Subscription) error {
	return changeTrialEnd(ctx, s, 0)
}

func changeTrialEnd(ctx context.Context, s *Subscription, end int64) error {
	if !s.OnTrial() {
		return errors.New("cashier: the subscription isn't on a trial")
	}
	if s.Cancelled() {
		return errors.New("cashier: the subscription is set to cancel, so its trial can't change")
	}

	return updateSubscription(ctx, s, &chargebee.SubscriptionUpdateForItemsRequest{TrialEnd: new(end)}, "trial")
}
