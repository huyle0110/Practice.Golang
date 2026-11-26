// internal/user/model.go
package user

import (
	"time"

	"github.com/google/uuid"
)

type User struct {
	ID           uuid.UUID `gorm:"primaryKey;type:uuid;default:gen_random_uuid()"`
	Email        string    `gorm:"uniqueIndex;not null"`
	PasswordHash string    `gorm:"not null"`
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

// --- authboss.User ---
func (u *User) GetPID() string    { return u.Email }
func (u *User) PutPID(pid string) { u.Email = pid }

// --- authboss.AuthableUser ---
func (u *User) GetPassword() string         { return u.PasswordHash }
func (u *User) PutPassword(password string) { u.PasswordHash = password }
