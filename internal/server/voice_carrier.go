package server

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

type numberQuery struct {
	Country  string
	AreaCode string
	Contains string
	Label    string
	Type     string
	Bundle   string
	Address  string
	Exact    string
}

type availableNumber struct {
	Number   string `json:"number"`
	Display  string `json:"display"`
	Locality string `json:"locality,omitempty"`
	Region   string `json:"region,omitempty"`
}

var twilioNumberKinds = map[string]string{"": "Local", "local": "Local", "mobile": "Mobile", "national": "National", "toll_free": "TollFree"}

type incomingCall struct {
	To, From, CallID string
}

type voiceCarrier interface {
	ID() string
	Verify(r *http.Request, fullURL string) error
	Incoming(r *http.Request) incomingCall
	Connect(w http.ResponseWriter, streamURL string, params map[string]string)
	Reject(w http.ResponseWriter, message, language string)
	Available(ctx context.Context, q numberQuery, limit int) ([]availableNumber, error)
	Buy(ctx context.Context, q numberQuery, webhookURL string) (number, ref string, err error)
	Release(ctx context.Context, ref string) error
	Transfer(ctx context.Context, callRef string, t transferSpec) error
	Configured() bool
	CallCost(ctx context.Context, callRef string) (cost callCost, settled bool, err error)
	SendSMS(ctx context.Context, from, to, body string) (ref string, err error)
	Dial(ctx context.Context, from, to, answerURL string) (ref string, err error)
	SMSCost(ctx context.Context, ref string) (usd float64, settled bool, err error)
}

var voiceCarriers = map[string]func() voiceCarrier{
	"twilio": func() voiceCarrier { return newTwilioCarrier() },
}

func carrierFor(id string) (voiceCarrier, error) {
	mk, ok := voiceCarriers[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return nil, fmt.Errorf("unknown phone carrier %q", id)
	}
	return mk(), nil
}

func carrierIDs() []string {
	var out []string
	for id := range voiceCarriers {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

type twilioCarrier struct {
	sid, token, base string
}

type carrierError struct {
	Status  int
	Message string
}

func (e *carrierError) Error() string { return fmt.Sprintf("twilio %d: %s", e.Status, e.Message) }

func (e *carrierError) refused() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != http.StatusUnauthorized && e.Status != http.StatusForbidden && e.Status != http.StatusTooManyRequests
}

const twilioAPIBase = "https://api.twilio.com"

func newTwilioCarrier() *twilioCarrier {
	c := &twilioCarrier{
		sid:   strings.TrimSpace(os.Getenv("TWILIO_ACCOUNT_SID")),
		token: strings.TrimSpace(os.Getenv("TWILIO_AUTH_TOKEN")),
		base:  strings.TrimRight(strings.TrimSpace(os.Getenv("TWILIO_API_BASE")), "/"),
	}
	if c.base == "" {
		c.base = twilioAPIBase
	}
	return c
}

func (c *twilioCarrier) ID() string { return "twilio" }

func twilioSignature(token, fullURL string, form url.Values) string {
	keys := make([]string, 0, len(form))
	for k := range form {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(fullURL)
	for _, k := range keys {
		for _, v := range form[k] {
			b.WriteString(k + v)
		}
	}
	mac := hmac.New(sha1.New, []byte(token))
	mac.Write([]byte(b.String()))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (c *twilioCarrier) Verify(r *http.Request, fullURL string) error {
	if c.token == "" {
		return errors.New("twilio is not configured")
	}
	if err := r.ParseForm(); err != nil {
		return err
	}
	if !hmac.Equal([]byte(twilioSignature(c.token, fullURL, r.PostForm)), []byte(r.Header.Get("X-Twilio-Signature"))) {
		return errors.New("bad signature")
	}
	return nil
}

func (c *twilioCarrier) Incoming(r *http.Request) incomingCall {
	return incomingCall{To: strings.TrimSpace(r.PostForm.Get("To")), From: strings.TrimSpace(r.PostForm.Get("From")), CallID: r.PostForm.Get("CallSid")}
}

type twiml struct {
	XMLName xml.Name `xml:"Response"`
	Say     *twimlSay
	Connect *twimlConnect
	Hangup  *struct{} `xml:"Hangup,omitempty"`
}

type twimlSay struct {
	Language string `xml:"language,attr,omitempty"`
	Text     string `xml:",chardata"`
}

type twimlConnect struct {
	Stream twimlStream `xml:"Stream"`
}

type twimlStream struct {
	URL    string           `xml:"url,attr"`
	Params []twimlParameter `xml:"Parameter"`
}

type twimlParameter struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

func writeTwiML(w http.ResponseWriter, doc twiml) {
	w.Header().Set("Content-Type", "text/xml")
	_, _ = w.Write([]byte(xml.Header))
	_ = xml.NewEncoder(w).Encode(doc)
}

func (c *twilioCarrier) Connect(w http.ResponseWriter, streamURL string, params map[string]string) {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var ps []twimlParameter
	for _, k := range keys {
		ps = append(ps, twimlParameter{Name: k, Value: params[k]})
	}
	writeTwiML(w, twiml{Connect: &twimlConnect{Stream: twimlStream{URL: streamURL, Params: ps}}})
}

func (c *twilioCarrier) Reject(w http.ResponseWriter, message, language string) {
	writeTwiML(w, twiml{Say: &twimlSay{Language: twilioSayLanguage(language), Text: message}, Hangup: &struct{}{}})
}

func (c *twilioCarrier) api(ctx context.Context, method, path string, form url.Values, out any) error {
	if c.sid == "" || c.token == "" {
		return errors.New("twilio is not configured on this server")
	}
	endpoint := c.base + "/2010-04-01/Accounts/" + url.PathEscape(c.sid) + path
	var body io.Reader
	if method == http.MethodGet && form != nil {
		endpoint += "?" + form.Encode()
	} else if form != nil {
		body = strings.NewReader(form.Encode())
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return err
	}
	req.SetBasicAuth(c.sid, c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(raw, &e)
		if e.Message == "" {
			e.Message = strings.TrimSpace(string(raw))
		}
		return &carrierError{Status: resp.StatusCode, Message: e.Message}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}

func (c *twilioCarrier) Available(ctx context.Context, q numberQuery, limit int) ([]availableNumber, error) {
	kind, ok := twilioNumberKinds[q.Type]
	if !ok {
		return nil, fmt.Errorf("unknown number type %q", q.Type)
	}
	search := url.Values{"VoiceEnabled": {"true"}, "PageSize": {strconv.Itoa(limit)}}
	if q.AreaCode != "" {
		search.Set("AreaCode", q.AreaCode)
	}
	if q.Contains != "" {
		search.Set("Contains", q.Contains)
	}
	var found struct {
		Numbers []struct {
			PhoneNumber  string `json:"phone_number"`
			FriendlyName string `json:"friendly_name"`
			Locality     string `json:"locality"`
			Region       string `json:"region"`
		} `json:"available_phone_numbers"`
	}
	if err := c.api(ctx, http.MethodGet, "/AvailablePhoneNumbers/"+q.Country+"/"+kind+".json", search, &found); err != nil {
		return nil, err
	}
	out := make([]availableNumber, 0, len(found.Numbers))
	for _, n := range found.Numbers {
		out = append(out, availableNumber{Number: n.PhoneNumber, Display: firstNonEmptyStr(n.FriendlyName, n.PhoneNumber), Locality: n.Locality, Region: n.Region})
	}
	return out, nil
}

func (c *twilioCarrier) pick(ctx context.Context, q numberQuery) (string, error) {
	if q.Exact != "" {
		exact := q
		exact.AreaCode, exact.Contains = "", strings.TrimPrefix(q.Exact, "+")
		if found, err := c.Available(ctx, exact, 5); err == nil {
			for _, n := range found {
				if n.Number == q.Exact {
					return n.Number, nil
				}
			}
		}
		slog.Warn("voice: the chosen number is no longer available, taking another one", "number", q.Exact, "country", q.Country)
	}
	found, err := c.Available(ctx, q, 1)
	if err != nil {
		return "", err
	}
	if len(found) == 0 {
		return "", errNoNumber
	}
	return found[0].Number, nil
}

func (c *twilioCarrier) Buy(ctx context.Context, q numberQuery, webhookURL string) (string, string, error) {
	number, err := c.pick(ctx, q)
	if err != nil {
		return "", "", err
	}
	buy := url.Values{"PhoneNumber": {number}, "VoiceUrl": {webhookURL}, "VoiceMethod": {"POST"}, "FriendlyName": {q.Label}}
	if b := q.Bundle; b != "" {
		buy.Set("BundleSid", b)
	}
	if a := q.Address; a != "" {
		buy.Set("AddressSid", a)
	}
	var bought struct {
		SID         string `json:"sid"`
		PhoneNumber string `json:"phone_number"`
	}
	if err := c.api(ctx, http.MethodPost, "/IncomingPhoneNumbers.json", buy, &bought); err != nil {
		var ce *carrierError
		if errors.As(err, &ce) && ce.refused() {
			return "", "", fmt.Errorf("%w: %s", errCannotProvision, ce.Error())
		}
		return "", "", err
	}
	return bought.PhoneNumber, bought.SID, nil
}

func (c *twilioCarrier) Release(ctx context.Context, ref string) error {
	return c.api(ctx, http.MethodDelete, "/IncomingPhoneNumbers/"+url.PathEscape(ref)+".json", nil, nil)
}

var twilioSayRegions = map[string]string{
	"fr": "fr-FR", "en": "en-US", "es": "es-ES", "de": "de-DE", "it": "it-IT", "pt": "pt-BR",
	"nl": "nl-NL", "ja": "ja-JP", "ko": "ko-KR", "zh": "cmn-CN", "ru": "ru-RU", "ar": "arb",
}

func twilioSayLanguage(lang string) string {
	lang = strings.TrimSpace(strings.ReplaceAll(lang, "_", "-"))
	if lang == "" {
		return ""
	}
	base, region, found := strings.Cut(lang, "-")
	base = strings.ToLower(base)
	if found && region != "" {
		return base + "-" + strings.ToUpper(region)
	}
	if full, ok := twilioSayRegions[base]; ok {
		return full
	}
	return base
}

type transferSpec struct {
	To         string
	WhisperURL string
	Unanswered string
	Language   string
}

func (c *twilioCarrier) Transfer(ctx context.Context, callRef string, t transferSpec) error {
	var dial bytes.Buffer
	dial.WriteString(`<Response><Dial timeout="25">`)
	if t.WhisperURL != "" {
		dial.WriteString(`<Number url="`)
		_ = xml.EscapeText(&dial, []byte(t.WhisperURL))
		dial.WriteString(`">`)
		_ = xml.EscapeText(&dial, []byte(t.To))
		dial.WriteString("</Number>")
	} else {
		_ = xml.EscapeText(&dial, []byte(t.To))
	}
	dial.WriteString("</Dial>")
	if strings.TrimSpace(t.Unanswered) != "" {
		dial.WriteString("<Say")
		if lang := twilioSayLanguage(t.Language); lang != "" {
			dial.WriteString(` language="`)
			_ = xml.EscapeText(&dial, []byte(lang))
			dial.WriteString(`"`)
		}
		dial.WriteString(">")
		_ = xml.EscapeText(&dial, []byte(t.Unanswered))
		dial.WriteString("</Say><Hangup/>")
	}
	dial.WriteString("</Response>")
	return c.api(ctx, http.MethodPost, "/Calls/"+url.PathEscape(callRef)+".json", url.Values{"Twiml": {dial.String()}}, nil)
}

func (c *twilioCarrier) Configured() bool { return c.sid != "" && c.token != "" }

func (c *twilioCarrier) Dial(ctx context.Context, from, to, answerURL string) (string, error) {
	var out struct {
		SID string `json:"sid"`
	}
	form := url.Values{"From": {from}, "To": {to}, "Url": {answerURL}, "Method": {http.MethodPost}, "Timeout": {"30"}, "MachineDetection": {"Enable"}}
	if err := c.api(ctx, http.MethodPost, "/Calls.json", form, &out); err != nil {
		return "", err
	}
	return out.SID, nil
}

type twilioMessage struct {
	SID       string  `json:"sid"`
	Status    string  `json:"status"`
	Price     *string `json:"price"`
	PriceUnit string  `json:"price_unit"`
}

func (c *twilioCarrier) SendSMS(ctx context.Context, from, to, body string) (string, error) {
	var msg twilioMessage
	if err := c.api(ctx, http.MethodPost, "/Messages.json", url.Values{"From": {from}, "To": {to}, "Body": {body}}, &msg); err != nil {
		return "", err
	}
	return msg.SID, nil
}

func (c *twilioCarrier) SMSCost(ctx context.Context, ref string) (float64, bool, error) {
	var msg twilioMessage
	if err := c.api(ctx, http.MethodGet, "/Messages/"+url.PathEscape(ref)+".json", nil, &msg); err != nil {
		return 0, false, err
	}
	if msg.Price == nil || *msg.Price == "" || (msg.PriceUnit != "" && !strings.EqualFold(msg.PriceUnit, "USD")) {
		return 0, false, nil
	}
	v, err := strconv.ParseFloat(*msg.Price, 64)
	if err != nil {
		return 0, false, nil
	}
	return math.Abs(v), true, nil
}

type twilioCall struct {
	SID       string  `json:"sid"`
	Status    string  `json:"status"`
	Price     *string `json:"price"`
	PriceUnit string  `json:"price_unit"`
	Duration  string  `json:"duration"`
}

type callCost struct {
	USD             float64
	TransferSeconds float64
}

func (c *twilioCarrier) CallCost(ctx context.Context, callRef string) (callCost, bool, error) {
	var parent twilioCall
	if err := c.api(ctx, http.MethodGet, "/Calls/"+url.PathEscape(callRef)+".json", nil, &parent); err != nil {
		return callCost{}, false, err
	}
	var children struct {
		Calls []twilioCall `json:"calls"`
	}
	if err := c.api(ctx, http.MethodGet, "/Calls.json", url.Values{"ParentCallSid": {callRef}, "PageSize": {"50"}}, &children); err != nil {
		return callCost{}, false, err
	}
	var out callCost
	total, settled := 0.0, true
	for _, leg := range children.Calls {
		if leg.Status == "completed" {
			if s, err := strconv.ParseFloat(leg.Duration, 64); err == nil {
				out.TransferSeconds += s
			}
		}
	}
	for _, leg := range append([]twilioCall{parent}, children.Calls...) {
		switch leg.Status {
		case "completed", "busy", "failed", "no-answer", "canceled":
		default:
			settled = false
		}
		if leg.Status != "completed" {
			continue
		}
		if leg.Price == nil || *leg.Price == "" || (leg.PriceUnit != "" && !strings.EqualFold(leg.PriceUnit, "USD")) {
			settled = false
			continue
		}
		v, err := strconv.ParseFloat(*leg.Price, 64)
		if err != nil {
			settled = false
			continue
		}
		total += math.Abs(v)
	}
	out.USD = total
	return out, settled, nil
}

var errNoNumber = errors.New("no number available with these criteria")

var errCannotProvision = errors.New("this number cannot be supplied")
