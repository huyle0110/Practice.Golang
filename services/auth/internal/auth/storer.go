// internal/auth/storer.go
package auth

import (
	"context"
	"errors"

	"auth-service/internal/user"

	"github.com/aarondl/authboss/v3"
	"gorm.io/gorm"
)

type GormStorer struct {
	DB *gorm.DB
}

// Load finds a user by PID (email) — called on every login/session check.
func (s *GormStorer) Load(ctx context.Context, key string) (authboss.User, error) {
	var u user.User
	if err := s.DB.WithContext(ctx).Where("email = ?", key).First(&u).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, authboss.ErrUserNotFound
		}
		return nil, err
	}
	return &u, nil
}

// Save persists changes to an existing user (e.g. after password change).
func (s *GormStorer) Save(ctx context.Context, abUser authboss.User) error {
	u := abUser.(*user.User)
	return s.DB.WithContext(ctx).Save(u).Error
}

// New creates a blank user struct — authboss fills it in during registration.
func (s *GormStorer) New(ctx context.Context) authboss.User {
	return &user.User{}
}

// Create inserts a brand-new user — called at the end of the register flow.
func (s *GormStorer) Create(ctx context.Context, abUser authboss.User) error {
	u := abUser.(*user.User)
	return s.DB.WithContext(ctx).Create(u).Error
}
