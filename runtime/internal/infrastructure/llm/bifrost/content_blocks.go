package bifrost

import (
	"encoding/base64"
	"fmt"

	schemas "github.com/maximhq/bifrost/core/schemas"

	"github.com/tidert/tidert/runtime/internal/infrastructure/llm"
)

func buildContentBlocks(m *llm.ChatMessage) []schemas.ChatContentBlock {
	if len(m.Parts) > 0 {
		out := make([]schemas.ChatContentBlock, 0, len(m.Parts))
		for i := range m.Parts {
			out = append(out, partToBlock(&m.Parts[i]))
		}
		return out
	}
	text := m.Content
	blk := schemas.ChatContentBlock{
		Type: schemas.ChatContentBlockTypeText,
		Text: &text,
	}
	if m.CacheControl != nil {
		blk.CacheControl = toBifrostCacheControl(m.CacheControl)
	}
	return []schemas.ChatContentBlock{blk}
}

func partToBlock(p *llm.ContentPart) schemas.ChatContentBlock {
	out := schemas.ChatContentBlock{}
	if p.CacheControl != nil {
		out.CacheControl = toBifrostCacheControl(p.CacheControl)
	}

	switch p.Type {
	case llm.ContentTypeText, "":
		out.Type = schemas.ChatContentBlockTypeText
		t := p.Text
		out.Text = &t

	case llm.ContentTypeImage:
		out.Type = schemas.ChatContentBlockTypeImage
		out.ImageURLStruct = &schemas.ChatInputImage{
			URL: dataOrURL(p, "image"),
		}
		if p.Detail != "" {
			out.ImageURLStruct.Detail = &p.Detail
		}

	case llm.ContentTypeAudio:
		out.Type = schemas.ChatContentBlockTypeInputAudio
		fmt := audioFormat(p.Mime)
		out.InputAudio = &schemas.ChatInputAudio{
			Data:   dataB64(p.Data),
			Format: &fmt,
		}

	case llm.ContentTypeFile:
		out.Type = schemas.ChatContentBlockTypeFile
		out.File = &schemas.ChatInputFile{
			FileData: ptrStr(dataOrURL(p, "file")),
		}

	default:
		out.Type = schemas.ChatContentBlockTypeText
		s := fmt.Sprintf("[unsupported content type: %q]", p.Type)
		out.Text = &s
	}
	return out
}

func toBifrostCacheControl(cc *llm.CacheControl) *schemas.CacheControl {
	if cc == nil {
		return nil
	}
	return &schemas.CacheControl{
		Type: schemas.CacheControlType(cc.Type),
	}
}

func dataOrURL(p *llm.ContentPart, kind string) string {
	if p.URL != "" {
		return p.URL
	}
	if len(p.Data) == 0 {
		return ""
	}
	mime := p.Mime
	if mime == "" {
		switch kind {
		case "image":
			mime = "image/png"
		default:
			mime = "application/octet-stream"
		}
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(p.Data)
}

func dataB64(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return base64.StdEncoding.EncodeToString(b)
}

func audioFormat(mime string) string {
	switch mime {
	case "audio/mpeg", "audio/mp3":
		return "mp3"
	case "audio/wav", "audio/x-wav":
		return "wav"
	case "audio/ogg":
		return "opus"
	case "audio/flac":
		return "flac"
	}
	return "wav"
}

func ptrStr(s string) *string { return &s }
