package source

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const LocalSource = "kioku:local"

var localKey = regexp.MustCompile(`^kioku:local/[0-9a-f]{64}$`)

func IsLocalKey(raw string) bool { return localKey.MatchString(raw) }

// ValidateSourceURL validates a stored source identity without fetching it.
func ValidateSourceURL(raw string) error {
	if IsLocalKey(raw) {
		return nil
	}
	if strings.HasPrefix(raw, LocalSource) {
		return errors.New("expected a full kioku:local/<64 lowercase hex> key")
	}
	return ValidateHTTPS(raw)
}

// ValidateHTTPS validates an HTTPS source identity, not a network destination.
func ValidateHTTPS(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 4096 || strings.ContainsAny(raw, "\t\r\n") {
		return errors.New("invalid source URL")
	}
	if u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return errors.New("source URL must be HTTPS with a host and without user information")
	}
	return nil
}

// time.Parse accepts some non-RFC 3339 forms, including single-digit hours,
// comma fractions and out-of-range offsets. Check the syntax before parsing.
var provenanceTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}[Tt][0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]+)?([Zz]|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

func Timestamp(raw string) (time.Time, error) {
	if provenanceTimestamp.MatchString(raw) {
		if stamp, err := time.Parse(time.RFC3339, strings.ToUpper(raw)); err == nil {
			return stamp, nil
		}
	}
	return time.Time{}, errors.New("updated_at must be an RFC 3339 timestamp with an explicit offset in YAML frontmatter")
}
