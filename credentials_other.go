//go:build !windows

package main

import (
	"context"
	"errors"
)

func promptCredentials(context.Context) (savedCredentials, error) {
	return savedCredentials{}, errors.New("use --env-file with local credentials, or login with DRIVELAH_SESSION_KEY set; the setup window is Windows-only")
}
func setupNotice(string) {}
