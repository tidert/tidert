package channels

import (
	"crypto/sha1"
	"encoding/hex"

	"github.com/fluxrt/fluxrt/runtime/internal/application/background/daemonclient"
)

// scopeSessionToOwner makes a channel session id unique PER FluxRT user. Two
// different owners whose bots talk to the same chat (same provider+source, e.g.
// `ch-telegram-<chatid>`) would otherwise resolve to the SAME session id — the
// second owner's turn then hits "session does not belong to this user" (403).
// Suffixing with a short hash of the owner id guarantees per-user isolation
// while staying stable, so the same owner+chat keeps ONE persistent session.
func scopeSessionToOwner(sessionID, owner string) string {
	if sessionID == "" || owner == "" {
		return sessionID
	}
	sum := sha1.Sum([]byte(owner))
	return sessionID + "-u" + hex.EncodeToString(sum[:5])
}

func (a Activation) launchSession() string {
	if a.ExactSession {
		return a.Session
	}
	return scopeSessionToOwner(a.Session, a.Owner)
}

func (a Activation) ToLaunchSpec(appID string) daemonclient.LaunchSpec {
	return daemonclient.LaunchSpec{
		AppID:       appID,
		SessionID:   a.launchSession(),
		OwnerUserID: a.Owner,
		Message:     a.Message,
		EntryAgent:  a.Agent,
		Context:     a.Context,
		Model:       a.Model,
		// ReplyExplicit has no distinct implementation yet - there is no
		// mechanism for an agent to signal "this is the reply" separately
		// from its final turn output. Falling through to the same false as
		// ReplyNone silently drops every reply; treating it as ReplyAuto for
		// now means an app configured with it at least gets a response.
		WaitForReply: a.Reply == ReplyAuto || a.Reply == ReplyExplicit,
		StreamReply:  a.Reply == ReplyStream,
		TriggerEvent: a.TriggerEvent,
	}
}
