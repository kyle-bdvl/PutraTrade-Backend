package store

import (
	"context"
	"time"

	"github.com/google/uuid"

	"putra-trade/internal/store/database"
)

// User is the app-facing user domain record. It is shared by the auth manager
// and the presentation layer; persistence details never leak past this file.
type User struct {
	ID              uuid.UUID
	Email           string
	PasswordHash    string
	DisplayName     string
	ExperienceLevel string
	Role            string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// CreateUserInput is the input accepted by the CreateUser store mutation.
type CreateUserInput struct {
	Email           string
	PasswordHash    string
	DisplayName     string
	ExperienceLevel string
	Role            string
}

// userRecord converts the sqlc user model into the app-facing user domain.
func userRecord(u database.User) User {
	return User{
		ID:              u.ID,
		Email:           u.Email,
		PasswordHash:    u.PasswordHash,
		DisplayName:     u.DisplayName,
		ExperienceLevel: u.ExperienceLevel,
		Role:            u.Role,
		CreatedAt:       u.CreatedAt,
		UpdatedAt:       u.UpdatedAt,
	}
}

// CreateUser persists a new user. It is a write mutation on the store facade.
func (s *Store) CreateUser(ctx context.Context, in CreateUserInput) (User, error) {
	u, err := s.queries.CreateUser(ctx, database.CreateUserParams{
		Email:           in.Email,
		PasswordHash:    in.PasswordHash,
		DisplayName:     in.DisplayName,
		ExperienceLevel: in.ExperienceLevel,
		Role:            in.Role,
	})
	if err != nil {
		return User{}, s.MapError(err)
	}
	return userRecord(u), nil
}

// User fetches a user by id. Store getters carry no "Get" prefix.
func (s *Store) User(ctx context.Context, id uuid.UUID) (User, error) {
	u, err := s.queries.GetUserByID(ctx, id)
	if err != nil {
		return User{}, s.MapError(err)
	}
	return userRecord(u), nil
}

// UserByEmail fetches a user by email (case-insensitive).
func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	u, err := s.queries.GetUserByEmail(ctx, email)
	if err != nil {
		return User{}, s.MapError(err)
	}
	return userRecord(u), nil
}
