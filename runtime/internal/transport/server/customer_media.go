package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/tidert/tidert/runtime/internal/application/sessionstore"
)

const customerPhotoText = "[the customer sent a photo]"

func (d *Daemon) keepCustomerImage(ctx context.Context, data []byte) *sessionstore.BlobRef {
	if d.blobStore == nil || len(data) == 0 {
		return nil
	}
	mime := http.DetectContentType(data)
	if !strings.HasPrefix(mime, "image/") {
		return nil
	}
	ref, err := d.blobStore.Put(ctx, mime, bytes.NewReader(data))
	if err != nil {
		return nil
	}
	return &ref
}

func telegramFile(ctx context.Context, token, fileID string) ([]byte, error) {
	if fileID == "" {
		return nil, errors.New("no file")
	}
	var file struct {
		FilePath string `json:"file_path"`
	}
	if err := tgCall(ctx, token, "getFile", map[string]any{"file_id": fileID}, &file); err != nil || file.FilePath == "" {
		return nil, errors.New("file not found")
	}
	return fetchLimited(ctx, telegramAPIBase+"/file/bot"+url.PathEscape(token)+"/"+file.FilePath, "")
}

func whatsappMedia(ctx context.Context, token, mediaID string) ([]byte, error) {
	if mediaID == "" {
		return nil, errors.New("no media")
	}
	var media struct {
		URL string `json:"url"`
	}
	if err := waGraph(ctx, http.MethodGet, "/"+url.PathEscape(mediaID), token, nil, &media); err != nil || media.URL == "" {
		return nil, errors.New("media not found")
	}
	return fetchLimited(ctx, media.URL, token)
}

func telegramLargestPhoto(photos []map[string]any) string {
	best, size := "", -1.0
	for _, p := range photos {
		id, _ := p["file_id"].(string)
		w, _ := p["width"].(float64)
		h, _ := p["height"].(float64)
		if id != "" && w*h > size {
			best, size = id, w*h
		}
	}
	return best
}

func photoText(caption string) string {
	if c := strings.TrimSpace(caption); c != "" {
		return customerPhotoText + " " + c
	}
	return customerPhotoText
}
