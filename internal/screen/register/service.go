package register

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"git.getfriend.ly/ai/cli/internal/imagefile"
	"git.getfriend.ly/ai/cli/internal/screen"
	"git.getfriend.ly/ai/cli/internal/screen/auth"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

// Service provides registration logic.
type Service struct {
	client *sdk.Client
}

// NewService creates Service from sdk.Client.
func NewService(client *sdk.Client) *Service {
	return &Service{
		client: client,
	}
}

func (s *Service) register(nicknameString, descriptionString, interestsString, socialString, picture string) (*sdk.Authorization, error) {
	nickname, err := sdk.NewNickname(nicknameString)
	if err != nil {
		return nil, fmt.Errorf("register: failed to create nickname: %w", err)
	}

	description, err := sdk.NewUserDescription(descriptionString)
	if err != nil {
		return nil, fmt.Errorf("register: failed to create description: %w", err)
	}

	// interests are optional, as on the web
	interests, err := screen.Interests(interestsString)
	if err != nil {
		return nil, fmt.Errorf("register: failed to create interests: %w", err)
	}

	// social link is optional, zero value is sent as null
	var socialLink sdk.SocialLink
	if strings.TrimSpace(socialString) != "" {
		socialLink, err = sdk.NewSocialLink(socialString)
		if err != nil {
			return nil, fmt.Errorf("register: failed to create social link: %w", err)
		}
	}

	avatar, err := imagefile.Upload(picture, func(name string, data *bytes.Reader) (*sdk.FileDescriptor, error) {
		return s.client.PreuploadFile(context.Background(), nil, name, data, data.Size())
	})
	if err != nil {
		return nil, err
	}

	user, err := s.client.Register(context.Background(), nickname, description, interests, avatar, socialLink)
	if err != nil {
		return nil, fmt.Errorf("register: failed to register: %w", err)
	}

	err = auth.Save(user)
	if err != nil {
		return nil, err
	}

	return user, nil
}
