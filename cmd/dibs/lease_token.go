package main

import (
	"fmt"
	"os"
	"strings"
)

// Tokens from the environment or a file must never be copied to argv.
func leaseTokenSourceAvailable() bool {
	canonical := os.Getenv("DIBS_LEASE_TOKEN")
	return canonical != "" || os.Getenv("DIBS_LEASE_TOKEN_FILE") != ""
}

func leaseTokenFromEnvironment() (string, error) {
	canonical := os.Getenv("DIBS_LEASE_TOKEN")
	if canonical != "" {
		return canonical, nil
	}
	path := os.Getenv("DIBS_LEASE_TOKEN_FILE")
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return "", fmt.Errorf("read DIBS_LEASE_TOKEN_FILE: %w", err)
		}
		token := strings.TrimRight(string(data), "\r\n")
		if token == "" {
			return "", fmt.Errorf("DIBS_LEASE_TOKEN_FILE is empty")
		}
		return token, nil
	}
	return "", fmt.Errorf("lease token is required: use dibs issue run or DIBS_LEASE_TOKEN_FILE")
}
