//go:build livekit

package livekit

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"strings"
	"sync"
	"time"

	lkproto "github.com/livekit/protocol/livekit"
	lksdk "github.com/livekit/server-sdk-go/v2"
	"github.com/pion/webrtc/v4"
	"github.com/pion/webrtc/v4/pkg/media"
	"gopkg.in/hraban/opus.v2"

	"github.com/fluxrt/fluxrt/runtime/internal/application/voice"
	"github.com/fluxrt/fluxrt/runtime/internal/application/voice/codec"
	"github.com/fluxrt/fluxrt/runtime/internal/platform/safego"
)

const (
	frameDuration = 20 * time.Millisecond
	DataTopic     = "voice"
	AgentIdentity = "agent"
)

type JoinOptions struct {
	Room       string
	Caller     string
	AgentName  string
	Rate       int
	Bitrate    int
	JoinWithin time.Duration
}

type Call struct {
	opts   JoinOptions
	room   *lksdk.Room
	track  *webrtc.TrackLocalStaticSample
	ctx    context.Context
	cancel context.CancelFunc

	in  chan voice.Frame
	raw chan voice.Frame
	out chan voice.Frame

	mu      sync.Mutex
	queue   []int16
	joined  chan struct{}
	started sync.Once

	closeOnce sync.Once

	heard struct {
		sync.Mutex
		codec            string
		packets, decoded int
		failed, lost     int
		peak             float64
	}
}

func Join(ctx context.Context, srv Server, opts JoinOptions) (*Call, error) {
	if !srv.Configured() {
		return nil, errors.New("livekit is not configured")
	}
	if opts.Room == "" || opts.Caller == "" {
		return nil, errors.New("a room and a caller are required")
	}
	if opts.Rate <= 0 {
		opts.Rate = 16000
	}
	if opts.JoinWithin <= 0 {
		opts.JoinWithin = time.Minute
	}
	cctx, cancel := context.WithCancel(ctx)
	c := &Call{
		opts:   opts,
		ctx:    cctx,
		cancel: cancel,
		in:     make(chan voice.Frame, 64),
		raw:    make(chan voice.Frame, 64),
		out:    make(chan voice.Frame, 256),
		joined: make(chan struct{}),
	}

	cb := lksdk.NewRoomCallback()
	cb.OnTrackSubscribed = func(track *webrtc.TrackRemote, _ *lksdk.RemoteTrackPublication, rp *lksdk.RemoteParticipant) {
		if rp.Identity() != opts.Caller || track.Kind() != webrtc.RTPCodecTypeAudio {
			return
		}
		c.started.Do(func() {
			close(c.joined)
			safego.Go("livekit.receive", func() { c.receive(track) })
		})
	}
	cb.OnParticipantDisconnected = func(rp *lksdk.RemoteParticipant) {
		if rp.Identity() == opts.Caller {
			cancel()
		}
	}
	cb.OnDisconnected = cancel

	room, err := lksdk.ConnectToRoom(srv.URL, lksdk.ConnectInfo{
		APIKey:              srv.APIKey,
		APISecret:           srv.APISecret,
		RoomName:            opts.Room,
		ParticipantIdentity: AgentIdentity,
		ParticipantName:     opts.AgentName,
		ParticipantKind:     lksdk.ParticipantAgent,
	}, cb, lksdk.WithAutoSubscribe(true))
	if err != nil {
		cancel()
		return nil, err
	}
	c.room = room

	track, err := webrtc.NewTrackLocalStaticSample(webrtc.RTPCodecCapability{MimeType: webrtc.MimeTypeOpus, ClockRate: 48000, Channels: 2}, "agent-voice", "agent")
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	if _, err := room.LocalParticipant.PublishTrack(track, &lksdk.TrackPublicationOptions{Name: "voice", Source: lkproto.TrackSource_MICROPHONE}); err != nil {
		_ = c.Close()
		return nil, err
	}
	c.track = track

	enc, err := opus.NewEncoder(opts.Rate, 1, opus.AppVoIP)
	if err != nil {
		_ = c.Close()
		return nil, err
	}
	if opts.Bitrate > 0 {
		_ = enc.SetBitrate(opts.Bitrate)
	}
	_ = enc.SetDTX(true)
	_ = enc.SetInBandFEC(true)
	_ = enc.SetPacketLossPerc(10)

	safego.Go("livekit.forward", func() { c.forward() })
	safego.Go("livekit.collect", func() { c.collect() })
	safego.Go("livekit.send", func() { c.send(enc) })
	safego.Go("livekit.watchJoin", func() { c.watchJoin() })
	return c, nil
}

func (c *Call) ID() string              { return c.opts.Room }
func (c *Call) Caller() string          { return c.opts.Caller }
func (c *Call) In() <-chan voice.Frame  { return c.in }
func (c *Call) Out() chan<- voice.Frame { return c.out }
func (c *Call) Done() <-chan struct{}   { return c.ctx.Done() }
func (c *Call) Hangup() error           { return c.Close() }
func (c *Call) ClearPlayback()          { c.mu.Lock(); c.queue = nil; c.mu.Unlock() }
func (c *Call) Joined() <-chan struct{} { return c.joined }

func (c *Call) Notify(msg map[string]any) {
	b, err := json.Marshal(msg)
	if err != nil || c.room == nil {
		return
	}
	_ = c.room.LocalParticipant.PublishDataPacket(lksdk.UserData(b),
		lksdk.WithDataPublishReliable(true),
		lksdk.WithDataPublishTopic(DataTopic),
		lksdk.WithDataPublishDestination([]string{c.opts.Caller}))
}

func (c *Call) Close() error {
	c.closeOnce.Do(func() {
		c.heard.Lock()
		codec, packets, decoded, failed, lost, peak := c.heard.codec, c.heard.packets, c.heard.decoded, c.heard.failed, c.heard.lost, c.heard.peak
		c.heard.Unlock()
		if codec != "" {
			slog.Info("voice room: caller audio", "room", c.opts.Room, "codec", codec, "packets", packets,
				"decoded", decoded, "decode_failed", failed, "lost", lost, "peak_rms", int(peak))
		}
		c.cancel()
		if c.room != nil {
			c.room.Disconnect()
		}
	})
	return nil
}

func (c *Call) watchJoin() {
	t := time.NewTimer(c.opts.JoinWithin)
	defer t.Stop()
	select {
	case <-c.joined:
	case <-t.C:
		_ = c.Close()
	case <-c.ctx.Done():
	}
}

func (c *Call) forward() {
	defer close(c.in)
	for {
		select {
		case <-c.ctx.Done():
			return
		case f := <-c.raw:
			select {
			case c.in <- f:
			case <-c.ctx.Done():
				return
			}
		}
	}
}

func (c *Call) collect() {
	for {
		select {
		case <-c.ctx.Done():
			return
		case f, ok := <-c.out:
			if !ok {
				return
			}
			samples := f.Samples
			if f.Rate > 0 && f.Rate != c.opts.Rate {
				samples = codec.Resample(samples, f.Rate, c.opts.Rate)
			}
			c.mu.Lock()
			c.queue = append(c.queue, samples...)
			c.mu.Unlock()
		}
	}
}

func (c *Call) next(n int) ([]int16, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.queue) == 0 {
		return make([]int16, n), false
	}
	frame := make([]int16, n)
	k := copy(frame, c.queue)
	c.queue = c.queue[k:]
	if len(c.queue) == 0 {
		c.queue = nil
	}
	return frame, true
}

func (c *Call) send(enc *opus.Encoder) {
	per := c.opts.Rate * int(frameDuration/time.Millisecond) / 1000
	buf := make([]byte, 1500)
	ticker := time.NewTicker(frameDuration)
	defer ticker.Stop()
	var dropped uint16
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-ticker.C:
		}
		frame, _ := c.next(per)
		n, err := enc.Encode(frame, buf)
		if err != nil {
			continue
		}
		if n <= 2 {
			if dropped < 1<<15 {
				dropped++
			}
			continue
		}
		pkt := make([]byte, n)
		copy(pkt, buf[:n])
		if err := c.track.WriteSample(media.Sample{Data: pkt, Duration: frameDuration, PrevDroppedPackets: dropped}); err != nil {
			continue
		}
		dropped = 0
	}
}

func (c *Call) receive(track *webrtc.TrackRemote) {
	dec, err := opus.NewDecoder(c.opts.Rate, 1)
	if err != nil {
		_ = c.Close()
		return
	}
	red := strings.EqualFold(track.Codec().MimeType, "audio/red")
	c.heard.Lock()
	c.heard.codec = track.Codec().MimeType
	c.heard.Unlock()
	pcm := make([]int16, c.opts.Rate*120/1000)
	per := c.opts.Rate * int(frameDuration/time.Millisecond) / 1000
	var last uint16
	first := true
	for {
		pkt, _, err := track.ReadRTP()
		if err != nil {
			_ = c.Close()
			return
		}
		payload, previous := pkt.Payload, []byte(nil)
		c.heard.Lock()
		c.heard.packets++
		c.heard.Unlock()
		if red {
			var ok bool
			if previous, payload, ok = redBlocks(pkt.Payload); !ok {
				continue
			}
		}
		if len(payload) == 0 {
			continue
		}
		if !first {
			gap := pkt.SequenceNumber - last
			if gap == 0 || gap > 1<<15 {
				continue
			}
			switch {
			case gap == 2 && len(previous) > 0:
				if n, err := dec.Decode(previous, pcm); err == nil && n > 0 {
					c.push(pcm[:n])
				}
			case gap == 2:
				if err := dec.DecodeFEC(payload, pcm[:per]); err == nil {
					c.push(pcm[:per])
				}
			case gap > 2:
				c.heard.Lock()
				c.heard.lost += int(gap - 1)
				c.heard.Unlock()
				for i := 0; i < int(min(gap-1, 3)); i++ {
					if err := dec.DecodePLC(pcm[:per]); err == nil {
						c.push(pcm[:per])
					}
				}
			}
		}
		first = false
		last = pkt.SequenceNumber
		n, err := dec.Decode(payload, pcm)
		if err != nil || n <= 0 {
			c.heard.Lock()
			c.heard.failed++
			c.heard.Unlock()
			continue
		}
		level := rms(pcm[:n])
		c.heard.Lock()
		c.heard.decoded++
		c.heard.peak = max(c.heard.peak, level)
		c.heard.Unlock()
		c.push(pcm[:n])
	}
}

func rms(s []int16) float64 {
	if len(s) == 0 {
		return 0
	}
	var sum float64
	for _, v := range s {
		sum += float64(v) * float64(v)
	}
	return math.Sqrt(sum / float64(len(s)))
}

func redBlocks(p []byte) (previous, primary []byte, ok bool) {
	var lengths []int
	i := 0
	for {
		if i >= len(p) {
			return nil, nil, false
		}
		if p[i]&0x80 == 0 {
			i++
			break
		}
		if i+4 > len(p) {
			return nil, nil, false
		}
		lengths = append(lengths, int(p[i+2]&0x03)<<8|int(p[i+3]))
		i += 4
	}
	for _, l := range lengths {
		if i+l > len(p) {
			return nil, nil, false
		}
		previous = p[i : i+l]
		i += l
	}
	return previous, p[i:], true
}

func (c *Call) push(samples []int16) {
	f := voice.Frame{Samples: append([]int16(nil), samples...), Rate: c.opts.Rate}
	select {
	case c.raw <- f:
	case <-c.ctx.Done():
	}
}

var (
	_ voice.Call            = (*Call)(nil)
	_ voice.LiveNotifier    = (*Call)(nil)
	_ voice.PlaybackClearer = (*Call)(nil)
)
