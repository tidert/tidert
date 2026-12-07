package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/fluxrt/fluxrt/runtime/internal/llm"
	"github.com/fluxrt/fluxrt/runtime/internal/runtime/sessionstore"
)

const (
	voiceNoteMaxBytes = 16 << 20
	voiceNotePrefix   = "🎤 "
	voiceNoteFallback = "[the customer sent a voice message you cannot listen to: ask them kindly to write it]"
)

var customerTranscriber = func(d *Daemon, ctx context.Context, userID, appID string, audio []byte, format string) (string, error) {
	if d.llmClient == nil {
		return "", errors.New("transcription requires the LLM worker")
	}
	model := ""
	if d.cfg != nil {
		model = d.cfg.Voice.STTModel
	}
	if model == "" {
		model = "whisper-1"
	}
	return d.llmClient.TranscribeText(ctx, &llm.TranscribeRequest{
		Model: model, Audio: audio, Format: format, Language: d.voiceNoteLanguage(ctx, userID), UserJWT: d.wakeJWT(ctx, userID, ""),
		AppID: appID, UserID: userID, Timeout: 60 * time.Second,
	})
}

// countryVoiceLanguage is the language customers speak in a country, imposed on the transcription of
// their voice notes.
var countryVoiceLanguage = map[string]string{
	// French-speaking Africa, Europe and the Americas
	"CI": "fr", "SN": "fr", "ML": "fr", "BF": "fr", "BJ": "fr", "TG": "fr", "NE": "fr", "GN": "fr", "CM": "fr",
	"GA": "fr", "CG": "fr", "CD": "fr", "CF": "fr", "TD": "fr", "MG": "fr", "BI": "fr", "DJ": "fr", "KM": "fr",
	"RW": "fr", "HT": "fr", "FR": "fr", "BE": "fr", "CH": "fr", "LU": "fr", "MC": "fr", "CA": "fr",
	// English-speaking Africa and others
	"NG": "en", "GH": "en", "KE": "en", "UG": "en", "TZ": "en", "ZA": "en", "ZM": "en", "ZW": "en", "SL": "en",
	"LR": "en", "GM": "en", "MW": "en", "BW": "en", "NA": "en", "SS": "en", "GB": "en", "US": "en", "IE": "en",
	// Portuguese
	"BR": "pt", "AO": "pt", "MZ": "pt", "CV": "pt", "GW": "pt", "ST": "pt", "PT": "pt",
	// Arabic
	"MA": "ar", "DZ": "ar", "TN": "ar", "EG": "ar", "MR": "ar", "LY": "ar", "SD": "ar", "SA": "ar", "AE": "ar",
	// Spanish
	"ES": "es", "MX": "es", "CO": "es", "AR": "es", "PE": "es", "CL": "es", "GQ": "es",
}

// voiceNoteLanguage is the language imposed on a customer's voice note: the business's country decides (a business in
// Côte d'Ivoire is French whatever the owner's app is set to), the owner's language only when the country is
// unknown. Left to guess on a short note in Ivorian French, the transcription wrote German or Turkish (« Jetzt,
// was du hast? », « Evet, sizi zorla… ») and the agent got nonsense (27/10).
func (d *Daemon) voiceNoteLanguage(ctx context.Context, userID string) string {
	owner := ownerOf(userID)
	country := strings.ToUpper(strings.TrimSpace(d.ownerCountry(ctx, owner)))
	if country == "" {
		country = strings.ToUpper(strings.TrimSpace(d.companyAnswer(ctx, owner, "country")))
	}
	if l, ok := countryVoiceLanguage[country]; ok {
		return l
	}
	l := strings.ToLower(strings.TrimSpace(UserLocale(owner)))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	if len(l) != 2 {
		return "fr"
	}
	return l
}

func (d *Daemon) voiceNoteText(ctx context.Context, userID, appID string, audio []byte, format string) string {
	if len(audio) == 0 {
		return voiceNoteFallback
	}
	text, err := customerTranscriber(d, ctx, userID, appID, audio, format)
	text = strings.TrimSpace(text)
	if err != nil || text == "" {
		if err != nil && d.logger != nil {
			d.logger.Warn("voice note not transcribed", "user", userID, "err", err.Error())
		}
		return voiceNoteFallback
	}
	return voiceNotePrefix + customerWords(text)
}

func fetchLimited(ctx context.Context, rawURL, bearer string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("download refused: HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, voiceNoteMaxBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > voiceNoteMaxBytes {
		return nil, errors.New("voice message too long")
	}
	return data, nil
}

func (d *Daemon) whatsappVoiceText(ctx context.Context, userID, appID, token, mediaID string) string {
	text, _ := d.whatsappVoice(ctx, userID, appID, token, mediaID)
	return text
}

// whatsappVoice gives the voice message's words for the agent and keeps the
// recording for the business.
func (d *Daemon) whatsappVoice(ctx context.Context, userID, appID, token, mediaID string) (string, []sessionstore.BlobRef) {
	if mediaID == "" {
		return voiceNoteFallback, nil
	}
	var media struct {
		URL string `json:"url"`
	}
	if err := waGraph(ctx, http.MethodGet, "/"+url.PathEscape(mediaID), token, nil, &media); err != nil || media.URL == "" {
		return voiceNoteFallback, nil
	}
	audio, err := fetchLimited(ctx, media.URL, token)
	if err != nil {
		return voiceNoteFallback, nil
	}
	return d.voiceNoteText(ctx, userID, appID, audio, "ogg"), d.keptVoice(ctx, audio, "audio/ogg")
}

func (d *Daemon) keptVoice(ctx context.Context, audio []byte, mime string) []sessionstore.BlobRef {
	if ref := d.keepCustomerFile(ctx, audio, mime, ""); ref != nil {
		return []sessionstore.BlobRef{*ref}
	}
	return nil
}

func (d *Daemon) telegramVoiceText(ctx context.Context, userID, appID, token, fileID string) string {
	text, _ := d.telegramVoice(ctx, userID, appID, token, fileID)
	return text
}

func (d *Daemon) telegramVoice(ctx context.Context, userID, appID, token, fileID string) (string, []sessionstore.BlobRef) {
	if fileID == "" {
		return voiceNoteFallback, nil
	}
	var file struct {
		FilePath string `json:"file_path"`
	}
	if err := tgCall(ctx, token, "getFile", map[string]any{"file_id": fileID}, &file); err != nil || file.FilePath == "" {
		return voiceNoteFallback, nil
	}
	audio, err := fetchLimited(ctx, telegramAPIBase+"/file/bot"+url.PathEscape(token)+"/"+file.FilePath, "")
	if err != nil {
		return voiceNoteFallback, nil
	}
	format := "ogg"
	if i := strings.LastIndexByte(file.FilePath, '.'); i >= 0 {
		format = strings.ToLower(file.FilePath[i+1:])
		if format == "oga" {
			format = "ogg"
		}
	}
	return d.voiceNoteText(ctx, userID, appID, audio, format), d.keptVoice(ctx, audio, "audio/"+format)
}
