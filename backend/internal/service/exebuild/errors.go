package exebuild

// InputError wraps build failures caused by admin-supplied inputs — template
// source, step configuration, or referenced attachments. Unlike internal
// server faults, these messages are safe (and useful) to surface in the admin
// console so the operator can fix their template or step settings.
type InputError struct {
	Stage string
	Err   error
}

func (e *InputError) Error() string { return e.Err.Error() }
func (e *InputError) Unwrap() error { return e.Err }
