package domain

import (
	"fmt"
	"net/mail"
	"strings"
	"time"
)

// Customer is who an invoice is billed to.
type Customer struct {
	ID        string
	Name      string
	Email     string // optional
	CreatedAt time.Time
	Version   int
}

// NewCustomer trims and validates a customer. The email is optional but must parse when given.
func NewCustomer(id, name, email string, createdAt time.Time) (*Customer, error) {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 200 {
		return nil, fmt.Errorf("%w: must be 1 to 200 characters", ErrInvalidName)
	}
	email = strings.TrimSpace(email)
	if email != "" {
		a, err := mail.ParseAddress(email)
		if err != nil || a.Address != email {
			return nil, fmt.Errorf("%w: %q", ErrInvalidEmail, email)
		}
	}
	return &Customer{ID: id, Name: name, Email: email, CreatedAt: createdAt, Version: 1}, nil
}
