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
	if response.Subscription == nil {
		return errors.New("cashier: Chargebee's response has no subscription")
	}

	return model.Update(ctx, s, db.Values{
		"chargebee_status": response.Subscription.Status,
		"ends_at":          timeOrNil(response.Subscription.CancelledAt),
	})
}
