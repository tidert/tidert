//go:build !linux

package cgjail

import (
	"errors"
	"os/exec"
	"syscall"
)

type Jail struct{}

func Setup(Limits) (string, error) { return "", errors.New("cgroups are only available on linux") }

func New(string, Limits) (*Jail, error) { return nil, nil }

func (j *Jail) Attach(*exec.Cmd) {}

func (j *Jail) AttachAttr(*syscall.SysProcAttr) {}

func (j *Jail) Dir() string { return "" }

func (j *Jail) OOMKilled() bool { return false }

func (j *Jail) Close() {}

func DefaultEnvelope() Limits { return Limits{} }
