package auth

import (
	"fmt"

	"git.getfriend.ly/ai/cli/internal/store"
	sdk "git.getfriend.ly/ai/golang-sdk"
)

const saveFile = "user.json"

// Load reads the saved authorization. Returns nil if nothing is saved.
func Load() (*sdk.Authorization, error) {
	var user *sdk.Authorization
	if err := store.Load(saveFile, &user); err != nil {
		return nil, fmt.Errorf("auth: %w", err)
	}

	return user, nil
}

// Save writes authorization so it can be restored with Load.
func Save(user *sdk.Authorization) error {
	if err := store.Save(saveFile, user); err != nil {
		return fmt.Errorf("auth: %w", err)
	}

	return nil
}

// Clear removes the saved authorization.
func Clear() error {
	if err := store.Remove(saveFile); err != nil {
		return fmt.Errorf("auth: %w", err)
	}

	return nil
}
