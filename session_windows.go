//go:build windows

package main

import (
	"errors"
	"golang.org/x/sys/windows"
	"unsafe"
)

// DPAPI binds session ciphertext to the current Windows user and machine.
func protectSecret(b []byte) ([]byte, error) {
	if len(b) == 0 {
		return nil, errors.New("empty session")
	}
	in := windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
	var out windows.DataBlob
	if e := windows.CryptProtectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); e != nil {
		return nil, errors.New("Windows session encryption failed")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	return append([]byte("DLDP1"), unsafe.Slice(out.Data, out.Size)...), nil
}
func unprotectSecret(b []byte) ([]byte, error) {
	if len(b) <= 5 || string(b[:5]) != "DLDP1" {
		return nil, errors.New("invalid Windows session format")
	}
	in := windows.DataBlob{Size: uint32(len(b) - 5), Data: &b[5]}
	var out windows.DataBlob
	if e := windows.CryptUnprotectData(&in, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &out); e != nil {
		return nil, errors.New("session belongs to another Windows account or machine; sign in again")
	}
	defer windows.LocalFree(windows.Handle(unsafe.Pointer(out.Data)))
	data := unsafe.Slice(out.Data, out.Size)
	plain := append([]byte(nil), data...)
	clear(data)
	return plain, nil
}
