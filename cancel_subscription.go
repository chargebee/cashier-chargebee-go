package cashier

import (
	"context"
	"errors"
	"fmt"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// CancelSubscription cancels the subscription in Chargebee at the end of its
// term, or of its trial. Until then it stays [Subscription.Valid], and EndsAt is
// when it ends. Both s and its row are updated, without waiting for the webhook.
// [RemoveScheduledCancellation] undoes it.
//
// It doesn't check whose subscription it is. Find s among the current user's
// with [Subscriptions].
func CancelSubscription(ctx context.Context, s *Subscription) error {
	request := &chargebee.SubscriptionCancelForItemsRequest{EndOfTerm: new(true)}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.CancelForItems(s.ChargebeeID, request)
	if err != nil {
		return fmt.Errorf("cashier: cancelling the Chargebee subscription: %w", err)
	}

	return saveEnd(ctx, s, response.Subscription)
}

// RemoveScheduledCancellation keeps a subscription that's set to cancel, so it
// renews as before. Both s and its row are updated, without waiting for the
// webhook. Chargebee refuses once the subscription has ended.
//
// Like [CancelSubscription], it doesn't check whose subscription it is.
func RemoveScheduledCancellation(ctx context.Context, s *Subscription) error {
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
