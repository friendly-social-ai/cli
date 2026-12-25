package invite

import (
	"errors"
	"testing"
)

func TestParse(t *testing.T) {
	const token = "Ab3_-.~xYz012345"
	tests := []struct {
		name, invite string
	}{
		{"bare token", token},
		{"invite link", "https://invite.getfriend.ly/" + token},
		{"trailing slash and spaces", "  https://invite.getfriend.ly/" + token + "/\n"},
		{"older reference link", "https://getfriend.ly/#?reference=add/" + token},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parse(tt.invite)
			if err != nil {
				t.Fatal(err)
			}
			if got.Value() != token {
				t.Errorf("parse(%q) = %q, want %q", tt.invite, got.Value(), token)
			}
		})
	}

	for _, invite := range []string{"", "https://invite.getfriend.ly/", "https://invite.getfriend.ly/short"} {
		if _, err := parse(invite); !errors.Is(err, errInvalid) {
			t.Errorf("parse(%q) error = %v, want errInvalid", invite, err)
		}
	}
}
