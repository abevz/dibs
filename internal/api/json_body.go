package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/abevz/dibs/internal/core"
)

const maxJSONBodyBytes = 1 << 20

func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, limit int64) bool {
	if err := readJSONBody(w, r, dst, limit); err != nil {
		writeJSONBodyError(w, err)
		return false
	}
	return true
}

func readJSONBody(w http.ResponseWriter, r *http.Request, dst any, limit int64) error {
	// Bound the entire request, including padding and malformed tails, before
	// parsing so oversized bodies consistently get 413 even when chunked.
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return err
	}
	const whitespace = " \t\r\n"
	body = bytes.TrimLeft(body, whitespace)
	if len(body) == 0 || body[0] != '{' {
		return errors.New("expected JSON object")
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if len(bytes.TrimLeft(body[dec.InputOffset():], whitespace)) != 0 {
		return errors.New("unexpected data after JSON object")
	}
	return nil
}

func writeJSONBodyError(w http.ResponseWriter, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		writeError(w, http.StatusRequestEntityTooLarge, core.ErrValidationFailed, "JSON body too large")
		return
	}
	writeError(w, http.StatusBadRequest, core.ErrValidationFailed, "invalid JSON body")
}
