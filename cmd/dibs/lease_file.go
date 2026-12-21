package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type leaseFile struct {
	Version    int    `json:"version"`
	IssueID    string `json:"issue_id"`
	Token      string `json:"lease_token"`
	Generation int64  `json:"lease_generation"`
}

// Carry the validated snapshot through dispatch. Reopening the path could
// pair the generation with a different token or block on a second read.
type leaseFileKey struct{}

func usesLeaseFile() bool {
	return os.Getenv("DIBS_LEASE_TOKEN") == "" && os.Getenv("DIBS_LEASE_TOKEN_FILE") != ""
}

func lifecycleCredentials(ctx context.Context, issueID string, generation int64) (string, int64, error) {
	file, ok := ctx.Value(leaseFileKey{}).(leaseFile)
	if !ok {
		if !usesLeaseFile() {
			token, err := leaseTokenFromEnvironment()
			return token, generation, err
		}
		var err error
		file, err = readLeaseFile(issueID, generation)
		if err != nil {
			return "", 0, err
		}
	}
	if file.Generation != 0 {
		generation = file.Generation
	}
	return file.Token, generation, nil
}

func readLeaseFile(issueID string, generation int64) (leaseFile, error) {
	data, err := os.ReadFile(os.Getenv("DIBS_LEASE_TOKEN_FILE"))
	if err != nil {
		return leaseFile{}, fmt.Errorf("read DIBS_LEASE_TOKEN_FILE: %w", err)
	}
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return leaseFile{}, errors.New("DIBS_LEASE_TOKEN_FILE is empty")
	}
	if data[0] != '{' {
		return leaseFile{Token: string(data)}, nil
	}
	var file leaseFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&file) != nil || dec.Decode(new(any)) != io.EOF {
		return leaseFile{}, errors.New("invalid JSON in DIBS_LEASE_TOKEN_FILE")
	}
	switch {
	case file.Version != 1:
		return leaseFile{}, errors.New("DIBS_LEASE_TOKEN_FILE requires version 1")
	case strings.TrimSpace(file.Token) == "" || file.Generation <= 0:
		return leaseFile{}, errors.New("DIBS_LEASE_TOKEN_FILE requires lease_token and positive lease_generation")
	case file.IssueID != issueID:
		return leaseFile{}, errors.New("DIBS_LEASE_TOKEN_FILE issue_id does not match the issue argument")
	case generation != 0 && generation != file.Generation:
		return leaseFile{}, errors.New("--lease-generation does not match DIBS_LEASE_TOKEN_FILE")
	}
	return file, nil
}

func checkTokenPath(path string) error {
	if strings.TrimSpace(path) == "" || filepath.Base(path) == "." || strings.HasSuffix(path, string(os.PathSeparator)) {
		return errors.New("--token-file requires a nonempty file path")
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("--token-file already exists")
	} else if !os.IsNotExist(err) {
		return err
	}
	// Probe actual create permission, including ACLs and read-only mounts.
	f, err := os.CreateTemp(filepath.Dir(path), ".dibs-probe-*")
	if err != nil {
		return fmt.Errorf("--token-file parent: %w", err)
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

func publishLeaseFile(path string, file leaseFile) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".dibs-lease-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = f.Chmod(0600); err == nil {
		err = json.NewEncoder(f).Encode(file)
	}
	if err == nil {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	// Link makes the complete file visible only if the destination is absent.
	return os.Link(f.Name(), path)
}
