package channelhost

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tidert/tidert/runtime/pkg/channel"
)

// maxFiles is how many files the runtime takes with one message.
const maxFiles = 10

// Attachment is a file the runtime holds for a person.
type Attachment struct {
	Hash string `json:"hash"`
	MIME string `json:"mime"`
	Size int64  `json:"size"`
	Name string `json:"name"`
}

// read turns the parts of a message into the text and the files of a turn. A voice note becomes its transcription. A part
// that cannot be read is said in the text, so the agent can tell the person instead of ignoring it.
func (h *Host) read(ctx context.Context, spec InstanceSpec, plugin *Supervisor, limit int64, person Person, ev channel.Event) (string, []Attachment, error) {
	var texts []string
	var files []Attachment
	var dir string
	defer func() {
		if dir != "" {
			_ = os.RemoveAll(dir)
		}
	}()
	for i, p := range ev.Parts {
		if p.Text != "" {
			texts = append(texts, p.Text)
		}
		if p.Type == channel.PartText || p.Ref == "" {
			continue
		}
		if (limit > 0 && p.Size > limit) || (p.Type != channel.PartAudio && len(files) == maxFiles) {
			texts = append(texts, unread(p))
			continue
		}
		if dir == "" {
			var err error
			if dir, err = os.MkdirTemp("", "channel-media-"); err != nil {
				return "", nil, channel.Temporary(0, "no room for a received file: %v", err)
			}
		}
		text, file, err := h.readPart(ctx, spec, plugin, limit, person, p, filepath.Join(dir, strconv.Itoa(i)))
		switch {
		case channel.IsRetryable(err) || ctx.Err() != nil:
			return "", nil, err
		case err != nil:
			h.set.Plugin.Log.Warn("channel: a received file could not be read", "instance", spec.ID, "type", p.Type, "err", err.Error())
			texts = append(texts, unread(p))
		case file != nil:
			files = append(files, *file)
		default:
			texts = append(texts, text)
		}
	}
	if len(texts) == 0 && len(files) > 0 {
		names := make([]string, len(files))
		for i, f := range files {
			if names[i] = f.Name; f.Name == "" {
				names[i] = "a file"
			}
		}
		texts = append(texts, "[The person sent "+strings.Join(names, ", ")+" without a message.]")
	}
	return strings.Join(texts, "\n"), files, nil
}

func (h *Host) readPart(ctx context.Context, spec InstanceSpec, plugin *Supervisor, limit int64, person Person, p channel.Part, path string) (string, *Attachment, error) {
	var media channel.Media
	if err := plugin.Call(ctx, channel.MethodMediaFetch, channel.MediaFetchParams{Instance: spec.ID, Ref: p.Ref, MaxBytes: limit, Path: path}, &media); err != nil {
		return "", nil, err
	}
	name, mime := p.Name, p.MIME
	if name == "" {
		name = media.Name
	}
	if mime == "" {
		mime = media.MIME
	}
	if p.Type == channel.PartAudio {
		said, err := h.runtime.Transcribe(ctx, spec.ID, spec.App, person, path, name, mime)
		if err != nil {
			return "", nil, err
		}
		return "[Voice note] " + said, nil, nil
	}
	file, err := h.runtime.Upload(ctx, spec.ID, person, path, name, mime)
	if err != nil {
		return "", nil, err
	}
	return "", &file, nil
}

func unread(p channel.Part) string {
	what := map[channel.PartType]string{channel.PartAudio: "a voice note", channel.PartImage: "an image"}[p.Type]
	if what == "" {
		what = "a file"
	}
	if p.Name != "" {
		what += " (" + p.Name + ")"
	}
	return "[The person sent " + what + " that could not be read.]"
}
