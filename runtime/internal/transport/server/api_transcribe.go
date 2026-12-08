package server

import (
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/infrastructure/llm"
)

const transcribeMaxBytes = 25 << 20

func (d *Daemon) transcribeAudio(w http.ResponseWriter, r *http.Request) {
	if d.llmClient == nil {
		writeError(w, http.StatusNotImplemented, "not_implemented", "transcription requires the LLM worker")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, transcribeMaxBytes)
	if err := r.ParseMultipartForm(transcribeMaxBytes); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_multipart", err.Error())
		return
	}
	file, header, err := r.FormFile("audio")
	if err != nil {
		file, header, err = r.FormFile("file")
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing_file", "form field 'audio' required")
		return
	}
	defer file.Close()
	audio, err := io.ReadAll(file)
	if err != nil {
		writeError(w, http.StatusBadRequest, "read_error", err.Error())
		return
	}
	if len(audio) == 0 {
		writeError(w, http.StatusBadRequest, "empty_audio", "audio payload is empty")
		return
	}

	model := d.cfg.Voice.STTModel
	if model == "" {
		model = "whisper-1"
	}
	lang := strings.TrimSpace(r.FormValue("language"))
	if i := strings.IndexByte(lang, '-'); i > 0 {
		lang = lang[:i]
	}

	text, err := d.llmClient.TranscribeText(r.Context(), &llm.TranscribeRequest{
		Model:    model,
		Audio:    audio,
		Format:   uploadAudioFormat(header.Filename, header.Header.Get("Content-Type")),
		Language: lang,
		UserJWT:  d.resolveGatewayJWT(r),
		AppID:    strings.TrimSpace(r.FormValue("app_id")),
		UserID:   userIDOf(r.Context()),
		Timeout:  60 * time.Second,
	})
	if err != nil {
		d.writeLLMError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": strings.TrimSpace(text)})
}

func uploadAudioFormat(filename, contentType string) string {
	name := strings.ToLower(filename)
	for _, ext := range []string{"webm", "mp3", "ogg", "flac", "opus", "m4a", "wav"} {
		if strings.HasSuffix(name, "."+ext) {
			return ext
		}
	}
	ct := strings.ToLower(contentType)
	switch {
	case strings.Contains(ct, "webm"):
		return "webm"
	case strings.Contains(ct, "mp4"), strings.Contains(ct, "m4a"), strings.Contains(ct, "aac"):
		return "m4a"
	case strings.Contains(ct, "mpeg"), strings.Contains(ct, "mp3"):
		return "mp3"
	case strings.Contains(ct, "ogg"), strings.Contains(ct, "opus"):
		return "ogg"
	}
	return "wav"
}
