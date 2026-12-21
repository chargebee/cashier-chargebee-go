package cashier

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"slices"
	"time"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// Subscription is a model's subscription in Chargebee, as the application last
// heard of it from a webhook.
type Subscription struct {
	ID     int64 `json:"id"`
	UserID int64 `json:"user_id"`
	// ChargebeeID is the subscription's ID in Chargebee.
	ChargebeeID     string                       `json:"chargebee_id"`
	ChargebeeStatus chargebee.SubscriptionStatus `json:"chargebee_status"`
	// ChargebeePrice is the plan's item price ID. [Subscription.Items] has
	// its addons and charges too.
	ChargebeePrice string     `json:"chargebee_price"`
	Quantity       int32      `json:"quantity"`
	TrialEndsAt    *time.Time `json:"trial_ends_at"`
	// EndsAt is when the subscription was cancelled, or will be if that's
	// scheduled.
	EndsAt    *time.Time `json:"ends_at"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// TableName keeps the table's name the same if the type is renamed.
func (Subscription) TableName() string { return "subscriptions" }

// Subscriptions returns the model's subscriptions, newest first, from the
// application's database.
func Subscriptions[T any, PT interface {
	*T
	Model
}](ctx context.Context, m PT) ([]Subscription, error) {
	return model.Query[Subscription]().
		WhereEq("user_id", model.Keys([]T{*m})[0]).
		OrderByDesc("id").
		Get(ctx)
}

// ErrSubscriptionNotFound is returned by [FindSubscription] for a subscription
// that doesn't exist or isn't the model's. It wraps the framework's not-found
// error, so web.Fail answers it with a 404.
var ErrSubscriptionNotFound = errors.New("cashier: the subscription doesn't exist or isn't the model's")

// FindSubscription returns the model's subscription with the given ID, from the
// application's database. Use it to find the subscription that a request names,
// such as in its URL, before changing it: it returns [ErrSubscriptionNotFound]
// if the subscription is someone else's.
//
//	subscription, err := cashier.FindSubscription(r, user, id)
//	if err != nil {
//		return web.Fail(err) // A 404 if it isn't theirs.
//	}
//	err = subscription.Cancel(r)
func FindSubscription[T any, PT interface {
	*T
	Model
}](ctx context.Context, m PT, id int64) (*Subscription, error) {
	found, err := model.Query[Subscription]().
		WhereEq("user_id", model.Keys([]T{*m})[0]).
		WhereEq("id", id).
		First(ctx)
	if _, ok := errors.AsType[*db.NotFoundError](err); ok {
		return nil, fmt.Errorf("%w: %w", ErrSubscriptionNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("cashier: finding the subscription: %w", err)
	}

	return &found, nil
}

// Valid reports whether the subscription entitles its user to the plan: it's
// active, in a trial, or cancelled with time left in its term. One that's
// paused, or hasn't started, isn't valid.
func (s Subscription) Valid() bool {
	switch s.ChargebeeStatus {
	case chargebee.SubscriptionStatusActive, chargebee.SubscriptionStatusInTrial, chargebee.SubscriptionStatusNonRenewing:
		return s.EndsAt == nil || s.EndsAt.After(time.Now())
	default:
		return false
	}
}

// OnTrial reports whether the subscription is [Subscription.Valid] and in its
// trial, even if it's set to cancel.
func (s Subscription) OnTrial() bool {
	return s.Valid() && s.TrialEndsAt != nil && s.TrialEndsAt.After(time.Now())
}

// HasExpiredTrial reports whether the subscription had a trial that's over.
func (s Subscription) HasExpiredTrial() bool {
	return s.TrialEndsAt != nil && !s.TrialEndsAt.After(time.Now())
}

// Recurring reports whether the subscription is [Subscription.Valid], past any
// trial, and will renew.
func (s Subscription) Recurring() bool {
	return s.Valid() && !s.OnTrial() && !s.Cancelled()
}

// Cancelled reports whether the subscription was cancelled, including one that
// hasn't ended yet. See [Subscription.OnGracePeriod] and [Subscription.Ended].
func (s Subscription) Cancelled() bool {
	return s.EndsAt != nil || s.ChargebeeStatus == chargebee.SubscriptionStatusCancelled
}

// OnGracePeriod reports whether the subscription is cancelled but still
// [Subscription.Valid], until EndsAt. [Subscription.RemoveScheduledCancellation] keeps it.
func (s Subscription) OnGracePeriod() bool {
	return s.Valid() && s.Cancelled()
}

// Ended reports whether the subscription is cancelled and over.
func (s Subscription) Ended() bool {
	return s.ChargebeeStatus == chargebee.SubscriptionStatusCancelled || s.EndsAt != nil && !s.EndsAt.After(time.Now())
}

// Paused reports whether the subscription is paused. It isn't
// [Subscription.Valid].
func (s Subscription) Paused() bool {
	return s.ChargebeeStatus == chargebee.SubscriptionStatusPaused
}

// Subscribed reports whether the model has a [Subscription.Valid] subscription,
// from the application's database.
func Subscribed[T any, PT interface {
	*T
	Model
}](ctx context.Context, m PT) (bool, error) {
	subscriptions, err := Subscriptions(ctx, m)

	return slices.ContainsFunc(subscriptions, Subscription.Valid), err
}

// SubscribedToPrice reports whether the model has a [Subscription.Valid]
// subscription to a plan with one of the item price IDs, from the application's
// database. A plan often has several, such as monthly and yearly. Addons and
// charges don't count: check them with [Subscription.HasPrice].
func SubscribedToPrice[T any, PT interface {
	*T
	Model
}](ctx context.Context, m PT, itemPriceIDs ...string) (bool, error) {
	subscriptions, err := Subscriptions(ctx, m)

	return slices.ContainsFunc(subscriptions, func(s Subscription) bool {
		return s.Valid() && slices.Contains(itemPriceIDs, s.ChargebeePrice)
	}), err
}

// checkKey returns an error if the model's ID doesn't fit in the subscriptions
// table's user_id column.
func checkKey[T any]() error {
	field, err := model.KeyField(reflect.TypeFor[T]())
	if err != nil {
		return err
	}
	if field.Type.Kind() != reflect.Int64 {
		return fmt.Errorf("cashier: %s has an ID of type %s, but the subscriptions table needs an int64", reflect.TypeFor[T](), field.Type)
	}

	return nil
}

// saveSubscription stores a subscription of one of the application's models.
// It retrieves the subscription as it is now, because events may arrive late,
// out of order, or more than once.
func saveSubscription[T any](ctx context.Context, id string) error {
	request := &chargebee.SubscriptionRetrieveRequest{Id: id}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Subscription.Retrieve(request)
	if isNotFound(err) {
		return cancelDeletedSubscription(ctx, id)
	}
	if err != nil {
		return fmt.Errorf("cashier: retrieving the Chargebee subscription: %w", err)
	}
	subscription := response.Subscription
	if subscription == nil || subscription.CustomerId == "" {
		return errors.New("cashier: Chargebee's response has no subscription")
	}

	owner, err := model.Query[T]().WhereEq("chargebee_id", subscription.CustomerId).First(ctx)
	if db.IsNotFound(err) {
		slog.InfoContext(ctx, "Ignored a Chargebee subscription: its customer isn't in this application.", "subscription", id, "customer", subscription.CustomerId)
		return nil
	}
	if err != nil {
		return err
	}

	values := subscriptionValues(subscription)
	values["user_id"] = model.Keys([]T{owner})[0]
	err = db.Transaction(ctx, func(ctx context.Context) error {
		saved, _, err := model.UpdateOrCreate[Subscription](ctx, db.Values{"chargebee_id": id}, values)
		if err != nil {
			return err
		}

		return saveItems(ctx, saved.ID, subscription.SubscriptionItems)
	})
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "Saved a Chargebee subscription.", "subscription", id, "status", subscription.Status)

	return nil
}

// subscriptionValues are the columns that come from Chargebee's subscription.
func subscriptionValues(subscription *chargebee.Subscription) db.Values {
	values := db.Values{
		"chargebee_status": subscription.Status,
		"chargebee_price":  "",
		"quantity":         0,
		"trial_ends_at":    timeOrNil(subscription.TrialEnd),
		"ends_at":          timeOrNil(subscription.CancelledAt),
	}
	for _, item := range subscription.SubscriptionItems {
		if item.ItemType == chargebee.ItemTypePlan {
			values["chargebee_price"], values["quantity"] = item.ItemPriceId, item.Quantity
		}
	}

	return values
}

// cancelDeletedSubscription marks a subscription that was deleted in Chargebee
// as cancelled. It doesn't retrieve it, because Chargebee may still return a
// subscription for a few seconds after deleting it.
func cancelDeletedSubscription(ctx context.Context, id string) error {
	return markCancelled(ctx, model.Query[Subscription]().WhereEq("chargebee_id", id))
}

// markCancelled ends the subscriptions that aren't cancelled yet. It keeps their
// rows as a record.
func markCancelled(ctx context.Context, subscriptions *model.Builder[Subscription]) error {
	_, err := subscriptions.
		WhereNe("chargebee_status", chargebee.SubscriptionStatusCancelled).
		Update(ctx, db.Values{
			"chargebee_status": chargebee.SubscriptionStatusCancelled,
			"ends_at":          time.Now().UTC(),
		})

	return err
}

// timeOrNil converts Chargebee's timestamps, which are 0 when they're not set.
func timeOrNil(seconds int64) *time.Time {
	if seconds == 0 {
		return nil
	}

	return new(time.Unix(seconds, 0).UTC())
}
