package diag

import "errors"

// quiet is an error shown to the user without its technical cause.
type quiet struct {
	msg   string
	cause error
}

func (e *quiet) Error() string { return e.msg }
func (e *quiet) Unwrap() error { return e.cause }

// Quiet returns an error whose message is msg alone: the technical cause
// (connection refused, timeout, the address of the request) means nothing
// to the user, and the address may hold an API key. The log keeps it
// (Detail), and errors.Is and errors.As still see it.
func Quiet(msg string, cause error) error {
	return &quiet{msg: msg, cause: cause}
}

// Detail is the message of err followed by the causes Quiet hides, for
// the log.
func Detail(err error) string {
	var q *quiet
	if errors.As(err, &q) && q.cause != nil {
		return err.Error() + " (" + q.cause.Error() + ")"
	}
	return err.Error()
}
