package service

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
)

const shtabiumWalletAssertionTTL = 30 * time.Second

var ErrShtabiumWalletAssertion = errors.New("shtabium wallet session unavailable")

type shtabiumWalletAssertionClaims struct {
	UserID          int    `json:"uid"`
	SessionID       string `json:"sid"`
	UserAuthVersion int64  `json:"uv"`
	SessionVersion  int64  `json:"sv"`
	IdentityIssuer  string `json:"identity_issuer"`
	jwt.RegisteredClaims
}

// IssueShtabiumWalletAssertion delegates the current NewAPI session to Core.
// The caller must validate the live session and resolve issuer+subject from
// NewAPI's existing OAuth binding before issuing this short-lived assertion.
func IssueShtabiumWalletAssertion(identity AuthIdentity, issuer, subject string) (string, error) {
	key, err := hex.DecodeString(os.Getenv("SHTABIUM_CORE_WALLET_KEY"))
	if err != nil || len(key) != sha256.Size || identity.UserID <= 0 || identity.SessionID == "" || identity.UserAuthVersion <= 0 || identity.SessionVersion <= 0 || issuer == "" || subject == "" {
		return "", ErrShtabiumWalletAssertion
	}
	now := time.Now()
	claims := shtabiumWalletAssertionClaims{
		UserID: identity.UserID, SessionID: identity.SessionID,
		UserAuthVersion: identity.UserAuthVersion, SessionVersion: identity.SessionVersion, IdentityIssuer: issuer,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer: "shtabium-newapi-wallet", Subject: subject,
			Audience: jwt.ClaimStrings{"shtabium-wallet"},
			IssuedAt: jwt.NewNumericDate(now), NotBefore: jwt.NewNumericDate(now.Add(-2 * time.Second)),
			ExpiresAt: jwt.NewNumericDate(now.Add(shtabiumWalletAssertionTTL)), ID: uuid.NewString(),
		},
	}
	token, err := jwt.NewWithClaims(jwt.SigningMethodHS256, claims).SignedString(key)
	if err != nil {
		return "", ErrShtabiumWalletAssertion
	}
	return token, nil
}
