package remote

import (
	"errors"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	AppKindBackground = "background"
	AppKindDesktop    = "desktop"
	AppKindWeb        = "web"

	// A catalog is limited by the installed profile budget. Titles use the
	// same byte budget as root names and an app URL fits in 2 KiB.
	MaxProfiles = 32
	maxAppTitle = 256
	maxAppURL   = 2048
)

// AppPresentation describes where an operator can use an installed workflow.
// Execution continues to select only its fixed worker profile.
type AppPresentation struct {
	Title string `json:"title"`
	Kind  string `json:"kind"`
	URL   string `json:"url,omitempty"`
}

type RemoteApp struct {
	Profile string `json:"profile"`
	AppPresentation
}

func (app AppPresentation) Validate() error {
	if len(app.Title) > maxAppTitle || !utf8.ValidString(app.Title) ||
		strings.TrimSpace(app.Title) == "" || strings.ContainsFunc(app.Title, unicode.IsControl) {
		return errors.New("invalid remote app title")
	}

	switch app.Kind {
	case AppKindBackground, AppKindDesktop:
		if app.URL != "" {
			return errors.New("only a web app can advertise a presentation URL")
		}
	case AppKindWeb:
		if !validAppURL(app.URL) {
			return errors.New("web app must advertise a bounded HTTP or HTTPS URL without credentials, query, or fragment")
		}
	default:
		return errors.New("invalid remote app presentation kind")
	}
	return nil
}

func validAppURL(value string) bool {
	if len(value) > maxAppURL || !utf8.ValidString(value) || strings.ContainsAny(value, "?#\\") ||
		strings.ContainsFunc(value, func(character rune) bool {
			return unicode.IsControl(character) || unicode.IsSpace(character)
		}) {
		return false
	}

	address, err := url.Parse(value)
	if err != nil || address.Hostname() == "" || address.User != nil ||
		(address.Scheme != "http" && address.Scheme != "https") ||
		strings.ContainsFunc(address.Path, unicode.IsControl) {
		return false
	}
	if port := address.Port(); port != "" {
		number, err := strconv.ParseUint(port, 10, 16)
		return err == nil && number != 0
	}
	return !strings.HasSuffix(address.Host, ":")
}
