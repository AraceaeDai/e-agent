package policy

import "errors"

// Approve receives a description of a proposed operation.
type Approve = func(string) bool

// Check denies a risky operation when the caller provides no approval callback.
func Check(approve Approve, detail string) error {
	if approve == nil || !approve(detail) {
		return errors.New("denied")
	}
	return nil
}
