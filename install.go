package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
)

func installLocal(dir string) (string, error) {
	src, e := os.Executable()
	if e != nil {
		return "", e
	}
	data, e := os.ReadFile(src)
	if e != nil {
		return "", errors.New("cannot read installer executable")
	}
	if e = os.MkdirAll(dir, 0700); e != nil {
		return "", e
	}
	target := filepath.Join(dir, "drivelah-host.exe")
	if e = os.WriteFile(target, data, 0700); e != nil {
		return "", errors.New("cannot install; close running Drive lah MCP processes and retry")
	}
	config := map[string]any{"mcpServers": map[string]any{"drivelah-host": map[string]any{"command": target, "args": []string{"--enable-live-reads", "mcp"}}}}
	b, _ := json.MarshalIndent(config, "", "  ")
	files := map[string][]byte{"mcp-config.json": b, "Sign in.cmd": []byte("@echo off\r\n\"%~dp0drivelah-host.exe\" setup\r\nif errorlevel 1 pause\r\n"), "Check status.cmd": []byte("@echo off\r\n\"%~dp0drivelah-host.exe\" status\r\npause\r\n")}
	for name, body := range files {
		if e = os.WriteFile(filepath.Join(dir, name), body, 0600); e != nil {
			return "", e
		}
	}
	return dir, nil
}
