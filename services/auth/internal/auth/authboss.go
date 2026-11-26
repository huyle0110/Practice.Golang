// internal/auth/authboss.go
package auth

import (
	"github.com/aarondl/authboss-clientstate"
	"github.com/aarondl/authboss/v3"
	"github.com/gorilla/sessions"
	"gorm.io/gorm"
)

func NewAuthboss(gormDB *gorm.DB, sessionSecret string) *authboss.Authboss {
	ab := authboss.New()

	// storage
	ab.Config.Storage.Server = &GormStorer{DB: gormDB}

	// session state (cookie-backed, via gorilla/sessions)
	cookieStore := sessions.NewCookieStore([]byte(sessionSecret))
	sessionStorer := authboss_clientstate.NewSessionStorer("authservice_session", cookieStore)
	ab.Config.Storage.SessionState = sessionStorer

	// core paths
	ab.Config.Paths.Mount = "/auth"
	ab.Config.Paths.RootURL = "http://localhost:8080"

	// modules: start with just the essentials
	ab.Config.Modules.RegisterPreserveFields = []string{"email"}

	if err := ab.Init(); err != nil {
		panic(err)
	}
	return ab
}
