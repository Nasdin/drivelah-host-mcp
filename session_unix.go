//go:build !windows

package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"os"
)

func sessionCipher() (cipher.AEAD, error) {
	key, e := base64.StdEncoding.DecodeString(os.Getenv("DRIVELAH_SESSION_KEY"))
	if e != nil || len(key) != 32 {
		return nil, errors.New("encrypted sessions require a base64 32-byte DRIVELAH_SESSION_KEY supplied by your local secret manager")
	}
	defer clear(key)
	block, e := aes.NewCipher(key)
	if e != nil {
		return nil, e
	}
	return cipher.NewGCM(block)
}
func protectSecret(b []byte) ([]byte, error) {
	g, e := sessionCipher()
	if e != nil {
		return nil, e
	}
	nonce := make([]byte, g.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	return append(append([]byte("DLAG1"), nonce...), g.Seal(nil, nonce, b, []byte("drivelah-host-session-v1"))...), nil
}
func unprotectSecret(b []byte) ([]byte, error) {
	g, e := sessionCipher()
	if e != nil {
		return nil, e
	}
	n := g.NonceSize()
	if len(b) < 5+n+g.Overhead() || string(b[:5]) != "DLAG1" {
		return nil, errors.New("invalid encrypted session")
	}
	plain, e := g.Open(nil, b[5:5+n], b[5+n:], []byte("drivelah-host-session-v1"))
	if e != nil {
		return nil, errors.New("cannot decrypt session; verify local key or sign in again")
	}
	return plain, nil
}
