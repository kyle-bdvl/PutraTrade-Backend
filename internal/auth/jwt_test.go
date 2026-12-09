package auth

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestJWTTokenSigner_RoundTrip(t *testing.T) {
	ctx := context.Background()
	signer := NewJWTSigner("test-secret", time.Hour)
	userID := uuid.MustParse("11111111-1111-1111-1111-111111111111")

	token, err := signer.Sign(ctx, userID)
	if err != nil {
		t.Fatalf("Sign failed: %v", err)
	}
	if token == "" {
		t.Fatalf("expected a token, got an empty string")
	}

	parsedID, err := signer.Parse(ctx, token)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if parsedID != userID {
		t.Fatalf("expected subject %v, got %v", userID, parsedID)
	}
}

func TestJWTTokenSigner_RejectsInvalidToken(t *testing.T) {
	ctx := context.Background()
	signer := NewJWTSigner("test-secret", time.Hour)

	if _, err := signer.Parse(ctx, "not-a-token"); err == nil {
		t.Fatalf("expected error for invalid token, got nil")
	}
}
