package kubeengine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
	utilexec "k8s.io/client-go/util/exec"
	"k8s.io/streaming/pkg/httpstream"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"boxfork/internal/engine"
	"boxfork/operator/api/v1alpha1"
)

// Execer runs a process in a container of a pod with its stdio attached, and
// returns when the process has ended or ctx has.
type Execer interface {
	Stream(ctx context.Context, namespace, pod, container string, argv []string, stdin io.Reader, stdout, stderr io.Writer) error
	// Session is the same for the process of a session, with a terminal or
	// without one, over a WebSocket only (session.go).
	Session(ctx context.Context, namespace, pod, container string, argv []string, s SessionIO) error
}

// RemoteExec is the exec API of Kubernetes: over a WebSocket, and over SPDY
// where the API server or a proxy in front of it cannot upgrade to one, as
// kubectl does.
type RemoteExec struct {
	Config *rest.Config
	// REST is a client of the core API group, such as
	// kubernetes.Clientset.CoreV1().RESTClient().
	REST rest.Interface
}

func (r RemoteExec) Stream(ctx context.Context, namespace, pod, container string, argv []string, stdin io.Reader, stdout, stderr io.Writer) error {
	req := r.REST.Post().Resource("pods").Namespace(namespace).Name(pod).SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{Container: container, Command: argv, Stdin: true, Stdout: true, Stderr: true}, scheme.ParameterCodec)
	ws, err := remotecommand.NewWebSocketExecutor(r.Config, "GET", req.URL().String())
	if err != nil {
		return err
	}
	spdy, err := remotecommand.NewSPDYExecutor(r.Config, "POST", req.URL())
	if err != nil {
		return err
	}
	// The test is that of kubectl, with the package of client-go: the type
	// of the error in k8s.io/apimachinery is another type, and with it no
	// command fell back.
	exec, err := remotecommand.NewFallbackExecutor(ws, spdy, func(err error) bool {
		return httpstream.IsUpgradeFailure(err) || httpstream.IsHTTPSProxyError(err)
	})
	if err != nil {
		return err
	}
	return exec.StreamWithContext(ctx, remotecommand.StreamOptions{Stdin: stdin, Stdout: stdout, Stderr: stderr})
}

// inputEndSafe is how long after its last write of input client-go can still
// write the end of the input: its deadline of 60 seconds, less room for the
// write.
const inputEndSafe = 45 * time.Second

// maxStderr is as much of a process's stderr as is kept for error messages.
const maxStderr = 16 << 10

// stderrBuf keeps the start of what a process writes to stderr.
type stderrBuf struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *stderrBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if room := maxStderr - b.buf.Len(); room > 0 {
		b.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func (b *stderrBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(b.buf.String())
}

// placed reads the Sandbox once it is on one node: while the operator moves
// it to another node, a command waits, as long as a start may take.
func (e *Engine) placed(ctx context.Context, id string) (*v1alpha1.Sandbox, error) {
	ctx, cancel := context.WithTimeout(ctx, e.cfg.StartTimeout)
	defer cancel()
	tick := time.NewTicker(e.cfg.Poll)
	defer tick.Stop()
	for {
		sb, err := e.get(ctx, id)
		if err != nil || !sb.Moving() {
			return sb, err
		}
		select {
		case <-ctx.Done():
			mv := sb.Status.Move
			e.log().Info("a command waited for a move of its sandbox past the time of a start", "sandbox", id, "from", mv.From, "message", mv.Message)
			return nil, fmt.Errorf("the sandbox moves to another node and is not there yet after %s; try the command again later", e.cfg.StartTimeout)
		case <-tick.C:
		}
	}
}

// leaves says why a command in the pod must end now: a move holds the pod,
// the sandbox is in another pod, or that cannot be seen. The node agent
// saves the files of a pod that a move holds, and keeps it paused from then
// on; what a command writes there after the save is not in the next pod. A
// command that is cut ends with an error. Its process is not killed: it is
// paused, and it runs on if the move fails. So the error says that the
// command may have run, in part or to its end, and its client runs it again
// only where that is safe. The pod stays paused until the API service has
// long seen the move: the agent resumes it only to kill it, after the next
// pod runs, or after the move failed.
//
// A sandbox that is gone, or that ended on its own, gives a goneError: its
// exec should end with its pod, but an exec of a container that the pids
// limit or the memory limit ended can stay open for minutes. The caller
// cuts it after GoneGrace.
func (e *Engine) leaves(ctx context.Context, sb *v1alpha1.Sandbox, pod *corev1.Pod) error {
	r := e.cfg.Sandboxes
	if r == nil {
		r = e.cfg.Client
	}
	var now v1alpha1.Sandbox
	if err := r.Get(ctx, client.ObjectKeyFromObject(sb), &now); err != nil {
		if apierrors.IsNotFound(err) {
			return goneError{"the sandbox was removed"}
		}
		// A move may hold the pod now.
		return fmt.Errorf("could not see whether the sandbox moves to another node (%v): the command was cut in the pod %s. "+
			"It may have run, in part or to its end: run it again only if that is safe", err, pod.Name)
	}
	if now.UID != sb.UID {
		return goneError{"the sandbox was removed, and another one of its name was made"}
	}
	if now.Status.Move.Holds(pod.UID) || now.Pod() != pod.Name {
		// The name of a node can hold its address, as on EKS: it goes to
		// the log, and the client's text names the pod alone.
		e.log().Info("a command was cut by a move of its sandbox", "sandbox", sb.Name, "pod", pod.Name, "node", pod.Spec.NodeName)
		return engine.Said{Text: fmt.Sprintf("the sandbox moves to another node: the command was cut in the pod %s, which leaves its node. "+
			"It may have run in part, and to its end if the move fails: run it again only if that is safe", pod.Name)}
	}
	if now.Status.Phase != v1alpha1.PhaseRunning {
		why := "the sandbox ended on its own (" + string(now.Status.Phase) + ")"
		if now.Status.Message != "" {
			why += ": " + now.Status.Message
		}
		return goneError{why}
	}
	return nil
}

// goneError is a sandbox that a command outlived.
type goneError struct{ why string }

func (g goneError) Error() string {
	return g.why + ", and the command in it was cut"
}

// runningPod gives a Sandbox that runs and the pod it runs in, once the
// Sandbox is on one node.
func (e *Engine) runningPod(ctx context.Context, id string) (*v1alpha1.Sandbox, *corev1.Pod, error) {
	sb, err := e.placed(ctx, id)
	if err != nil {
		return nil, nil, err
	}
	if sb.Status.Phase != v1alpha1.PhaseRunning {
		return nil, nil, fmt.Errorf("the sandbox's pod is not running (%s): %s", sb.Status.Phase, sb.Status.Message)
	}
	// The pod the operator made for it has the name of the Sandbox, with the
	// number of its moves, and the Sandbox controls it. The status names the
	// pod too, but others can write it.
	var p corev1.Pod
	if err := e.cfg.Client.Get(ctx, types.NamespacedName{Namespace: sb.Namespace, Name: sb.Pod()}, &p); err != nil {
		return nil, nil, fmt.Errorf("the sandbox's pod: %w", err)
	}
	if !metav1.IsControlledBy(&p, sb) {
		return nil, nil, fmt.Errorf("the pod %s is not the sandbox's: the Sandbox does not control it", p.Name)
	}
	return sb, &p, nil
}

// watchMove looks at the Sandbox of a stream each Poll until ctx ends, and
// calls cut once a move holds the pod, or GoneGrace after the sandbox is
// gone or ended on its own: see leaves.
func (e *Engine) watchMove(ctx context.Context, sb *v1alpha1.Sandbox, p *corev1.Pod, cut func(error)) {
	tick := time.NewTicker(e.cfg.Poll)
	defer tick.Stop()
	var goneAt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		err := e.leaves(ctx, sb, p)
		if ctx.Err() != nil {
			// The stream ended meanwhile, and the read with it.
			return
		}
		var gone goneError
		switch {
		case err == nil:
			goneAt = time.Time{}
			continue
		case errors.As(err, &gone):
			// The exec should end with its pod: it gets the time to.
			if goneAt.IsZero() {
				goneAt = time.Now()
			}
			if time.Since(goneAt) < e.cfg.GoneGrace {
				continue
			}
		}
		// A pod that went and a sandbox that moves are reasons in the words
		// of this engine; an error of the API server can name its address,
		// so it stays in the log of the API service.
		var moves engine.Said
		if errors.As(err, &gone) || errors.As(err, &moves) {
			err = engine.Said{Text: err.Error()}
		}
		cut(err)
		return
	}
}

// admitted runs an exec again while the chart's admission policy refuses
// it, for a maximum of ExecPolicyLag: the policy sees the pod of a new
// sandbox some time after the operator lists it. A refused exec moved no
// byte, so the next try starts from the same input. Any other end of the
// exec is its answer. A refusal that lasts says why: see refusedPod.
func (e *Engine) admitted(ctx context.Context, pod string, run func() error) error {
	deadline := time.Now().Add(e.cfg.ExecPolicyLag)
	for {
		err := run()
		if !deniedByPolicy(err) {
			return err
		}
		if time.Now().After(deadline) {
			return e.refusedPod(ctx, pod, err)
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(250 * time.Millisecond):
		}
	}
}

// refusedPod says why the policy still refuses an exec into pod after
// ExecPolicyLag. The list that the operator writes, which the policy
// reads, holds a bounded number of pods: a pod that the list left out gets
// a refusal of a limit. Any other pod is one that the operator has not put
// on the list: it does not run, or it cannot write the list.
func (e *Engine) refusedPod(ctx context.Context, pod string, denied error) error {
	if e.cfg.ExecList != "" {
		var set v1alpha1.SandboxPodSet
		err := e.cfg.Client.Get(ctx, types.NamespacedName{Namespace: e.cfg.Namespace, Name: e.cfg.ExecList}, &set)
		_, listed := set.Spec.Pods[pod]
		if err == nil && !listed && set.Annotations[v1alpha1.PodsLeftOut] != "" {
			return fmt.Errorf("%w: the list of the pods that the API service may run a process in is full: it holds at most %d pods, and the operator left out %s pods, among them the pod %s of this sandbox. Remove sandboxes of this release, and the pod gets on the list", engine.ErrNoRoom, v1alpha1.MaxSandboxPods, set.Annotations[v1alpha1.PodsLeftOut], pod)
		}
	}
	return fmt.Errorf("the cluster's admission policy still refuses a process in the pod %s after %s: the operator puts the pod of each sandbox on the list that the policy reads, and it has not put this one there. Check that the operator runs (%v)", pod, e.cfg.ExecPolicyLag, denied)
}

// deniedByPolicy says whether the API server refused an exec by an
// admission policy. client-go gives the refusal of the upgrade in words
// only when it fell back to SPDY, so the words are what is read.
func deniedByPolicy(err error) bool {
	return err != nil && strings.Contains(err.Error(), "forbidden: ValidatingAdmissionPolicy")
}

type closer func() error

func (c closer) Close() error { return c() }

// Exec starts a process in the sandbox's container. The exec API of
// Kubernetes has no user, environment or working directory of its own: the
// process runs as the container's user. The manager asks for root ("0")
// only to fix the name servers and to hand new volumes over, which in a pod
// of an image that runs as root, as most do, is the same.
func (e *Engine) Exec(ctx context.Context, id string, spec engine.ExecSpec) (*engine.ExecStream, error) {
	if len(spec.Env) > 0 || spec.WorkingDir != "" {
		return nil, unsupported("an exec with its own environment or working directory")
	}
	if spec.User != "" && spec.User != "0" && spec.User != "root" {
		return nil, unsupported("an exec as user " + spec.User)
	}
	sb, p, err := e.runningPod(ctx, id)
	if err != nil {
		return nil, err
	}
	pod := p.Name

	inR, inW := io.Pipe()
	var lastInput atomic.Int64
	in := sentInput{r: inR, since: &lastInput, keep: true}
	outR, outW := io.Pipe()
	errs := &stderrBuf{}
	// The process outlives ctx, as the engine's contract has it, and ends
	// when the stream is closed.
	sctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	var cut atomic.Pointer[error]
	go e.watchMove(sctx, sb, p, func(err error) {
		cut.Store(&err)
		cancel()
	})
	go func() {
		err := e.admitted(sctx, pod, func() error {
			return e.cfg.Exec.Stream(sctx, e.cfg.Namespace, pod, v1alpha1.ContainerName, spec.Argv, in, outW, errs)
		})
		var exited utilexec.ExitError
		if errors.As(err, &exited) {
			// It ran and ended. Its output ends as it would on Docker; what
			// it meant is in what it wrote.
			err = nil
		}
		if c := cut.Load(); c != nil {
			err = *c
		}
		outW.CloseWithError(err)
		inR.CloseWithError(io.ErrClosedPipe)
		cancel()
	}()
	return &engine.ExecStream{
		Stdin:  inW,
		Stdout: outR,
		Stderr: errs.String,
		// Close ends stdin first: most processes then end by themselves, and
		// their stream with them. Cutting a stream that is still open makes
		// client-go log errors, so it is cut only if the process lingers.
		//
		// Not after a long time without input. client-go writes the end of
		// the input of a WebSocket with the deadline of its last write of
		// input, 60 seconds after it, and once that write timed out the
		// heartbeat of the connection goes on for as long as the API
		// service runs. The connection for commands of a sandbox closes
		// after a minute without a command. Such an exec is cut at once, and
		// its process sees the end of its input then.
		Closer: closer(func() error {
			if last := lastInput.Load(); last != 0 && time.Since(time.Unix(0, last)) > inputEndSafe {
				cancel()
				return nil
			}
			inW.Close()
			time.AfterFunc(e.cfg.CloseGrace, cancel)
			return nil
		}),
	}, nil
}
