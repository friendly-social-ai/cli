package screen

import (
	"errors"
	"strings"

	sdk "git.getfriend.ly/ai/golang-sdk"
)

// The checks tell what is wrong with the text of a form field, or "" when nothing is.

func CheckNickname(text string) string {
	_, err := sdk.NewNickname(text)
	return problem(err)
}

func CheckDescription(text string) string {
	_, err := sdk.NewUserDescription(text)
	return problem(err)
}

func CheckInterests(text string) string {
	_, err := Interests(text)
	return problem(err)
}

func CheckEmail(text string) string {
	_, err := sdk.NewEmail(strings.TrimSpace(text))
	return problem(err)
}

func CheckCode(text string) string {
	_, err := sdk.NewEmailCode(text)
	return problem(err)
}

// problem returns the message for err. It leaves out the name of the field, which shows next to it.
func problem(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, sdk.ErrEmptyNickname), errors.Is(err, sdk.ErrEmptyUserDescription):
		return "can't be empty"
	case errors.Is(err, sdk.ErrTooLongNickname), errors.Is(err, sdk.ErrTooLongUserDescription):
		return "too long"
	case errors.Is(err, sdk.ErrTooLongInterest):
		return "one of them is too long"
	case errors.Is(err, sdk.ErrInvalidEmail), errors.Is(err, sdk.ErrTooLongEmail):
		return "not an email address"
	case errors.Is(err, sdk.ErrEmailCodeLengthMustBe8), errors.Is(err, sdk.ErrInvalidEmailCode):
		return "must be 8 digits"
	}

	return ErrorText(err)
}

// Interests splits text at commas into interests. It skips empty ones, like after a trailing comma.
func Interests(text string) (sdk.Interests, error) {
	var interests []sdk.Interest
	for part := range strings.SplitSeq(text, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		interest, err := sdk.NewInterest(part)
		if err != nil {
			return sdk.Interests{}, err
		}

		interests = append(interests, interest)
	}

	return sdk.NewInterests(interests...)
}
