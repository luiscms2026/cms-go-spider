package novelcontent

import (
	"encoding/base64"
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	MagicPrefix = "44CA44CA"
	ChunkSep    = "44CC"
)

var ErrEmpty = errors.New("empty novel content")

// Decode decodes XJMH CDN .data novel payloads into UTF-8 plaintext/HTML.
// Format: optional "44CA44CA" prefix, then one or more standard Base64 chunks separated by "44CC".
func Decode(raw []byte) ([]byte, error) {
	s := strings.TrimSpace(string(raw))
	if s == "" {
		return nil, ErrEmpty
	}
	if strings.HasPrefix(s, "<?xml") || strings.Contains(s, "<Error>") {
		return nil, errors.New("novel content download returned error xml")
	}
	if strings.HasPrefix(s, MagicPrefix) {
		s = strings.TrimPrefix(s, MagicPrefix)
	}
	parts := strings.Split(s, ChunkSep)
	var b strings.Builder
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		decoded, err := base64.StdEncoding.DecodeString(part)
		if err != nil {
			decoded, err = base64.RawStdEncoding.DecodeString(part)
			if err != nil {
				return nil, err
			}
		}
		if len(decoded) == 0 {
			continue
		}
		if !utf8.Valid(decoded) {
			return nil, errors.New("novel content is not valid utf-8 after base64 decode")
		}
		b.Write(decoded)
	}
	out := []byte(b.String())
	if len(out) == 0 {
		return nil, ErrEmpty
	}
	return out, nil
}

// NeedsDecode reports whether raw bytes look like an encoded XJMH .data envelope.
func NeedsDecode(raw []byte) bool {
	s := strings.TrimSpace(string(raw))
	if strings.HasPrefix(s, MagicPrefix) {
		return true
	}
	if len(s) < 16 {
		return false
	}
	// Plain UTF-8 chapter text (already decoded).
	if utf8.Valid(raw) {
		for _, r := range s {
			if r > 127 {
				return false
			}
		}
	}
	return false
}
