//go:build livekit

package livekit

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/livekit/protocol/auth"
	lkproto "github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
)

type Server struct {
	URL       string
	APIKey    string
	APISecret string
}

func (s Server) Configured() bool {
	return strings.TrimSpace(s.URL) != "" && s.APIKey != "" && s.APISecret != ""
}

func (s Server) apiURL() string {
	u := strings.TrimRight(strings.TrimSpace(s.URL), "/")
	switch {
	case strings.HasPrefix(u, "wss://"):
		return "https://" + strings.TrimPrefix(u, "wss://")
	case strings.HasPrefix(u, "ws://"):
		return "http://" + strings.TrimPrefix(u, "ws://")
	}
	return u
}

type RoomSpec struct {
	Name            string
	MaxParticipants int
	EmptyTimeout    time.Duration
	Departure       time.Duration
}

func (s Server) CreateRoom(ctx context.Context, spec RoomSpec) error {
	if !s.Configured() {
		return errors.New("livekit is not configured")
	}
	_, err := lksdk.NewRoomServiceClient(s.apiURL(), s.APIKey, s.APISecret).CreateRoom(ctx, &lkproto.CreateRoomRequest{
		Name:             spec.Name,
		MaxParticipants:  uint32(max(spec.MaxParticipants, 0)),
		EmptyTimeout:     uint32(spec.EmptyTimeout / time.Second),
		DepartureTimeout: uint32(spec.Departure / time.Second),
	})
	return err
}

func (s Server) DeleteRoom(ctx context.Context, name string) error {
	if !s.Configured() {
		return nil
	}
	_, err := lksdk.NewRoomServiceClient(s.apiURL(), s.APIKey, s.APISecret).DeleteRoom(ctx, &lkproto.DeleteRoomRequest{Room: name})
	return err
}

type Grant struct {
	Room     string
	Identity string
	Name     string
	TTL      time.Duration
	Sources  []lkproto.TrackSource
}

func (s Server) Token(g Grant) (string, error) {
	if !s.Configured() {
		return "", errors.New("livekit is not configured")
	}
	if g.Room == "" || g.Identity == "" {
		return "", errors.New("a room and an identity are required")
	}
	video := &auth.VideoGrant{RoomJoin: true, Room: g.Room}
	video.SetCanSubscribe(true)
	video.SetCanPublishData(false)
	video.SetCanPublish(len(g.Sources) > 0)
	if len(g.Sources) > 0 {
		video.SetCanPublishSources(g.Sources)
	}
	ttl := g.TTL
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	return auth.NewAccessToken(s.APIKey, s.APISecret).
		SetIdentity(g.Identity).
		SetName(g.Name).
		SetValidFor(ttl).
		SetVideoGrant(video).
		ToJWT()
}
