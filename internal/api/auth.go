package api

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// BearerAuth holds optional, immutable API authentication configuration.
// Its zero value allows anonymous access.
type BearerAuth struct {
	enabled bool
	digest  [sha256.Size]byte
}

// The bearer token syntax (RFC 6750) permits ASCII letters, digits, and
// - . _ ~ + /, optionally followed by padding (=).
var bearerTokenPattern = regexp.MustCompile(`^[A-Za-z0-9._~+/-]+=*$`)

// LoadBearerAuth reads the API credential once at startup. Neither setting
// means anonymous access; specifying an invalid or empty setting fails closed.
func LoadBearerAuth() (BearerAuth, error) {
	token, tokenSet := os.LookupEnv("API_BEARER_TOKEN")
	file, fileSet := os.LookupEnv("API_BEARER_TOKEN_FILE")

	if !tokenSet && !fileSet {
		return BearerAuth{}, nil
	}
	if tokenSet && fileSet {
		return BearerAuth{}, errors.New("configure only one of API_BEARER_TOKEN and API_BEARER_TOKEN_FILE")
	}

	if fileSet {
		if file == "" {
			return BearerAuth{}, errors.New("API_BEARER_TOKEN_FILE must not be empty")
		}
		data, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			// Do not include the configured path or file contents in logs.
			return BearerAuth{}, errors.New("could not read API_BEARER_TOKEN_FILE")
		}
		token = string(data)
		// Secret files commonly end in one newline. Accept LF or CRLF,
		// but reject any other whitespace instead of changing the secret.
		if strings.HasSuffix(token, "\n") {
			token = strings.TrimSuffix(strings.TrimSuffix(token, "\n"), "\r")
		}
	}

	if !bearerTokenPattern.MatchString(token) {
		return BearerAuth{}, errors.New("API bearer token must be non-empty and use valid bearer-token characters")
	}

	return BearerAuth{enabled: true, digest: sha256.Sum256([]byte(token))}, nil
}

// Wrap enforces authentication before an API request reaches its handler.
func (a BearerAuth) Wrap(next http.Handler) http.Handler {
	if !a.enabled {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Protected responses must not be stored in shared caches.
		w.Header().Set("Cache-Control", "no-store")
		if !a.authorized(r.Header.Values("Authorization")) {
			w.Header().Set("WWW-Authenticate", `Bearer realm="email-verifier"`)
			sendError(w, http.StatusUnauthorized, "Unauthorized")
			return
		}

		// The API doesn't need the raw credential; don't pass it to
		// downstream handlers or monitoring.
		request := r.Clone(r.Context())
		request.Header.Del("Authorization")
		next.ServeHTTP(w, request)
	})
}

func (a BearerAuth) authorized(headers []string) bool {
	// Reject ambiguous credentials (including duplicate header fields).
	if len(headers) != 1 {
		return false
	}
	scheme, token, ok := strings.Cut(headers[0], " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return false
	}

	// The scheme is case-insensitive and may be followed by multiple spaces.
	// The token itself is case-sensitive, with no whitespace or extra values.
	token = strings.TrimLeft(token, " ")
	digest := sha256.Sum256([]byte(token))
	// Comparing fixed-size digests avoids leaking token length or contents
	// through a variable-length comparison.
	return subtle.ConstantTimeCompare(a.digest[:], digest[:]) == 1
}
