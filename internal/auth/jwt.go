package auth

import (
	"context"
	"fmt"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"

	"putra-trade/internal/errs"
)

// jwtTokenSigner implements tokenSigner with HMAC-signed JWT access tokens.
type jwtTokenSigner struct {
	secret string
	ttl    time.Duration
}

// NewJWTSigner returns a tokenSigner backed by HS256 JWTs signed with the
// given secret and valid for the given TTL.
func NewJWTSigner(secret string, ttl time.Duration) tokenSigner {
	return &jwtTokenSigner{
		secret: secret,
		ttl:    ttl,
	}
}

// Sign issues a signed JWT for the given user.
func (s *jwtTokenSigner) Sign(ctx context.Context, userID uuid.UUID) (string, error) {
	now := time.Now()
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, &jwt.RegisteredClaims{
		Subject:   userID.String(),
		IssuedAt:  jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(s.ttl)),
	})
	return token.SignedString([]byte(s.secret))
}

// Parse validates a signed JWT and returns the subject user ID.
func (s *jwtTokenSigner) Parse(ctx context.Context, tokenString string) (uuid.UUID, error) {
	token, err := jwt.ParseWithClaims(tokenString, &jwt.RegisteredClaims{}, func(t *jwt.Token) (any, error) {
		if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
			return nil, fmt.Errorf("unexpected signing method")
		}
		return []byte(s.secret), nil
	}, jwt.WithValidMethods([]string{jwt.SigningMethodHS256.Alg()}))
	if err != nil {
		return uuid.Nil, errs.Unauthorized("invalid token")
	}

	claims, ok := token.Claims.(*jwt.RegisteredClaims)
	if !ok || claims.Subject == "" {
		return uuid.Nil, errs.Unauthorized("invalid token")
	}

	userID, err := uuid.Parse(claims.Subject)
	if err != nil {
		return uuid.Nil, errs.Unauthorized("invalid token")
	}
	return userID, nil
}
