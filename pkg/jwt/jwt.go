package jwt

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	jwtlib "github.com/golang-jwt/jwt/v5"
)

type TokenType string

const (
	TypeAccess  TokenType = "access"
	TypeRefresh TokenType = "refresh"
)

const minSecretLen = 32

var (
	ErrTokenExpired  = errors.New("token expired")
	ErrInvalidToken  = errors.New("invalid token")
	ErrInvalidConfig = errors.New("invalid jwt config")
)

type Config struct {
	AccessSecret      string
	RefreshSecret     string
	AccessExpiration  time.Duration
	RefreshExpiration time.Duration
}

type Claims struct {
	TokenType TokenType `json:"typ"`
	SessionID string    `json:"sid"`
	jwtlib.RegisteredClaims
}

type TokenPair struct {
	AccessToken      string    `json:"access_token"`
	RefreshToken     string    `json:"refresh_token"`
	AccessExpiresIn  int64     `json:"access_expires_in"`
	SessionID        string    `json:"session_id"`
	RefreshExpiresAt time.Time `json:"refresh_expires_at"`
}

type Service struct {
	accessSecret      []byte
	refreshSecret     []byte
	accessExpiration  time.Duration
	refreshExpiration time.Duration
}

func NewJWTService(cfg Config) (*Service, error) {
	if len(cfg.AccessSecret) < minSecretLen {
		return nil, fmt.Errorf(
			"%w: access secret must be at least %d bytes",
			ErrInvalidConfig,
			minSecretLen,
		)
	}

	if len(cfg.RefreshSecret) < minSecretLen {
		return nil, fmt.Errorf(
			"%w: refresh secret must be at least %d bytes",
			ErrInvalidConfig,
			minSecretLen,
		)
	}

	if cfg.AccessExpiration <= 0 || cfg.RefreshExpiration <= 0 {
		return nil, fmt.Errorf(
			"%w: expiration must be greater than zero",
			ErrInvalidConfig,
		)
	}

	return &Service{
		accessSecret:      []byte(cfg.AccessSecret),
		refreshSecret:     []byte(cfg.RefreshSecret),
		accessExpiration:  cfg.AccessExpiration,
		refreshExpiration: cfg.RefreshExpiration,
	}, nil
}

func (s *Service) GenerateTokenPair(subject, sessionID string) (*TokenPair, error) {
	access, err := s.generate(subject, sessionID, TypeAccess, s.accessExpiration)
	if err != nil {
		return nil, fmt.Errorf("generate access token: %w", err)
	}

	refresh, err := s.generate(subject, sessionID, TypeRefresh, s.refreshExpiration)
	if err != nil {
		return nil, fmt.Errorf("generate refresh token: %w", err)
	}

	return &TokenPair{
		AccessToken:      access,
		RefreshToken:     refresh,
		AccessExpiresIn:  int64(s.accessExpiration.Seconds()),
		SessionID:        sessionID,
		RefreshExpiresAt: time.Now().Add(s.refreshExpiration),
	}, nil
}

func (s *Service) ParseAccess(token string) (*Claims, error) {
	return parse(token, s.accessSecret, TypeAccess)
}

func (s *Service) ParseRefresh(token string) (*Claims, error) {
	return parse(token, s.refreshSecret, TypeRefresh)
}

type Verifier struct {
	accessSecret []byte
}

func NewVerifier(accessSecret string) (*Verifier, error) {
	if len(accessSecret) < minSecretLen {
		return nil, fmt.Errorf(
			"%w: access secret must be at least %d bytes",
			ErrInvalidConfig,
			minSecretLen,
		)
	}

	return &Verifier{accessSecret: []byte(accessSecret)}, nil
}

func (v *Verifier) ParseAccess(token string) (*Claims, error) {
	return parse(token, v.accessSecret, TypeAccess)
}

func (s *Service) AccessExpiration() time.Duration  { return s.accessExpiration }
func (s *Service) RefreshExpiration() time.Duration { return s.refreshExpiration }

func (s *Service) generate(
	subject, sessionID string,
	typ TokenType,
	ttl time.Duration,
) (string, error) {
	id, err := newID()
	if err != nil {
		return "", err
	}

	now := time.Now()

	claims := Claims{
		TokenType: typ,
		SessionID: sessionID,
		RegisteredClaims: jwtlib.RegisteredClaims{
			ID:        id,
			Subject:   subject,
			IssuedAt:  jwtlib.NewNumericDate(now),
			ExpiresAt: jwtlib.NewNumericDate(now.Add(ttl)),
		},
	}

	secret := s.accessSecret
	if typ == TypeRefresh {
		secret = s.refreshSecret
	}

	return jwtlib.NewWithClaims(
		jwtlib.SigningMethodHS256,
		claims,
	).SignedString(secret)
}

func parse(
	tokenString string,
	secret []byte,
	want TokenType,
) (*Claims, error) {
	claims := &Claims{}

	_, err := jwtlib.ParseWithClaims(
		tokenString,
		claims,
		func(*jwtlib.Token) (any, error) {
			return secret, nil
		},
		jwtlib.WithValidMethods(
			[]string{jwtlib.SigningMethodHS256.Alg()},
		),
		jwtlib.WithExpirationRequired(),
	)

	switch {
	case errors.Is(err, jwtlib.ErrTokenExpired):
		return nil, ErrTokenExpired
	case err != nil:
		return nil, fmt.Errorf("%w: %w", ErrInvalidToken, err)
	}

	if claims.TokenType != want {
		return nil, fmt.Errorf(
			"%w: unexpected token type %q",
			ErrInvalidToken,
			claims.TokenType,
		)
	}

	if claims.SessionID == "" {
		return nil, fmt.Errorf("%w: missing session id", ErrInvalidToken)
	}

	return claims, nil
}
func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token id: %w", err)
	}

	return hex.EncodeToString(b), nil
}
