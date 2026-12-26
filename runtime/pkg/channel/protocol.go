// Package channel is the protocol between TideRT and a channel plugin (RFC 0004), and the SDK a plugin is written with.
package channel

import (
	"encoding/json"
	"time"
)

// Protocol is the version this code speaks. A minor version only adds methods, fields and capabilities.
var Protocol = Version{Major: 1, Minor: 3}

// Methods the host calls on a plugin.
const (
	MethodInitialize    = "initialize"
	MethodInstanceOpen  = "instance.open"
	MethodInstanceClose = "instance.close"
	MethodWebhook       = "webhook"
	MethodSend          = "send"
	MethodTyping        = "typing"
	MethodMediaFetch    = "media.fetch"
	MethodHealth        = "health"
	MethodShutdown      = "shutdown"
	// MethodConnect is for a plugin whose manifest says accounts.connect. Since 1.1.
	MethodConnect = "account.connect"
)

// Methods a plugin calls on the host.
const (
	MethodEvents   = "events"
	MethodStateGet = "state.get"
	MethodStateSet = "state.set"
)

type InitializeParams struct {
	Protocols []Version `json:"protocols"`
}

type InitializeResult struct {
	Name         string       `json:"name"`
	Version      string       `json:"version"`
	Protocol     Version      `json:"protocol"`
	Capabilities Capabilities `json:"capabilities"`
}

// Capabilities is what a channel can do. The host never asks for more.
type Capabilities struct {
	Text    TextCapability  `json:"text"`
	Inbound []PartType      `json:"inbound,omitempty"`
	Files   *FileCapability `json:"files,omitempty"`
	// Choices is nil when the platform has no buttons; the host then asks in words.
	Choices *ChoiceCapability `json:"choices,omitempty"`
	Typing  bool              `json:"typing,omitempty"`
	// TypingSeconds is how long the platform shows typing after one call. 0 means a few seconds.
	TypingSeconds int `json:"typing_seconds,omitempty"`
	// SenderID is what the ids of senders are, when an app can know them before a person writes.
	SenderID  SenderID `json:"sender_id,omitempty"`
	Templates bool     `json:"templates,omitempty"`
	// Sends are the types of messages the channel sends besides those its other capabilities announce. Since 1.3.
	Sends []MessageType `json:"sends,omitempty"`
	// Quotes says that send shows which message it answers, named by target.reply_to. Since 1.3.
	Quotes bool `json:"quotes,omitempty"`
	// ReplyWindowSeconds limits free messages after the person's last one. 0 means no limit.
	ReplyWindowSeconds int `json:"reply_window_seconds,omitempty"`
}

// SenderID is a kind of sender id.
type SenderID string

// SenderPhone means digits with the country code and nothing else: "33612345678". The host writes the numbers an app
// gives it this way.
const SenderPhone SenderID = "phone"

type TextCapability struct {
	// MaxLength is in characters. 0 means no limit.
	MaxLength int `json:"max_length,omitempty"`
}

type FileCapability struct {
	MaxBytes int64 `json:"max_bytes,omitempty"`
}

type ChoiceCapability struct {
	Max int `json:"max,omitempty"`
}

// Instance is one configured account of a channel: one number, one bot.
type Instance struct {
	ID      string            `json:"id"`
	Config  map[string]any    `json:"config,omitempty"`
	Secrets map[string]string `json:"secrets,omitempty"`
	// WebhookURL is where the platform must post for this instance.
	WebhookURL string `json:"webhook_url,omitempty"`
	// Provider is set on an account that is one of many: the instance whose settings it shares, and whose webhook may
	// take its messages.
	Provider string `json:"provider,omitempty"`
	// Shared is set on that instance. It has no account of its own: it only takes webhooks, and gives the events of each
	// account with the events call. It opens after its accounts.
	Shared bool `json:"shared,omitempty"`
	// New asks the plugin to check with the platform that the credentials own the account, once, when it is connected.
	New bool `json:"new,omitempty"`
}

// ConnectParams asks for the page on which a person connects their account, or gives what they did there.
type ConnectParams struct {
	// Config and Secrets are the settings of the provider that takes the account.
	Config  map[string]any    `json:"config,omitempty"`
	Secrets map[string]string `json:"secrets,omitempty"`
	// Answer is what the page gave to connect.finish. nil: the page is asked for.
	Answer json.RawMessage `json:"answer,omitempty"`
}

// ConnectResult is the page, or the settings of the account.
type ConnectResult struct {
	Page     *ConnectPage   `json:"page,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
}

// ConnectPage is what the channel adds to the runtime's page, which has one button.
type ConnectPage struct {
	// Button is the button's words. Empty: "Connect" and the title of the channel.
	Button string `json:"button,omitempty"`
	// Script defines connect.start, called when the button is pressed. It ends with connect.finish(answer),
	// connect.fail(words) or connect.cancel().
	Script string `json:"script"`
	// Hosts are the ones the script loads from or talks to, such as https://*.example.com.
	Hosts []string `json:"hosts,omitempty"`
}

type InstanceRef struct {
	Instance string `json:"instance"`
}

type WebhookRequest struct {
	Instance string              `json:"instance"`
	Method   string              `json:"method"`
	Path     string              `json:"path,omitempty"`
	Query    map[string][]string `json:"query,omitempty"`
	Headers  map[string][]string `json:"headers,omitempty"`
	Body     []byte              `json:"body,omitempty"`
}

type WebhookResponse struct {
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers,omitempty"`
	Body    []byte            `json:"body,omitempty"`
	// Events are stored by the host before it answers the platform.
	Events []Event `json:"events,omitempty"`
}

type EventType string

const (
	EventMessage EventType = "message"
	EventChoice  EventType = "choice"
	EventCommand EventType = "command"
	EventStatus  EventType = "status"
	// EventHuman is a message that a human of the account wrote on the platform itself, not through send. Sender is the
	// person they wrote to, and Chat is the chat with them. Since 1.2.
	EventHuman EventType = "human"
	// EventReaction is an emoji that a person put on a message, or took back. It has no parts. Since 1.3.
	EventReaction EventType = "reaction"
)

type Event struct {
	// ID is the platform's id of this event: the host drops an id it has already stored.
	ID     string    `json:"id"`
	Type   EventType `json:"type"`
	At     time.Time `json:"at"`
	Sender Party     `json:"sender"`
	Chat   Chat      `json:"chat"`
	Parts  []Part    `json:"parts,omitempty"`
	// Choice is the id of the button pressed.
	Choice  string   `json:"choice,omitempty"`
	Command *Command `json:"command,omitempty"`
	Status  *Status  `json:"status,omitempty"`
	// Reaction is set on EventReaction.
	Reaction *Reaction `json:"reaction,omitempty"`
}

type Reaction struct {
	// MessageID is the platform's id of the message: the one send returned, or the id of the event that brought it.
	MessageID string `json:"message_id"`
	// Emoji is empty when the person took their reaction back.
	Emoji string `json:"emoji,omitempty"`
}

// Author is who wrote a message of the chat.
type Author string

const (
	AuthorPerson Author = "person"
	// AuthorAccount is the account the instance serves: the agent, or the app.
	AuthorAccount Author = "account"
)

// Quote is an earlier message of the chat that a person answers.
type Quote struct {
	// MessageID is as in Reaction.
	MessageID string `json:"message_id,omitempty"`
	// Text is what the message said. Empty when the platform does not repeat it: the host looks for the message.
	Text string `json:"text,omitempty"`
	From Author `json:"from,omitempty"`
}

type Party struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

type ChatKind string

const (
	ChatPrivate ChatKind = "private"
	ChatGroup   ChatKind = "group"
)

type Chat struct {
	ID   string   `json:"id"`
	Kind ChatKind `json:"kind"`
}

type PartType string

const (
	PartText  PartType = "text"
	PartAudio PartType = "audio"
	PartImage PartType = "image"
	PartFile  PartType = "file"
)

type Part struct {
	Type PartType `json:"type"`
	Text string   `json:"text,omitempty"`
	// Ref names the media for media.fetch.
	Ref  string `json:"ref,omitempty"`
	MIME string `json:"mime,omitempty"`
	Size int64  `json:"size,omitempty"`
	Name string `json:"name,omitempty"`
	// Quote is set on the first part of a message that answers another. Since 1.3.
	Quote *Quote `json:"quote,omitempty"`
}

type Command struct {
	Name string `json:"name"`
	Args string `json:"args,omitempty"`
}

type Status struct {
	MessageID string `json:"message_id"`
	State     string `json:"state"`
	Error     string `json:"error,omitempty"`
}

type Target struct {
	ChatID string `json:"chat_id"`
	// ReplyTo is the message being answered, or reacted to: the id that send returned, or the id of the event that brought
	// it. send receives it only from a host that saw quotes, or the type reaction, announced.
	ReplyTo string `json:"reply_to,omitempty"`
}

type MessageType string

const (
	MessageText     MessageType = "text"
	MessageFile     MessageType = "file"
	MessageChoices  MessageType = "choices"
	MessageTemplate MessageType = "template"

	// These are sent only to a channel that announces them. Since 1.3.
	MessageLocation MessageType = "location"
	MessageContact  MessageType = "contact"
	// MessageSticker carries its picture in File.
	MessageSticker MessageType = "sticker"
	// MessageReaction puts Emoji on the message named by target.reply_to. Without an emoji it takes the reaction back.
	MessageReaction MessageType = "reaction"
)

type Message struct {
	Type     MessageType   `json:"type"`
	Text     string        `json:"text,omitempty"` // Markdown
	File     *OutboundFile `json:"file,omitempty"`
	Choices  []Choice      `json:"choices,omitempty"`
	Template *Template     `json:"template,omitempty"`
	Location *Location     `json:"location,omitempty"`
	Contact  *Contact      `json:"contact,omitempty"`
	Emoji    string        `json:"emoji,omitempty"`
}

type Location struct {
	Latitude  float64 `json:"latitude"`
	Longitude float64 `json:"longitude"`
	Name      string  `json:"name,omitempty"`
	Address   string  `json:"address,omitempty"`
}

type Contact struct {
	Name string `json:"name"`
	// Phone starts with + and the country code.
	Phone   string `json:"phone"`
	Email   string `json:"email,omitempty"`
	Company string `json:"company,omitempty"`
}

type OutboundFile struct {
	Path    string `json:"path"`
	Name    string `json:"name"`
	MIME    string `json:"mime,omitempty"`
	Caption string `json:"caption,omitempty"`
}

type Choice struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Template struct {
	Name     string   `json:"name"`
	Language string   `json:"language,omitempty"`
	Params   []string `json:"params,omitempty"`
}

type SendParams struct {
	Instance string  `json:"instance"`
	Target   Target  `json:"target"`
	Message  Message `json:"message"`
	// IdempotencyKey is the same on every retry of one message.
	IdempotencyKey string `json:"idempotency_key"`
}

type SendResult struct {
	MessageID string `json:"message_id,omitempty"`
}

type TypingParams struct {
	Instance string `json:"instance"`
	Target   Target `json:"target"`
}

type MediaFetchParams struct {
	Instance string `json:"instance"`
	Ref      string `json:"ref"`
	MaxBytes int64  `json:"max_bytes,omitempty"`
	// Path is the file the plugin writes, chosen by the host.
	Path string `json:"path"`
}

type Media struct {
	MIME string `json:"mime,omitempty"`
	Name string `json:"name,omitempty"`
	Size int64  `json:"size"`
}

type EventsParams struct {
	Instance string  `json:"instance"`
	Events   []Event `json:"events"`
}

type StateParams struct {
	Instance string          `json:"instance"`
	Key      string          `json:"key"`
	Value    json.RawMessage `json:"value,omitempty"`
}

type StateResult struct {
	Value json.RawMessage `json:"value,omitempty"`
}
