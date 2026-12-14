// Package apitest runs the daemon's real API on an in-memory engine, for
// tests of everything that talks to it: the Go client, the CLI, the MCP
// server and the SDKs. Sandboxes there are not isolated at all: commands run
// as ordinary processes of this machine and paths are this machine's paths.
package apitest

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"boxfork/internal/api"
	"boxfork/internal/engine"
	"boxfork/internal/engine/enginetest"
	"boxfork/internal/gpu"
	"boxfork/internal/sandbox"
	"boxfork/internal/tools"
)

// Key is the API key of every test daemon.
const Key = "abx_test_key_0123456789abcdef"

// Image is the test daemon's default image.
const Image = "ubuntu:24.04"

// Prober stands in for the machine's GPU driver.
type Prober struct {
	devices []gpu.Device
	mu      sync.Mutex
	gone    map[string]bool
}

func (p *Prober) Devices(context.Context) ([]gpu.Device, error) { return p.devices, nil }

// Usage lists every device, idle ones too, as nvidia-smi does, except those
// made to disappear with SetGone.
func (p *Prober) Usage(context.Context) (map[string]gpu.Usage, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[string]gpu.Usage, len(p.devices))
	for _, d := range p.devices {
		if !p.gone[d.UUID] {
			out[d.UUID] = gpu.Usage{}
		}
	}
	return out, nil
}

// SetGone makes the driver stop listing a device, or list it again.
func (p *Prober) SetGone(uuid string, gone bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gone == nil {
		p.gone = map[string]bool{}
	}
	p.gone[uuid] = gone
}

// Daemon is a test daemon's parts.
type Daemon struct {
	// MetadataBlocked is what the daemon reports about the machine's
	// firewall; a test sets it.
	MetadataBlocked atomic.Bool

	Server  *api.Server
	Manager *sandbox.Manager
	Engine  *enginetest.Fake
	// GPUs is nil on a daemon without any.
	GPUs *gpu.Allocator
	// Driver is the pretend GPU driver; its devices are GPU-0, GPU-1, ...
	Driver *Prober

	ahead atomic.Int64
}

// Close stops the daemon as a stop of boxfork serve does, before its API:
// it ends the sessions, and after it no write of state that a session
// started lands in the folder of the daemon. Each such write is done when
// Close returns, or never begins. A test calls it before its server closes
// and its folder is removed: the server does not wait for a session, whose
// connection is no longer a request of it.
func (d *Daemon) Close() { d.Manager.EndSessions(context.Background()) }

// Advance moves the daemon's clock forward.
func (d *Daemon) Advance(by time.Duration) { d.ahead.Add(int64(by)) }

// New builds a daemon with that many pretend GPUs, keeping its state and
// scratch files under dir.
func New(dir string, gpus int) (*Daemon, error) { return NewLimited(dir, gpus, 0) }

// NewLimited is New with a longest sandbox life, as --max-timeout gives a
// daemon one. Zero means no limit.
func NewLimited(dir string, gpus int, maxTimeout time.Duration) (*Daemon, error) {
	return NewWith(dir, Options{GPUs: gpus, MaxTimeout: maxTimeout})
}

// NewSuspending is New for a daemon that suspends a sandbox with GPUs once
// it has sat idle that long, as --gpu-idle-suspend makes the daemon do.
func NewSuspending(dir string, gpus int, idle time.Duration) (*Daemon, error) {
	return NewWith(dir, Options{GPUs: gpus, GPUIdleSuspend: idle})
}

// Options are the settings of a test daemon that a test can choose.
type Options struct {
	GPUs int
	// MaxTimeout is the longest sandbox life; zero means no limit.
	MaxTimeout time.Duration
	// GPUIdleSuspend is what --gpu-idle-suspend sets; zero, the test daemon
	// suspends only when its test asks.
	GPUIdleSuspend time.Duration
	// AllowTrusted is --allow-trusted: a request can ask for a trusted
	// sandbox.
	AllowTrusted bool
	// Engine is the engine of a daemon before this one on the same
	// folder: with it, the daemon is that daemon started again, and finds
	// its sandboxes. Nil gives a new engine.
	Engine *enginetest.Fake
	// MaxSessions is --max-sessions; zero is the daemon's own default.
	MaxSessions int
}

// NewWith builds a daemon with those settings, keeping its state and
// scratch files under dir.
func NewWith(dir string, o Options) (*Daemon, error) {
	gpus, maxTimeout := o.GPUs, o.MaxTimeout
	var alloc *gpu.Allocator
	driver := &Prober{}
	if gpus > 0 {
		for i := 0; i < gpus; i++ {
			driver.devices = append(driver.devices, gpu.Device{Index: i, UUID: fmt.Sprintf("GPU-%d", i), Name: "NVIDIA A100", MemoryMB: 40960})
		}
		var err error
		if alloc, err = gpu.NewAllocator(context.Background(), driver, 0); err != nil {
			return nil, err
		}
	}
	eng := o.Engine
	if eng == nil {
		eng = enginetest.New(Image, "python:3.12")
		// One that keeps its data in a volume of its own, as database
		// images do.
		eng.SetImage("postgres:17", engine.Image{Volumes: []string{"/var/lib/postgresql/data"}, Layers: 14})
	}
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	d := &Daemon{Engine: eng, GPUs: alloc, Driver: driver}
	mgr, err := sandbox.New(context.Background(), sandbox.Config{
		Engine:         eng,
		GPUs:           alloc,
		MaxTimeout:     maxTimeout,
		GPUIdleSuspend: o.GPUIdleSuspend,
		AllowTrusted:   o.AllowTrusted,
		MaxSessions:    o.MaxSessions,
		Helper:         func(string) ([]byte, error) { return []byte("helper"), nil },
		StatePath:      filepath.Join(dir, "state.json"),
		Log:            log,
		Now:            func() time.Time { return time.Now().Add(time.Duration(d.ahead.Load())) },
	})
	if err != nil {
		return nil, err
	}
	// Sandboxes here share this machine's filesystem, so scratch files must
	// not land in its /tmp.
	tools.ScratchDir = dir
	srv := &api.Server{
		Manager: mgr, GPUs: alloc, Key: Key, Log: log, MetadataBlocked: d.MetadataBlocked.Load,
		Info: api.Info{Version: "test", Isolation: sandbox.IsolationContainer, NetworkIsolated: true, Snapshots: true, Engine: "fake", EngineVersion: "0", GPUs: gpus, AllowTrusted: o.AllowTrusted},
	}
	d.Server, d.Manager = srv, mgr
	return d, nil
}
