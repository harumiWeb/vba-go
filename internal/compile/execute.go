package compile

import (
	"github.com/harumiWeb/vba-go/internal/vm"
)

type ExecutionErrorCode = vm.ErrorCode

const (
	ExecutionInvalidInput        ExecutionErrorCode = vm.ErrorInvalidInput
	ExecutionUnsupported         ExecutionErrorCode = vm.ErrorUnsupported
	ExecutionOverflow            ExecutionErrorCode = vm.ErrorOverflow
	ExecutionBudget              ExecutionErrorCode = vm.ErrorBudget
	ExecutionCancelled           ExecutionErrorCode = vm.ErrorCancelled
	ExecutionCallDepthLimit      ExecutionErrorCode = vm.ErrorCallDepthLimit
	ExecutionSubscriptOutOfRange ExecutionErrorCode = vm.ErrorSubscriptOutOfRange
	ExecutionInvalidUseOfNull    ExecutionErrorCode = vm.ErrorInvalidUseOfNull
	ExecutionEngineFailure       ExecutionErrorCode = vm.ErrorEngineFailure
)

type ExecutionError = vm.ExecutionError

type ExecutionValue struct {
	Type    string
	Long    int32
	Boolean bool
	String  string
	Double  float64
}

type ExecutionResult struct {
	Value        ExecutionValue
	Instructions uint64
}
