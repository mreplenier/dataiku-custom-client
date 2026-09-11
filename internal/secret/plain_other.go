//go:build !windows

package secret

// scheme records that values are not encrypted at rest on this platform.
//
// macOS Keychain and libsecret both need cgo, which this project avoids so that
// a single pure-Go build covers every target. The honest fallback is an
// owner-only file plus a truthful Encrypted() of false, which the settings UI
// surfaces so the user can decide to use environment variables instead.
const scheme = schemePlain

func protect(plain string) (string, error) { return plain, nil }

func unprotect(stored, stateScheme string) (string, error) {
	// A blob written by DPAPI on Windows cannot be read here. Returning an
	// error makes the loader drop that entry, leaving an empty field to refill
	// rather than a garbled key that would fail authentication confusingly.
	if stateScheme != schemePlain && stored != "" {
		return "", errForeignScheme{stateScheme}
	}
	return stored, nil
}

type errForeignScheme struct{ scheme string }

func (e errForeignScheme) Error() string {
	return "secret was encrypted with " + e.scheme + ", which this platform cannot read"
}
