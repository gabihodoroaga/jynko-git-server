package desktopauth

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// GetValidIDToken returns a valid Google OIDC ID token, silently refreshing it if expired.
func GetValidIDToken(ctx context.Context) (string, error) {
	return getIDToken(ctx, false)
}

// ForceRefreshIDToken forces an immediate silent OAuth token refresh using the stored refresh token.
func ForceRefreshIDToken(ctx context.Context) (string, error) {
	return getIDToken(ctx, true)
}

func getIDToken(ctx context.Context, forceRefresh bool) (string, error) {
	creds, err := LoadCredentials()
	if err != nil {
		return "", err
	}

	// If token has more than 2 minutes of lifetime remaining (and caller didn't request forceRefresh), return cached token
	if !forceRefresh && time.Now().Add(2*time.Minute).Before(creds.ExpiresAt) && creds.IDToken != "" {
		return creds.IDToken, nil
	}

	// Token is expired or missing; perform silent background refresh using refresh token
	if creds.RefreshToken == "" {
		return "", errors.New("refresh token missing: please run 'jynko login' again")
	}

	clientID := creds.ClientID
	if clientID == "" {
		clientID = os.Getenv("JYNKO_CLIENT_ID")
	}
	if clientID == "" {
		clientID = os.Getenv("DESKTOP_CLIENT_ID")
	}
	if clientID == "" {
		clientID = DefaultClientID
	}
	if clientID == "" {
		return "", errors.New("OAuth client ID missing for token refresh: run 'jynko login' or set DESKTOP_CLIENT_ID")
	}

	clientSecret := creds.ClientSecret
	if clientSecret == "" {
		clientSecret = os.Getenv("JYNKO_CLIENT_SECRET")
	}
	if clientSecret == "" {
		clientSecret = os.Getenv("DESKTOP_CLIENT_SECRET")
	}
	if clientSecret == "" {
		clientSecret = DefaultClientSecret
	}

	conf := &oauth2.Config{
		ClientID:     clientID,
		ClientSecret: clientSecret,
		Endpoint:     google.Endpoint,
	}

	tokenSource := conf.TokenSource(ctx, &oauth2.Token{
		RefreshToken: creds.RefreshToken,
	})

	newToken, err := tokenSource.Token()
	if err != nil {
		return "", fmt.Errorf("refresh token failed: %w (try running 'jynko login')", err)
	}

	rawIDToken, _ := newToken.Extra("id_token").(string)
	if rawIDToken == "" {
		// In some rare cases Google refresh responses omit id_token unless requested or token had one.
		// If id_token is omitted on refresh, fallback to existing token if still unexpired, or error.
		if creds.IDToken != "" && time.Now().Before(creds.ExpiresAt) {
			return creds.IDToken, nil
		}
		return "", errors.New("google token endpoint did not include refreshed id_token: please run 'jynko login'")
	}

	claims, err := ParseIDTokenClaims(rawIDToken)
	if err != nil {
		return "", fmt.Errorf("parse refreshed id_token: %w", err)
	}

	creds.IDToken = rawIDToken
	creds.AccessToken = newToken.AccessToken
	creds.ExpiresAt = time.Unix(claims.ExpiresAt, 0)
	if newToken.RefreshToken != "" {
		creds.RefreshToken = newToken.RefreshToken
	}

	if err := SaveCredentials(creds); err != nil {
		return "", fmt.Errorf("save refreshed credentials: %w", err)
	}

	return creds.IDToken, nil
}
