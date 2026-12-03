package screen

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"

	sdk "git.getfriend.ly/ai/golang-sdk"
)

// ErrorText returns a short message about err for the status, and logs err in full.
func ErrorText(err error) string {
	slog.Error("error", "err", err)

	var apiErr sdk.APIError
	var netErr net.Error
	var notAllowed sdk.RichEntityNotAllowedError
	switch {
	case errors.As(err, &notAllowed):
		return "you can only mention friends"
	case errors.As(err, &apiErr):
		switch code := apiErr.Code; {
		case code == http.StatusUnauthorized:
			return "session expired, log in again"
		case code == http.StatusForbidden:
			return "not allowed"
		case code == http.StatusNotFound:
			return "not found"
		case code == http.StatusTooManyRequests:
			return "too many requests, try again later"
		case code >= http.StatusInternalServerError:
			return "server error, try again later"
		default:
			return fmt.Sprintf("request failed (%d)", code)
		}
	case errors.As(err, &netErr):
		return "can't reach the server"
	// the SDK words these with an example that doesn't fit the status
	case errors.Is(err, sdk.ErrInvalidEmail), errors.Is(err, sdk.ErrTooLongEmail):
		return "invalid email"
	case errors.Is(err, sdk.ErrEmailCodeLengthMustBe8), errors.Is(err, sdk.ErrInvalidEmailCode):
		return "code must be 8 digits"
	}

	// the innermost error is the specific one, like an e-mail used by another user
	for errors.Unwrap(err) != nil {
		err = errors.Unwrap(err)
	}

	return err.Error()
}
