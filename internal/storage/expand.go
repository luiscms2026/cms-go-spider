package storage

import (
	"encoding/json"
	"strings"
)

// ExpandChapterContentForAPI turns DB-stored paths into client-facing URLs using publicPrefix.
// Comic chapters store imageList JSON with relative "image" paths; each entry is expanded.
// Non-comic (novel) content is a single stored path. Values that are already http(s) URLs are left unchanged.
func ExpandChapterContentForAPI(typ, content, publicPrefix string) string {
	content = strings.TrimSpace(content)
	if content == "" {
		return ""
	}
	lower := strings.ToLower(content)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
		return content
	}
	if typ != "comic" {
		return PublicURL(publicPrefix, content)
	}
	var wrapper struct {
		Total       int               `json:"total"`
		PerPage     int               `json:"per_page"`
		CurrentPage int               `json:"current_page"`
		LastPage    int               `json:"last_page"`
		Data        []json.RawMessage `json:"data"`
		HasMore     bool              `json:"has_more"`
	}
	if err := json.Unmarshal([]byte(content), &wrapper); err != nil {
		return PublicURL(publicPrefix, content)
	}
	if wrapper.Data == nil {
		return PublicURL(publicPrefix, content)
	}
	for i, raw := range wrapper.Data {
		var m map[string]interface{}
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		img, _ := m["image"].(string)
		img = strings.TrimSpace(img)
		if img == "" {
			continue
		}
		exp := PublicURL(publicPrefix, img)
		m["image"] = exp
		iu, hasIU := m["image_url"].(string)
		iu = strings.TrimSpace(iu)
		if !hasIU || iu == "" {
			m["image_url"] = exp
		} else {
			iul := strings.ToLower(iu)
			if strings.HasPrefix(iul, "http://") || strings.HasPrefix(iul, "https://") {
				// keep remote image_url
			} else {
				m["image_url"] = exp
			}
		}
		b, err := json.Marshal(m)
		if err != nil {
			continue
		}
		wrapper.Data[i] = b
	}
	b, err := json.Marshal(wrapper)
	if err != nil {
		return content
	}
	return string(b)
}
