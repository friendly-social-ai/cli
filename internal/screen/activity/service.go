package activity

import (
	"context"

	sdk "git.getfriend.ly/ai/golang-sdk"
)

// Service provides logic of reading activity.
type Service struct {
	client *sdk.Client
}

// NewService creates new Service from client.
func NewService(client *sdk.Client) *Service {
	return &Service{
		client: client,
	}
}

func (s *Service) list(user *sdk.Authorization, cursor *sdk.CursorId) (*sdk.Cursor[sdk.Activity], error) {
	return s.client.ListActivity(context.Background(), user, cursor)
}

func (s *Service) read(user *sdk.Authorization, id sdk.ActivityId) error {
	return s.client.ReadActivity(context.Background(), user, id)
}

func (s *Service) readAll(user *sdk.Authorization) error {
	return s.client.ReadAllActivity(context.Background(), user)
}

func (s *Service) unseen(user *sdk.Authorization) (bool, error) {
	id, err := s.client.GetNewUnreadActivity(context.Background(), user)
	return id != nil, err
}

func (s *Service) acknowledge(user *sdk.Authorization) error {
	return s.client.AcknowledgeUnreadActivity(context.Background(), user)
}

func (s *Service) details(user *sdk.Authorization, post sdk.CommunityPostDescriptor) (*sdk.CommunityPostDetails, error) {
	return s.client.GetCommunityPost(context.Background(), user, post)
}
