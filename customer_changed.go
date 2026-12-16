package cashier

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/chargebee/chargebee-go/v4"
	"go.laravel.com/db"
	"go.laravel.com/model"
)

// CustomerReceiver is implemented by a pointer to a billable model that takes
// changes made to its customer in Chargebee. Models without it ignore them.
type CustomerReceiver interface {
	// FromChargebeeCustomer returns the columns to update from the customer.
	// It's called for each customer_changed webhook, so leave out details that
	// the application doesn't let Chargebee change.
	FromChargebeeCustomer(customer *chargebee.Customer) db.Values
}

// updateFromCustomer updates the models of a customer that changed in
// Chargebee. Events may arrive late or out of order, so it retrieves the
// customer as it is now, rather than trust the event's copy.
func updateFromCustomer[T any](ctx context.Context, id string) error {
	if _, ok := any(new(T)).(CustomerReceiver); !ok {
		return nil
	}
	models, err := model.Query[T]().WhereEq("chargebee_id", id).Get(ctx)
	if err != nil || len(models) == 0 {
		return err
	}

	request := &chargebee.CustomerRetrieveRequest{Id: id}
	request.SetContext(ctx)
	response, err := From(ctx).Client().Customer.Retrieve(request)
	if apiErr, ok := errors.AsType[*chargebee.Error](err); ok && apiErr.APIErrorCode == "resource_not_found" {
		return nil // It was deleted since, which has its own event.
	}
	if err != nil {
		return fmt.Errorf("cashier: retrieving the Chargebee customer: %w", err)
	}
	if response.Customer == nil {
		return errors.New("cashier: Chargebee's response has no customer")
	}

	for i := range models {
		values := any(&models[i]).(CustomerReceiver).FromChargebeeCustomer(response.Customer)
		if len(values) == 0 {
			continue
		}
		err := model.Update(ctx, &models[i], values)
		if db.IsUniqueViolation(err) {
			// Sending the event again can't fix this.
			slog.WarnContext(ctx, "Couldn't apply a customer's change in Chargebee: another model has the same unique value, such as the email.", "customer", id)
			continue
		}
		if err != nil && !db.IsNotFound(err) {
			return err
		}
	}
	slog.InfoContext(ctx, "Handled a customer changed in Chargebee.", "customer", id)

	return nil
}
