//go:build !windows

package secret

// On non-Windows systems the file is protected only by its 0600 permissions.
func protect(data []byte) ([]byte, error)   { return data, nil }
func unprotect(data []byte) ([]byte, error) { return data, nil }
