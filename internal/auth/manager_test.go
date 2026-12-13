package auth

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"putra-trade/internal/errs"
	"putra-trade/internal/store"
)

// Compile-time check that *store.Store satisfies the auth manager store
// interface.
var _ authStore = (*store.Store)(nil)

// mockAuthStore is a fake authStore for manager tests.
type mockAuthStore struct {
	createUserFn  func(ctx context.Context, in store.CreateUserInput) (store.User, error)
	userFn        func(ctx context.Context, id uuid.UUID) (store.User, error)
	userByEmailFn func(ctx context.Context, email string) (store.User, error)
}

func (m *mockAuthStore) CreateUser(ctx context.Context, in store.CreateUserInput) (store.User, error) {
	if m.createUserFn == nil {
		return store.User{}, errs.Internal("create user not configured")
	}
	return m.createUserFn(ctx, in)
}

func (m *mockAuthStore) User(ctx context.Context, id uuid.UUID) (store.User, error) {
	if m.userFn == nil {
		return store.User{}, errs.Internal("get user not configured")
	}
	return m.userFn(ctx, id)
}

func (m *mockAuthStore) UserByEmail(ctx context.Context, email string) (store.User, error) {
	if m.userByEmailFn == nil {
		return store.User{}, errs.Internal("get user by email not configured")
	}
	return m.userByEmailFn(ctx, email)
}

// mockTokenSigner is a fake tokenSigner for manager tests.
type mockTokenSigner struct {
	signFn  func(ctx context.Context, userID uuid.UUID) (string, error)
	parseFn func(ctx context.Context, tokenString string) (uuid.UUID, error)
}

func (m *mockTokenSigner) Sign(ctx context.Context, userID uuid.UUID) (string, error) {
	if m.signFn == nil {
		return "", errs.Internal("sign not configured")
	}
	return m.signFn(ctx, userID)
}

func (m *mockTokenSigner) Parse(ctx context.Context, tokenString string) (uuid.UUID, error) {
	if m.parseFn == nil {
		return uuid.Nil, errs.Unauthorized("parse not configured")
	}
	return m.parseFn(ctx, tokenString)
}

func TestManager_Register(t *testing.T) {
	ctx := context.Background()
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	storeUser := store.User{
		ID:              uuid.MustParse("11111111-1111-1111-1111-111111111111"),
		Email:           "kyle@example.com",
		PasswordHash:    string(passwordHash),
		DisplayName:     "Kyle",
		ExperienceLevel: "beginner",
		Role:            "user",
	}

	manager := New(&mockAuthStore{
		userByEmailFn: func(ctx context.Context, email string) (store.User, error) {
			return store.User{}, errs.NotFound("user not found")
		},
		createUserFn: func(ctx context.Context, in store.CreateUserInput) (store.User, error) {
			return storeUser, nil
		},
	}, &mockTokenSigner{
		signFn: func(ctx context.Context, userID uuid.UUID) (string, error) {
			return "token-123", nil
		},
	})

	result, err := manager.Register(ctx, RegisterInput{
		Email:       "kyle@example.com",
		Password:    "password123",
		DisplayName: "Kyle",
	})
	if err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	if result.Token != "token-123" {
		t.Fatalf("expected token token-123, got %q", result.Token)
	}
	if result.User.ID != storeUser.ID {
		t.Fatalf("unexpected user id: %v", result.User.ID)
	}
}

func TestManager_Register_Validation(t *testing.T) {
	manager := New(&mockAuthStore{}, &mockTokenSigner{})

	result, err := manager.Register(nil, RegisterInput{
		Email:       "   ",
		Password:    "password123",
		DisplayName: "",
	})
	if err == nil {
		t.Fatalf("expected validation error, got nil")
	}
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindInvalid {
		t.Fatalf("expected invalid kind, got %v %v", c, ok)
	}
	if result.Token != "" {
		t.Fatalf("expected empty token on validation failure, got %q", result.Token)
	}
}

// TestManager_Register_ShortPasswordMessage pins the client-visible
// message: it must tell the user the 8-character rule, not a generic
// "invalid input".
func TestManager_Register_ShortPasswordMessage(t *testing.T) {
	manager := New(&mockAuthStore{}, &mockTokenSigner{})

	_, err := manager.Register(nil, RegisterInput{
		Email:       "kyle@example.com",
		Password:    "short",
		DisplayName: "Kyle",
	})
	c, ok := errs.Classified(err)
	if !ok || c.Kind != errs.KindInvalid {
		t.Fatalf("expected invalid kind, got %v %v", c, ok)
	}
	if c.Message != "password must be at least 8 characters long" {
		t.Fatalf("client message = %q, want password length rule", c.Message)
	}
}

func TestManager_Login_Success(t *testing.T) {
	ctx := context.Background()
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	storeUser := store.User{
		ID:              uuid.MustParse("11111111-1111-1111-1111-111111111111"),
		Email:           "kyle@example.com",
		PasswordHash:    string(passwordHash),
		DisplayName:     "Kyle",
		ExperienceLevel: "beginner",
		Role:            "user",
	}

	manager := New(&mockAuthStore{
		userByEmailFn: func(ctx context.Context, email string) (store.User, error) {
			return storeUser, nil
		},
	}, &mockTokenSigner{
		signFn: func(ctx context.Context, userID uuid.UUID) (string, error) {
			return "token-123", nil
		},
	})

	result, err := manager.Login(ctx, LoginInput{Email: "kyle@example.com", Password: "password123"})
	if err != nil {
		t.Fatalf("Login failed: %v", err)
	}
	if result.Token != "token-123" {
		t.Fatalf("expected token token-123, got %q", result.Token)
	}
}

func TestManager_Login_InvalidCredentials(t *testing.T) {
	ctx := context.Background()
	passwordHash, err := bcrypt.GenerateFromPassword([]byte("password123"), bcrypt.MinCost)
	if err != nil {
		t.Fatalf("failed to hash password: %v", err)
	}

	manager := New(&mockAuthStore{
		userByEmailFn: func(ctx context.Context, email string) (store.User, error) {
			return store.User{ID: uuid.MustParse("11111111-1111-1111-1111-111111111111"), PasswordHash: string(passwordHash)}, nil
		},
	}, &mockTokenSigner{})

	result, err := manager.Login(ctx, LoginInput{Email: "kyle@example.com", Password: "wrong-password"})
	if err == nil {
		t.Fatalf("expected unauthorized error, got nil")
	}
	if c, ok := errs.Classified(err); !ok || c.Kind != errs.KindUnauthorized {
		t.Fatalf("expected unauthorized kind, got %v %v", c, ok)
	}
	if result.Token != "" {
		t.Fatalf("expected empty token on failed login, got %q", result.Token)
	}
}
