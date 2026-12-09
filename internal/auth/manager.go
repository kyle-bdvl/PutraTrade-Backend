package auth

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// authStore is the consumer-side persistence interface used by the auth
// manager. It matches the store-facing auth methods (CreateUser, User,
// UserByEmail) and is implemented by *store.Store.
type authStore interface {
	CreateUser(ctx context.Context, in store.CreateUserInput) (store.User, error)
	User(ctx context.Context, id uuid.UUID) (store.User, error)
	UserByEmail(ctx context.Context, email string) (store.User, error)
}

// tokenSigner is the consumer-side interface for JWT access token issuance and
// validation. It is implemented by the JWT token signer.
type tokenSigner interface {
	Sign(ctx context.Context, userID uuid.UUID) (string, error)
	Parse(ctx context.Context, tokenString string) (uuid.UUID, error)
}

// Manager authenticates users: registration, login and the current user. It
// orchestrates the user store and the token signer without leaking persistence
// or token details into callers.
type Manager struct {
	users  authStore
	signer tokenSigner
}

// RegisterInput is the validated registration payload.
type RegisterInput struct {
	Email       string
	Password    string
	DisplayName string
}

// LoginInput is the validated login payload.
type LoginInput struct {
	Email    string
	Password string
}

// AuthResult carries the authenticated user together with its access token.
type AuthResult struct {
	User  store.User
	Token string
}

// New returns a new auth manager backed by the given user store and token
// signer.
func New(userStore authStore, signer tokenSigner) *Manager {
	return &Manager{
		users:  userStore,
		signer: signer,
	}
}

// ValidateToken resolves the user ID from a raw bearer token.
func (m *Manager) ValidateToken(ctx context.Context, tokenString string) (uuid.UUID, error) {
	return m.signer.Parse(ctx, tokenString)
}

// Register creates a new user account and returns the session token.
func (m *Manager) Register(ctx context.Context, in RegisterInput) (AuthResult, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	displayName := strings.TrimSpace(in.DisplayName)
	password := strings.TrimSpace(in.Password)

	if email == "" {
		return AuthResult{}, fmt.Errorf("email is required: %w", errs.ErrInvalid)
	}
	if displayName == "" {
		return AuthResult{}, fmt.Errorf("display_name is required: %w", errs.ErrInvalid)
	}
	if len(password) < 8 {
		return AuthResult{}, fmt.Errorf("password must be at least 8 characters long: %w", errs.ErrInvalid)
	}

	existing, err := m.users.UserByEmail(ctx, email)
	if err == nil {
		return AuthResult{}, errs.Conflict("email %s is already registered", existing.Email)
	}

	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return AuthResult{}, errs.Internal("failed to hash password")
	}

	user, err := m.users.CreateUser(ctx, store.CreateUserInput{
		Email:           email,
		PasswordHash:    string(passwordHash),
		DisplayName:     displayName,
		ExperienceLevel: "beginner",
		Role:            "user",
	})
	if err != nil {
		return AuthResult{}, err
	}

	token, err := m.signer.Sign(ctx, user.ID)
	if err != nil {
		return AuthResult{}, errs.Unavailable("failed to issue access token")
	}

	return AuthResult{User: user, Token: token}, nil
}

// Login authenticates a user with email and password and returns the session
// token.
func (m *Manager) Login(ctx context.Context, in LoginInput) (AuthResult, error) {
	email := strings.ToLower(strings.TrimSpace(in.Email))
	password := strings.TrimSpace(in.Password)

	if email == "" {
		return AuthResult{}, fmt.Errorf("email is required: %w", errs.ErrInvalid)
	}
	if password == "" {
		return AuthResult{}, fmt.Errorf("password is required: %w", errs.ErrInvalid)
	}

	user, err := m.users.UserByEmail(ctx, email)
	if err != nil {
		if errors.Is(err, errs.ErrNotFound) {
			return AuthResult{}, fmt.Errorf("invalid email or password: %w", errs.ErrUnauthorized)
		}
		return AuthResult{}, err
	}

	if err := bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return AuthResult{}, fmt.Errorf("invalid email or password: %w", errs.ErrUnauthorized)
	}

	token, err := m.signer.Sign(ctx, user.ID)
	if err != nil {
		return AuthResult{}, errs.Unavailable("failed to issue access token")
	}

	return AuthResult{User: user, Token: token}, nil
}

// Me returns the user identified by the authenticated user ID.
func (m *Manager) Me(ctx context.Context, userID uuid.UUID) (store.User, error) {
	user, err := m.users.User(ctx, userID)
	if err != nil {
		return store.User{}, err
	}
	return user, nil
}
