// Package invite reads invite links and adds the friends who made them.
package invite

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"git.getfriend.ly/ai/cli/internal/ui"
	sdk "git.getfriend.ly/ai/golang-sdk"
	"github.com/charmbracelet/x/ansi"
)

var (
	errInvalid = errors.New("not an invite link")
	errExpired = errors.New("invite expired, ask for a new one")
)

// Invite is a link that adds Owner as a friend.
type Invite struct {
	token sdk.FriendToken
	Owner *sdk.FriendTokenOwner
}

// Lookup returns the invite at a typed link, with the friend who made it.
func Lookup(client *sdk.Client, link string) (*Invite, error) {
	token, err := parse(link)
	if err != nil {
		return nil, err
	}

	owner, err := client.GetFriendTokenOwner(context.Background(), token)
	if errors.Is(err, sdk.ErrFriendTokenExpired) {
		return nil, errExpired
	}

	return &Invite{token: token, Owner: owner}, err
}

// Accept adds the owner of the invite to the friends of user.
func (i *Invite) Accept(client *sdk.Client, user *sdk.Authorization) error {
	err := client.AddFriend(context.Background(), user, i.token)
	if errors.Is(err, sdk.ErrFriendTokenExpired) {
		return errExpired
	}

	return err
}

// Check tells what is wrong with a typed link, or "" when nothing is.
func Check(link string) string {
	if _, err := parse(link); err != nil {
		return errInvalid.Error()
	}

	return ""
}

// Question asks to add the owner, with their description and interests.
func (i *Invite) Question() string {
	interests := make([]string, len(i.Owner.Interests.Value()))
	for n, interest := range i.Owner.Interests.Value() {
		interests[n] = interest.Value()
	}

	// a long description would push the question off the screen
	about, _, _ := strings.Cut(ui.Emojize(i.Owner.Description.Value()), "\n")
	return "Add " + ui.BoldStyle.Render(i.Owner.Nickname.Value()) + " as a friend?\n\n" + ui.Fields(
		"about", ansi.Truncate(about, 200, "…"),
		"interests", ansi.Truncate(strings.Join(interests, ", "), 100, "…"))
}

// parse returns the token that ends link. That covers a bare token, an invite link and the older
// getfriend.ly/#?reference=add/<token> link.
func parse(link string) (sdk.FriendToken, error) {
	link = strings.TrimSuffix(strings.TrimSpace(link), "/")
	token, err := sdk.NewFriendToken(link[strings.LastIndex(link, "/")+1:])
	if err != nil {
		return sdk.FriendToken{}, fmt.Errorf("failed to read invite: %w", errInvalid)
	}

	return token, nil
}
