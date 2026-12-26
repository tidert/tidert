package channelhost

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/tidert/tidert/runtime/pkg/channel"
)

var ErrReactionRefused = errors.New("this channel has no reactions")

// outbounds are the messages that carry what the app tells, in order, and what the agent must know of them. What the
// channel does not announce goes in the nearest way that it does.
func (t Tell) outbounds(caps channel.Capabilities, user string) ([]outbound, string, error) {
	if t.Reaction != nil {
		if !slices.Contains(caps.Sends, channel.MessageReaction) {
			return nil, "", ErrReactionRefused
		}
		m := channel.Message{Type: channel.MessageReaction, Emoji: *t.Reaction}
		return []outbound{{Message: m, Target: channel.Target{ReplyTo: t.ReplyTo}}}, kindWords(m), nil
	}
	var outs []outbound
	var told []string
	text := func(s string) {
		for _, m := range splitMessages(s, caps.Text.MaxLength) {
			outs = append(outs, outbound{Message: m})
		}
	}
	file := func(kind channel.MessageType, f Attachment) error {
		if caps.Files == nil || (caps.Files.MaxBytes > 0 && f.Size > caps.Files.MaxBytes) {
			return ErrFileRefused
		}
		outs = append(outs, outbound{Message: channel.Message{Type: kind}, File: &heldFile{Attachment: f, User: user}})
		return nil
	}
	if t.Text != "" {
		text(t.Text)
		told = append(told, t.Text)
	}
	for _, f := range t.Files {
		if err := file(channel.MessageFile, f); err != nil {
			return nil, "", err
		}
		told = append(told, "[File] "+f.Name)
	}
	if t.Sticker != nil {
		kind := channel.MessageFile
		if slices.Contains(caps.Sends, channel.MessageSticker) {
			kind = channel.MessageSticker
		}
		if err := file(kind, *t.Sticker); err != nil {
			return nil, "", err
		}
		told = append(told, "[Sticker] "+t.Sticker.Name)
	}
	for _, m := range []channel.Message{{Type: channel.MessageLocation, Location: t.Location}, {Type: channel.MessageContact, Contact: t.Contact}} {
		if m.Location == nil && m.Contact == nil {
			continue
		}
		if slices.Contains(caps.Sends, m.Type) {
			outs = append(outs, outbound{Message: m})
		} else {
			text(asText(m))
		}
		told = append(told, kindWords(m))
	}
	if len(outs) > 0 && caps.Quotes {
		outs[0].Target.ReplyTo = t.ReplyTo
	}
	return outs, strings.Join(told, "\n"), nil
}

// asText writes a location or a contact for a channel that sends only text.
func asText(m channel.Message) string {
	var lines []string
	if l := m.Location; l != nil {
		lines = []string{l.Name, l.Address, fmt.Sprintf("%g, %g", l.Latitude, l.Longitude)}
	}
	if c := m.Contact; c != nil {
		lines = []string{c.Name, c.Company, c.Phone, c.Email}
	}
	return strings.Join(slices.DeleteFunc(lines, func(s string) bool { return s == "" }), "\n")
}

// kindWords says to a reader what a message with neither text nor file is. It is empty for the others.
func kindWords(m channel.Message) string {
	switch m.Type {
	case channel.MessageLocation:
		return "[Location] " + strings.ReplaceAll(asText(m), "\n", ", ")
	case channel.MessageContact:
		return "[Contact] " + strings.ReplaceAll(asText(m), "\n", ", ")
	case channel.MessageReaction:
		if m.Emoji == "" {
			return "[Reaction taken back]"
		}
		return "[Reaction] " + m.Emoji
	}
	return ""
}
