//go:build headless

package itest

import (
	"context"

	"github.com/grunclepug/stream/internal/itest/proto"
)

// Every output of the headless session gets this size when it is turned on.
const outputW, outputH = 1280, 720

// The outputs of a session with two, as the tests arrange them.
const (
	left  = "HEADLESS-1"
	right = "HEADLESS-2"
)

// outputManager follows river's outputs, so tests can turn them off and on
// again. river takes an output that is turned off away from swm, and gives it
// back as a new one of the same name: what swm sees when a monitor is
// unplugged and plugged back in.
type outputManager struct {
	proto.ZwlrOutputManagerV1Stub

	obj    proto.ZwlrOutputManagerV1
	serial uint32
	heads  []*outputHead
}

// namedOutput learns the name of a wl_output, for windows that ask for one.
type namedOutput struct {
	proto.WlOutputStub

	c   *client
	obj proto.WlOutput
}

func (o *namedOutput) HandleWlOutputName(ctx context.Context, name string) {
	o.c.wlOutputs[name] = o.obj
}

type outputHead struct {
	proto.ZwlrOutputHeadV1Stub

	obj     proto.ZwlrOutputHeadV1
	name    string
	enabled bool
}

func (m *outputManager) HandleZwlrOutputManagerV1Head(ctx context.Context, head proto.ZwlrOutputHeadV1) {
	h := &outputHead{obj: head}
	head.SetUserData(h)
	m.heads = append(m.heads, h)
}

func (m *outputManager) HandleZwlrOutputManagerV1Done(ctx context.Context, serial uint32) {
	m.serial = serial
}

func (h *outputHead) HandleZwlrOutputHeadV1Name(ctx context.Context, name string) { h.name = name }

func (h *outputHead) HandleZwlrOutputHeadV1Enabled(ctx context.Context, enabled int32) {
	h.enabled = enabled != 0
}

// outputConfig is the answer to an output configuration.
type outputConfig struct {
	proto.ZwlrOutputConfigurationV1Stub
	done, ok bool
}

func (r *outputConfig) HandleZwlrOutputConfigurationV1Succeeded(ctx context.Context) {
	r.done, r.ok = true, true
}

func (r *outputConfig) HandleZwlrOutputConfigurationV1Failed(ctx context.Context)    { r.done = true }
func (r *outputConfig) HandleZwlrOutputConfigurationV1Cancelled(ctx context.Context) { r.done = true }

// enableOutputs turns on just the outputs named, all in one step. Outputs keep
// their places, side by side in the order HEADLESS-1, HEADLESS-2 and so on.
func (c *client) enableOutputs(names ...string) {
	c.t.Helper()
	at := map[string]int32{}
	for _, n := range names {
		at[n] = int32(n[len(n)-1]-'1') * outputW
	}
	c.placeOutputs(at)
}

// placeOutputs turns on just the outputs named, at the given x positions.
func (c *client) placeOutputs(at map[string]int32) {
	c.t.Helper()
	c.await("river listed no outputs", func() bool { return c.outputs.serial != 0 })
	var res outputConfig
	c.do(func() {
		cfg := c.outputs.obj.CreateConfiguration(c.outputs.serial)
		cfg.SetUserData(&res)
		for _, h := range c.outputs.heads {
			x, on := at[h.name]
			if !on {
				cfg.DisableHead(h.obj)
				continue
			}
			head := cfg.EnableHead(h.obj)
			head.SetCustomMode(outputW, outputH, 0)
			head.SetPosition(x, 0)
		}
		cfg.Apply()
	})
	c.await("river did not answer the output configuration", func() bool { return res.done })
	if !res.ok {
		c.t.Fatalf("river refused to enable just the outputs %v", at)
	}
	c.await("river did not apply the output configuration", func() bool {
		for _, h := range c.outputs.heads {
			if _, on := at[h.name]; h.enabled != on {
				return false
			}
		}
		return true
	})
}
