package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"strings"
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// Render-worker isolation: GDI rendering loads part of the printer
// driver into the calling process, so a driver crash or hang in the
// service would take sharing down with it. Each job therefore renders
// in a supervised child process (`worker render`, the same executable)
// and the service only supervises it.
//
// What crosses the process boundary, per job, on the child's stdin:
// one JSON header line (printer, MIME type, print options, render
// settings, folder destination) followed by the raw document bytes.
// The child writes one JSON result line on stdout; its stderr is the
// log. Nothing else is shared: capability queries, supplies and status
// stay in the service, and the child starts from a fresh backend each
// job, so no driver state survives between jobs.

// DefaultWorkerTimeout bounds one job's render. It is generous because
// the worker also waits for the Windows spool job to finish, and a
// printer waiting for paper looks exactly like a hung driver; the
// timeout exists to kill a truly stuck child, not to rush printing.
const DefaultWorkerTimeout = 30 * time.Minute

// maxWorkerDocument bounds the document a worker accepts, matching the
// IPP layer's own document limit headroom.
const maxWorkerDocument = 512 << 20

// workerSpec is the JSON header of one render job.
type workerSpec struct {
	Printer  string            `json:"printer,omitempty"`
	Mime     string            `json:"mime"`
	Options  core.PrintOptions `json:"options"`
	MaxDPI   int               `json:"max_dpi"`
	Reverse  bool              `json:"reverse_pages"`
	AutoFit  bool              `json:"auto_rotate_to_fit"`
	Folder   string            `json:"folder,omitempty"`
	JobName  string            `json:"job_name,omitempty"`
	DocBytes int               `json:"doc_bytes"`
}

// workerResult is the JSON line the child writes when the job ends.
type workerResult struct {
	OK     bool   `json:"ok"`
	Error  string `json:"error,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Call   string `json:"call,omitempty"`
	Reason string `json:"reason,omitempty"`
}

// renderSupervisor runs render jobs in child processes.
type renderSupervisor struct {
	exe     string
	timeout time.Duration
	// command builds the child process; tests replace it with a fake
	// worker. Nil means `exe worker render`.
	command func(ctx context.Context) *exec.Cmd
}

func (s *renderSupervisor) run(ctx context.Context, spec workerSpec, doc []byte) error {
	spec.DocBytes = len(doc)
	header, err := json.Marshal(spec)
	if err != nil {
		return err
	}
	timeout := s.timeout
	if timeout <= 0 {
		timeout = DefaultWorkerTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var cmd *exec.Cmd
	if s.command != nil {
		cmd = s.command(ctx)
	} else {
		cmd = exec.CommandContext(ctx, s.exe, "worker", "render")
	}
	cmd.Stdin = io.MultiReader(bytes.NewReader(append(header, '\n')), bytes.NewReader(doc))
	// Bounded: a chatty or looping driver must not grow the service's
	// memory without limit. Only the tail is kept, which is where the
	// result line and the last error live.
	stdout := &tailBuffer{limit: 64 << 10}
	stderr := &tailBuffer{limit: 64 << 10}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	runErr := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		slog.Default().With("component", "worker").Warn("render worker timed out; killed",
			"printer", spec.Printer, "timeout", timeout.String())
		return fmt.Errorf("printing to %s timed out after %s and was stopped", spec.Printer, timeout)
	}
	if ctx.Err() == context.Canceled {
		return context.Canceled
	}
	result := parseWorkerResult(stdout.Bytes())
	if result.OK && runErr == nil {
		return nil
	}
	if result.Error != "" {
		return result.err(spec.Printer)
	}
	detail := strings.TrimSpace(stderr.String())
	if detail != "" {
		lines := strings.Split(detail, "\n")
		detail = lines[len(lines)-1]
	}
	if runErr != nil {
		return fmt.Errorf("render worker for %s failed: %v %s", spec.Printer, runErr, detail)
	}
	return fmt.Errorf("render worker for %s failed: %s", spec.Printer, detail)
}

// tailBuffer keeps only the last limit bytes written to it.
type tailBuffer struct {
	limit int
	buf   []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.buf = append(b.buf, p...)
	if len(b.buf) > b.limit {
		b.buf = append([]byte(nil), b.buf[len(b.buf)-b.limit:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte  { return b.buf }
func (b *tailBuffer) String() string { return string(b.buf) }

func parseWorkerResult(data []byte) workerResult {
	var result workerResult
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if line == "" {
			continue
		}
		_ = json.Unmarshal([]byte(line), &result)
	}
	return result
}

// err rebuilds the backend error the worker reported, so IPP failure
// reasons read the same as in-process rendering.
func (r workerResult) err(printer string) error {
	if r.Kind != "" {
		return &winspool.BackendError{
			Kind: winspool.ErrorKind(r.Kind), Printer: printer,
			Call: r.Call, Reason: r.Reason,
		}
	}
	return errors.New(r.Error)
}

// RunWorker is the `worker render` entry point: read one job spec and
// document from stdin, render it with a fresh backend, write the
// result line to stdout. It returns the process exit code.
func RunWorker(stdin io.Reader, stdout io.Writer) int {
	result := runWorkerJob(stdin)
	data, _ := json.Marshal(result)
	fmt.Fprintln(stdout, string(data))
	if result.OK {
		return 0
	}
	return 1
}

func runWorkerJob(stdin io.Reader) workerResult {
	reader := bufio.NewReader(stdin)
	header, err := reader.ReadBytes('\n')
	if err != nil {
		return workerResult{Error: "read job spec: " + err.Error()}
	}
	var spec workerSpec
	if err := json.Unmarshal(header, &spec); err != nil {
		return workerResult{Error: "unreadable job spec: " + err.Error()}
	}
	if spec.DocBytes < 0 || spec.DocBytes > maxWorkerDocument {
		return workerResult{Error: fmt.Sprintf("document size %d out of range", spec.DocBytes)}
	}
	doc := make([]byte, spec.DocBytes)
	if _, err := io.ReadFull(reader, doc); err != nil {
		return workerResult{Error: "read document: " + err.Error()}
	}
	backend := winspool.NewSystemBackend()
	backend.SetRenderSettings(winspool.RenderSettings{
		MaxDPI: spec.MaxDPI, ReversePages: spec.Reverse, AutoRotateToFit: spec.AutoFit,
	})
	ctx := context.Background()
	if spec.Folder != "" {
		err = backend.SpoolFolderJobContext(ctx, doc, spec.Mime, spec.Options, spec.Folder, spec.JobName)
	} else {
		err = backend.SpoolJobContext(ctx, spec.Printer, doc, spec.Mime, spec.Options)
	}
	if err != nil {
		result := workerResult{Error: err.Error()}
		var backendErr *winspool.BackendError
		if errors.As(err, &backendErr) {
			result.Kind = string(backendErr.Kind)
			result.Call = backendErr.Call
			result.Reason = backendErr.Reason
		}
		return result
	}
	return workerResult{OK: true}
}

// workerSpooler is the spooler the IPP layer calls when worker
// isolation is on. Capability, supply and status queries pass through
// to the embedded backend in-process; only spooling crosses to a child.
type workerSpooler struct {
	winspool.Backend
	supervisor *renderSupervisor
	settings   func() workerSpec
}

func (w workerSpooler) SpoolBuffer(printer string, data []byte, mime string) error {
	return w.SpoolJobContext(context.Background(), printer, data, mime, core.PrintOptions{})
}

func (w workerSpooler) SpoolJob(printer string, data []byte, mime string, options core.PrintOptions) error {
	return w.SpoolJobContext(context.Background(), printer, data, mime, options)
}

func (w workerSpooler) SpoolJobContext(ctx context.Context, printer string, data []byte, mime string, options core.PrintOptions) error {
	spec := w.settings()
	spec.Printer = printer
	spec.Mime = mime
	spec.Options = options
	return w.supervisor.run(ctx, spec, data)
}

func (w workerSpooler) SpoolFolderJobContext(ctx context.Context, data []byte, mime string, options core.PrintOptions, folder, jobName string) error {
	spec := w.settings()
	spec.Mime = mime
	spec.Options = options
	spec.Folder = folder
	spec.JobName = jobName
	return w.supervisor.run(ctx, spec, data)
}
