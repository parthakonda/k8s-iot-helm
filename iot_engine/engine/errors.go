package engine

import "errors"

// InputError means the request is wrong: a missing or invalid parameter, or
// no way to tell which device is meant. The API reports it as 400.
type InputError struct {
	Message string
	Details []string
}

func (e *InputError) Error() string { return e.Message }

// NotFoundError means the request names something that does not exist. The
// API reports it as 404.
type NotFoundError struct {
	Message string
}

func (e *NotFoundError) Error() string { return e.Message }

// ManifestError means a workload manifest is at fault: its template failed
// or it rendered into something its schema rejects. The API reports it as
// 500, because the caller cannot fix it.
type ManifestError struct {
	Message string
	Details []string
}

func (e *ManifestError) Error() string { return e.Message }

// asError is errors.As, spelled so that it reads well in a switch.
func asError[T error](err error, target *T) bool {
	return errors.As(err, target)
}
