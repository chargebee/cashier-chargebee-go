package cashier

import (
	"context"
	"errors"
	"fmt"
	"reflect"

	"github.com/chargebee/chargebee-go/v4"
)

// ErrCustomerNotFound is returned when a model has no Chargebee customer, or
// its customer no longer exists in Chargebee.
var ErrCustomerNotFound = errors.New("cashier: the model has no Chargebee customer")

// CustomFielder is implemented by a pointer to a billable model whose customer
// has custom fields in Chargebee.
type CustomFielder interface {
	// ChargebeeCustomFields returns the customer's custom fields by their API
	// name, such as cf_tier. They're sent when the customer is created, and by
	// [SyncCustomer]. An empty value clears the field.
	//
	// Create the fields in Chargebee first. It ignores those it doesn't know,
	// without an error.
	ChargebeeCustomFields() map[string]string
}

// SyncCustomer updates a model's customer in Chargebee with the details from its
// ChargebeeCustomer method, and from [CustomFielder] if the model implements it.
// Call it after those change. It returns [ErrCustomerNotFound] if the model has
// no customer.
//
// It sends the fields that are also in [chargebee.CustomerUpdateRequest], except
// TaxProvidersFields. Billing details, such as the address and VAT number,
// aren't among them. Empty fields keep their value in Chargebee, except that a
// model with only a first or a last name clears the other one.
func SyncCustomer(ctx context.Context, m Model) (*chargebee.Customer, error) {
	if !m.billable().HasChargebeeID() {
		return nil, ErrCustomerNotFound
	}

	details := m.ChargebeeCustomer()
	request := &chargebee.CustomerUpdateRequest{}
	copySharedFields(request, details)
	addCustomFields(request, m)
	// The SDK leaves empty fields out, which would keep the old last name of
	// someone who removed it.
	if details.FirstName != "" && details.LastName == "" {
		request.AddParam("last_name", "")
	}
	if details.LastName != "" && details.FirstName == "" {
		request.AddParam("first_name", "")
	}
	request.SetContext(ctx)

	response, err := From(ctx).Client().Customer.Update(*m.billable().ChargebeeID, request)
	if isNotFound(err) {
		return nil, fmt.Errorf("%w: %w", ErrCustomerNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("cashier: updating the Chargebee customer: %w", err)
	}

	return response.Customer, nil
}

// copySharedFields copies the exported fields that both structs have, with the
// same type. The SDK has a separate struct for each request.
func copySharedFields(to *chargebee.CustomerUpdateRequest, from *chargebee.CustomerCreateRequest) {
	target, source := reflect.ValueOf(to).Elem(), reflect.ValueOf(from).Elem()
	for i := range target.NumField() {
		field := target.Type().Field(i)
		if !field.IsExported() {
			continue
		}
		if value := source.FieldByName(field.Name); value.IsValid() && value.Type() == field.Type {
			target.Field(i).Set(value)
		}
	}
}

// addCustomFields adds the model's custom fields to a request, if it has any.
func addCustomFields(request interface{ AddParam(key, value string) }, m Model) {
	if model, ok := m.(CustomFielder); ok {
		for name, value := range model.ChargebeeCustomFields() {
			request.AddParam(name, value)
		}
	}
}
