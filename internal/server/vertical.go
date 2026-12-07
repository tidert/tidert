package server

import (
	"context"

	"github.com/go-chi/chi/v5"
)

// Vertical is an application built into the daemon that brings its own HTTP
// routes and background jobs, on top of the platform. The platform never names
// a vertical: each one registers itself (registerVertical, from an init in its
// own file), and removing a vertical's files removes it from the daemon.
type Vertical interface {
	// Name identifies the vertical in logs.
	Name() string
	// MountPublic adds the vertical's unauthenticated routes to the root router.
	MountPublic(r chi.Router)
	// MountAuthed adds the vertical's routes behind the daemon's full
	// authentication and guard middleware stack.
	MountAuthed(r chi.Router)
	// Start launches the vertical's background jobs; they stop with ctx.
	Start(ctx context.Context)
}

var verticalFactories []func(*Daemon) Vertical

// registerVertical adds a vertical to every daemon built afterwards.
func registerVertical(f func(*Daemon) Vertical) {
	verticalFactories = append(verticalFactories, f)
}

// verticals returns the daemon's verticals, built once, in registration order.
func (d *Daemon) verticals() []Vertical {
	d.verticalsOnce.Do(func() {
		for _, f := range verticalFactories {
			d.verticalList = append(d.verticalList, f(d))
		}
	})
	return d.verticalList
}

func (d *Daemon) mountVerticalsPublic(r chi.Router) {
	for _, v := range d.verticals() {
		v.MountPublic(r)
	}
}

func (d *Daemon) mountVerticalsAuthed(r chi.Router) {
	for _, v := range d.verticals() {
		v.MountAuthed(r)
	}
}

func (d *Daemon) startVerticals(ctx context.Context) {
	for _, v := range d.verticals() {
		v.Start(ctx)
	}
}
