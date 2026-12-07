package server

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
)

func attachmentString(a map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := a[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	for _, nest := range []string{"payload", "data", "file", "location", "media"} {
		if inner, ok := a[nest].(map[string]any); ok {
			for _, k := range keys {
				if v, ok := inner[k].(string); ok && strings.TrimSpace(v) != "" {
					return strings.TrimSpace(v)
				}
			}
		}
	}
	return ""
}

func attachmentNumber(a map[string]any, keys ...string) (float64, bool) {
	read := func(m map[string]any) (float64, bool) {
		for _, k := range keys {
			switch v := m[k].(type) {
			case float64:
				return v, true
			case string:
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					return f, true
				}
			}
		}
		return 0, false
	}
	if f, ok := read(a); ok {
		return f, true
	}
	for _, nest := range []string{"payload", "data", "location", "coordinates"} {
		if inner, ok := a[nest].(map[string]any); ok {
			if f, ok := read(inner); ok {
				return f, true
			}
			if deeper, ok := inner["coordinates"].(map[string]any); ok {
				if f, ok := read(deeper); ok {
					return f, true
				}
			}
		}
	}
	return 0, false
}

func attachmentKind(a map[string]any) string {
	kind := strings.ToLower(attachmentString(a, "type", "kind", "mediaType", "media_type"))
	mime := strings.ToLower(attachmentString(a, "mimeType", "mime_type", "mimetype", "contentType", "content_type"))
	switch {
	case kind == "photo" || kind == "picture" || strings.HasPrefix(mime, "image/") && kind != "sticker":
		return "image"
	case kind == "file" || kind == "document" || strings.HasPrefix(mime, "application/") || strings.HasPrefix(mime, "text/"):
		return "document"
	case kind == "" && strings.HasPrefix(mime, "video/"):
		return "video"
	case kind == "" && strings.HasPrefix(mime, "audio/"):
		return "audio"
	case kind == "":
		if _, ok := attachmentNumber(a, "latitude", "lat"); ok {
			return "location"
		}
		return "unknown"
	}
	return kind
}

func attachmentFields(a map[string]any) string {
	keys := make([]string, 0, len(a))
	for k, v := range a {
		if inner, ok := v.(map[string]any); ok {
			sub := make([]string, 0, len(inner))
			for ik := range inner {
				sub = append(sub, ik)
			}
			sort.Strings(sub)
			keys = append(keys, k+"{"+strings.Join(sub, ",")+"}")
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func attachmentNote(kind string, a map[string]any) string {
	caption := customerWords(attachmentString(a, "caption", "title"))
	with := func(s string) string {
		if caption != "" {
			return s + " " + caption
		}
		return s
	}
	switch kind {
	case "location":
		lat, okLat := attachmentNumber(a, "latitude", "lat")
		lng, okLng := attachmentNumber(a, "longitude", "lng", "lon", "long")
		place := strings.TrimSpace(strings.Join([]string{attachmentString(a, "name"), attachmentString(a, "address")}, " "))
		if okLat && okLng {
			if place != "" {
				return fmt.Sprintf("[the customer shared a location: (%.5f, %.5f) %s]", lat, lng, place)
			}
			return fmt.Sprintf("[the customer shared a location: (%.5f, %.5f)]", lat, lng)
		}
		if place != "" {
			return "[the customer shared a location: " + place + "]"
		}
		return "[the customer shared a location we could not read: ask them for their area and address]"
	case "document", "file":
		if name := attachmentString(a, "name", "filename", "fileName", "file_name", "title"); name != "" {
			return with("[the customer sent a file: " + name + "]")
		}
		return with("[the customer sent a file]")
	case "video":
		return with("[the customer sent a video, which you cannot watch: ask them what it shows]")
	case "sticker":
		return "[the customer sent a sticker]"
	case "contact", "contacts":
		return "[the customer shared a contact: " + strings.TrimSpace(attachmentString(a, "name", "formattedName", "displayName")+" "+attachmentString(a, "phone", "phoneNumber", "wa_id")) + "]"
	case "image", "audio", "voice":
		return "[the customer sent " + withArticle(kind) + " we could not open: ask them to send it again]"
	}
	return "[the customer sent something we cannot open: ask them what it is]"
}

// withArticle puts "a" or "an" before a kind of attachment ("an image", "a voice").
func withArticle(kind string) string {
	if kind != "" && strings.ContainsRune("aeiou", rune(kind[0])) {
		return "an " + kind
	}
	return "a " + kind
}
