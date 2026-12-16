package cashier

import (
	"context"
	"errors"
	"fmt"

	"github.com/chargebee/chargebee-go/v4"
)

// ErrCustomerNotFound is returned when a model has no Chargebee customer, or
// its customer no longer exists in Chargebee.
var ErrCustomerNotFound = errors.New("cashier: the model has no Chargebee customer")

// SyncCustomer updates a model's customer in Chargebee with the name, email,
// phone, company, locale, and metadata from its ChargebeeCustomer method. Call
// it after those change. It returns [ErrCustomerNotFound] if the model has no
// customer.
//
// Empty fields keep their value in Chargebee, except that a model with only a
// first or a last name clears the other one.
func SyncCustomer(ctx context.Context, m Model) (*chargebee.Customer, error) {
	if !m.billable().HasChargebeeID() {
		return nil, ErrCustomerNotFound
	}

	details := m.ChargebeeCustomer()
	request := &chargebee.CustomerUpdateRequest{
		FirstName: details.FirstName,
		LastName:  details.LastName,
		Email:     details.Email,
		Phone:     details.Phone,
		Company:   details.Company,
		Locale:    details.Locale,
		MetaData:  details.MetaData,
	}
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
	if apiErr, ok := errors.AsType[*chargebee.Error](err); ok && apiErr.APIErrorCode == "resource_not_found" {
		return nil, fmt.Errorf("%w: %w", ErrCustomerNotFound, err)
	}
	if err != nil {
		return nil, fmt.Errorf("cashier: updating the Chargebee customer: %w", err)
	}

	return response.Customer, nil
}
