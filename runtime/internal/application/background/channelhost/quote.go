package channelhost

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"

	cq "github.com/tidert/tidert/runtime/internal/application/background/channelqueue"
	"github.com/tidert/tidert/runtime/pkg/channel"
)

// authorHuman is the human of the business who wrote on the platform itself.
const authorHuman channel.Author = "human"

// withQuotes finds the words of the messages that a person answers, when the platform does not repeat them. A message
// that answers no other is not looked at further.
func (h *Host) withQuotes(ctx context.Context, it cq.Item, ev channel.Event) (channel.Event, error) {
	copied := false
	for i, p := range ev.Parts {
		if p.Quote == nil || p.Quote.Text != "" {
			continue
		}
		found, _, err := h.earlier(ctx, it, *p.Quote)
		if err != nil {
			return ev, err
		}
		if !copied {
			ev.Parts, copied = slices.Clone(ev.Parts), true
		}
		ev.Parts[i].Quote = &found
	}
	return ev, nil
}

// earlier reads a message of the chat. The id is the client_message_id of one the app sent.
func (h *Host) earlier(ctx context.Context, it cq.Item, q channel.Quote) (channel.Quote, string, error) {
	past, err := h.queue.Message(ctx, it.Instance, it.Sender, q.MessageID)
	if err != nil {
		return q, "", channel.Temporary(0, "an earlier message could not be read")
	}
	if past == nil {
		return q, "", nil
	}
	if past.Direction == cq.Outbound {
		var out outbound
		if json.Unmarshal(past.Payload, &out) != nil {
			return q, "", nil
		}
		q.From, q.Text = channel.AuthorAccount, out.words()
		if past.Held && out.Template != nil {
			q.Text = templateWords(*out.Template) // the person has only the invitation
		}
		return q, out.ID, nil
	}
	var ev channel.Event
	if json.Unmarshal(past.Payload, &ev) != nil {
		return q, "", nil
	}
	if q.From, q.Text = channel.AuthorPerson, wordsOf(ev); ev.Type == channel.EventHuman {
		q.From = authorHuman
	}
	return q, "", nil
}

// words is what a message sent says to a reader.
func (o outbound) words() string {
	var words []string
	if o.Message.Text != "" {
		words = append(words, o.Message.Text)
	}
	if o.File != nil {
		words = append(words, "[File] "+o.File.Name)
	}
	if t := o.Message.Template; t != nil {
		words = append(words, templateWords(*t))
	}
	if kind := kindWords(o.Message); kind != "" {
		words = append(words, kind)
	}
	return strings.Join(words, "\n")
}

func templateWords(t channel.Template) string {
	return "[Template " + t.Name + "] " + strings.Join(t.Params, ", ")
}

// about names an earlier message for the agent, on one line.
func about(q channel.Quote) string {
	whose := map[channel.Author]string{
		channel.AuthorAccount: "your message", channel.AuthorPerson: "their own message", authorHuman: "the message of a human of the business",
	}[q.From]
	whose = cmp.Or(whose, "an earlier message")
	if q.Text == "" {
		return whose + ", whose words are not available"
	}
	return whose + ": " + strconv.Quote(q.Text)
}

func quoteWords(q channel.Quote) string { return "[They reply to " + about(q) + "]" }

// reacted keeps a reaction for the agent to read with the person's next message: it calls for no answer by itself.
func (h *Host) reacted(ctx context.Context, spec InstanceSpec, it cq.Item, ev channel.Event) ([]cq.NewItem, error) {
	if ev.Chat.Kind == channel.ChatGroup || ev.Reaction == nil {
		return nil, nil
	}
	to, id, err := h.earlier(ctx, it, channel.Quote{MessageID: ev.Reaction.MessageID})
	if err != nil {
		return nil, err
	}
	emoji := strings.Join(strings.Fields(ev.Reaction.Emoji), " ")
	said := "The person reacted " + emoji + " to " + about(to)
	if emoji == "" {
		said = "The person took back their reaction to " + about(to)
	}
	entry := cq.ToldEntry{By: cq.ToldByReaction, ID: strconv.FormatUint(it.ID, 10), Text: said}
	if err := h.queue.Note(ctx, it.Instance, it.Sender, h.set.ToldBytes, entry); err != nil {
		return nil, channel.Temporary(0, "the reaction could not be kept for the agent")
	}
	at := ev.At
	if at.IsZero() {
		at = time.Now().UTC()
	}
	told := &resolvedEvent{ID: ev.ID, Type: ev.Type, At: at, Reaction: &resolvedReaction{Emoji: emoji, To: resolvedQuote{MessageID: to.MessageID, From: to.From, Text: to.Text, ID: id}}}
	return h.event(spec, ev.Chat.ID, it.Sender, ev.ID, appEvent{Type: eventReaction, At: at, Message: told}), nil
}
