// Package vm contains private runtime primitives shared within the VM.
package vm

import (
	"errors"

	"github.com/harumiWeb/vba-go/internal/source"
)

// ErrorCode identifies an execution failure at the VM boundary.
type ErrorCode string

// ErrorClass groups execution failures by their contract with callers.
type ErrorClass string

const (
	ErrorClassInvalidInput  ErrorClass = "invalid_input"
	ErrorClassGuestRuntime  ErrorClass = "guest_runtime_error"
	ErrorClassUnsupported   ErrorClass = "unsupported"
	ErrorClassResourceLimit ErrorClass = "resource_limit"
	ErrorClassCancellation  ErrorClass = "cancellation"
	ErrorClassEngineFailure ErrorClass = "engine_failure"
)

const (
	// ErrorInvalidInput reports invalid VM invocation parameters.
	ErrorInvalidInput ErrorCode = "invalid_input"
	// ErrorUnsupported reports runtime operations or values outside the implemented VM slice.
	ErrorUnsupported ErrorCode = "unsupported"
	// ErrorOverflow reports a checked VBA numeric overflow.
	ErrorOverflow ErrorCode = "overflow"
	// ErrorBudget reports exhausted instruction budget.
	ErrorBudget ErrorCode = "budget_exceeded"
	// ErrorCancelled reports context cancellation.
	ErrorCancelled ErrorCode = "cancelled"
	// ErrorCallDepthLimit reports the explicit VM frame limit.
	ErrorCallDepthLimit      ErrorCode = "call_depth_limit"
	ErrorSubscriptOutOfRange ErrorCode = "subscript_out_of_range"
	ErrorInvalidUseOfNull    ErrorCode = "invalid_use_of_null"
	// ErrorTypeMismatch reports a VBA runtime type mismatch.
	ErrorTypeMismatch ErrorCode = "type_mismatch"
	// ErrorEngineFailure reports a violated VM invariant or malformed bytecode.
	ErrorEngineFailure ErrorCode = "engine_failure"
)

// ExecutionError carries a classified execution failure and its source instruction.
type ExecutionError struct {
	Code ErrorCode
	Err  error
	Span source.Span
}

func (e *ExecutionError) Error() string { return string(e.Code) + ": " + e.Err.Error() }
func (e *ExecutionError) Unwrap() error { return e.Err }

// Class returns the shared contract classification for this execution error.
func (e *ExecutionError) Class() ErrorClass {
	switch e.Code {
	case ErrorInvalidInput:
		return ErrorClassInvalidInput
	case ErrorOverflow, ErrorSubscriptOutOfRange, ErrorInvalidUseOfNull, ErrorTypeMismatch:
		return ErrorClassGuestRuntime
	case ErrorUnsupported:
		return ErrorClassUnsupported
	case ErrorBudget, ErrorCallDepthLimit:
		return ErrorClassResourceLimit
	case ErrorCancelled:
		return ErrorClassCancellation
	default:
		return ErrorClassEngineFailure
	}
}

// Number returns the established VBA runtime error number when this error is a
// guest runtime error with a number independently supported by the runtime.
func (e *ExecutionError) Number() (int, bool) {
	switch e.Code {
	case ErrorOverflow:
		return 6, true
	case ErrorSubscriptOutOfRange:
		return 9, true
	case ErrorInvalidUseOfNull:
		return 94, true
	case ErrorTypeMismatch:
		return 13, true
	default:
		return 0, false
	}
}

func unsupported(message string, span source.Span) error {
	return &ExecutionError{Code: ErrorUnsupported, Err: errors.New(message), Span: span}
}

func engineFailure(message string, span source.Span) error {
	return &ExecutionError{Code: ErrorEngineFailure, Err: errors.New(message), Span: span}
}

func overflow(message string, span source.Span) error {
	return &ExecutionError{Code: ErrorOverflow, Err: errors.New("VBA runtime error 6: " + message), Span: span}
}

func typeMismatch(span source.Span) error {
	return &ExecutionError{Code: ErrorTypeMismatch, Err: errors.New("VBA runtime error 13: Type mismatch"), Span: span}
}
