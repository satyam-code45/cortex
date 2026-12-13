package auth

import (
	"context"

	"github.com/google/uuid"
)

// User is the authenticated identity the middleware puts on the request context.
type User struct {
	ID        uuid.UUID
	Email     string
	Name      string
	AvatarURL string
	// IsAdmin is true for the bearer token and for sessions in ADMIN_EMAILS.
	IsAdmin bool
	// Machine is true for the static operator token. Write approvals require a
	// human, so decision endpoints reject machine principals even when admin.
	Machine bool
}

type ctxKey struct{}

// WithUser attaches the authenticated user to the context.
func WithUser(ctx context.Context, u User) context.Context {
	return context.WithValue(ctx, ctxKey{}, u)
}

// UserFrom returns the authenticated user. ok is false only if a handler is
// mounted outside the auth middleware.
func UserFrom(ctx context.Context) (User, bool) {
	u, ok := ctx.Value(ctxKey{}).(User)
	return u, ok
}
