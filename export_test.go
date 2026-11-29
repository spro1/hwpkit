package hwpkit

// SetRecoverPanics lets the fuzz test see panics instead of ErrMalformed.
func SetRecoverPanics(on bool) { recoverPanics = on }
