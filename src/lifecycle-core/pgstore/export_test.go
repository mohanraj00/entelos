package pgstore

// SetMaxScopeBytes changes the read limit of the scope index for a test.
func SetMaxScopeBytes(n int) (restore func()) {
	old := maxScopeBytes
	maxScopeBytes = n
	return func() { maxScopeBytes = old }
}
