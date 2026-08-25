package domain

import (
	"errors"
	"fmt"
)

var (
	ErrNotFound          = errors.New("not found")
	ErrConflict          = errors.New("conflict")
	ErrInvalidTransition = errors.New("invalid transition")
	ErrUnauthorized      = errors.New("unauthorized")
	ErrForbidden         = errors.New("forbidden")
	ErrValidation        = errors.New("validation failed")
	ErrExpired           = errors.New("expired")
	ErrRevoked           = errors.New("revoked")
	ErrVersionConflict   = errors.New("version conflict")
	ErrIdempotencyReuse  = errors.New("idempotency key reused with different request")
	ErrCapacityConflict  = errors.New("capacity conflict")
	ErrServiceClosed     = errors.New("service point closed")
	ErrPermanent         = errors.New("permanent failure")
)

type FieldError struct {
	Field   string
	Message string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("%s: %s", e.Field, e.Message)
}

func (e *FieldError) Unwrap() error {
	return ErrValidation
}

type StateError struct {
	Entity string
	From   string
	To     string
}

func (e *StateError) Error() string {
	return fmt.Sprintf("%s cannot transition from %s to %s", e.Entity, e.From, e.To)
}

func (e *StateError) Unwrap() error {
	return ErrInvalidTransition
}

type AccessError struct {
	ActorID  string
	ObjectID string
	Reason   string
}

func (e *AccessError) Error() string {
	return fmt.Sprintf("actor %s cannot access %s: %s", e.ActorID, e.ObjectID, e.Reason)
}

func (e *AccessError) Unwrap() error {
	return ErrForbidden
}

type RetryableError struct {
	Operation string
	Cause     error
}

func (e *RetryableError) Error() string {
	return fmt.Sprintf("%s can be retried: %v", e.Operation, e.Cause)
}

func (e *RetryableError) Unwrap() error {
	return e.Cause
}

func IsRetryable(err error) bool {
	var target *RetryableError
	return errors.As(err, &target)
}
