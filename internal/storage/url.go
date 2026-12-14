package storage

import (
	"net/url"
	"path/filepath"
	"strings"
)

// PublicURL joins a configured public prefix with a stored local path.
// When prefix is empty, storedPath is returned normalized with forward slashes.
func PublicURL(prefix, storedPath string) string {
	storedPath = strings.TrimSpace(storedPath)
	if storedPath == "" {
		return ""
	}
	if strings.HasPrefix(storedPath, "http://") || strings.HasPrefix(storedPath, "https://") {
		return storedPath
	}
	storedPath = filepath.ToSlash(storedPath)
	prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return storedPath
	}
	return prefix + "/" + strings.TrimLeft(storedPath, "/")
}

// CoverURLToStorePath converts cover_url values that were saved as publicPrefix+"/"+storePath
// (including values behind an optional "/files/" prefix) back to storePath only.
// If raw does not start with publicPrefix, or publicPrefix is empty, raw is returned unchanged
// (aside from StripPublicPrefix trimming rules).
func CoverURLToStorePath(publicPrefix, raw string) string {
	return StripPublicPrefix(publicPrefix, raw)
}

// StripPublicPrefix removes a configured public URL prefix from a stored or requested path.
func StripPublicPrefix(prefix, raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	prefix = strings.TrimRight(strings.TrimSpace(prefix), "/")
	if prefix == "" {
		return raw
	}
	for _, candidate := range []string{raw, strings.TrimPrefix(raw, "/files/")} {
		if strings.HasPrefix(candidate, prefix+"/") {
			return strings.TrimPrefix(candidate, prefix+"/")
		}
	}
	if parsed, err := url.Parse(raw); err == nil && parsed.Scheme != "" && parsed.Host != "" {
		if parsedPrefix, err := url.Parse(prefix); err == nil && strings.EqualFold(parsed.Host, parsedPrefix.Host) {
			path := strings.TrimPrefix(parsed.Path, "/")
			if path != "" {
				return path
			}
		}
	}
	return raw
}
