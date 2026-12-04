package remote

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// ValidateReviewedCLIArguments applies the same public argv bounds to local and paired reviews.
func ValidateReviewedCLIArguments(arguments []string) error {
	if len(arguments) == 0 || len(arguments) > 64 || strings.TrimSpace(arguments[0]) == "" {
		return errors.New("supply between 1 and 64 Dockpipe arguments")
	}
	if arguments[0] == "__state" || len(arguments) > 1 && arguments[0] == "workflow" && arguments[1] == "serve" {
		return errors.New("internal commands and recursive listeners are unavailable")
	}
	if len(arguments) > 1 && arguments[0] == "terminal" && arguments[1] == "recovery" {
		return errors.New("embedded terminal recovery requires the local operator CLI")
	}

	size := 0
	for _, argument := range arguments {
		if !utf8.ValidString(argument) {
			return errors.New("Dockpipe arguments must be valid UTF-8")
		}
		size += len(argument)
		if len(argument) > 2048 || size > 16<<10 || strings.ContainsRune(argument, '\x00') {
			return errors.New("the command argument vector exceeds its bounds")
		}
	}
	return nil
}
