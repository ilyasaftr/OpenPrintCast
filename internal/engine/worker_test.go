package engine

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// TestWorkerHelperProcess is the fake render worker: the supervisor
// tests re-exec this test binary with OPENPRINTCAST_FAKE_WORKER set to
// the behavior they want (ok, fail, hang, crash).
func TestWorkerHelperProcess(t *testing.T) {
	mode := os.Getenv("OPENPRINTCAST_FAKE_WORKER")
	if mode == "" {
		return
	}
	// Consume the spec header and document like the real worker.
	reader := bufio.NewReader(os.Stdin)
	header, err := reader.ReadBytes('\n')
	if err != nil {
		os.Exit(2)
	}
	var spec workerSpec
	if err := json.Unmarshal(header, &spec); err != nil {
		os.Exit(2)
	}
	doc := make([]byte, spec.DocBytes)
	if _, err := io.ReadFull(reader, doc); err != nil {
		os.Exit(2)
	}
	switch mode {
	case "events", "events-hang":
		fmt.Fprintln(os.Stdout, `{"event":"pages","pages":3}`)
		fmt.Fprintln(os.Stdout, `{"event":"progress"}`)
		fmt.Fprintln(os.Stdout, `{"event":"queue","message":"Windows queue: printing (1/3 pages)","pages_printed":1,"total_pages":3}`)
		if mode == "events-hang" {
			time.Sleep(time.Hour)
		}
		// Stay alive briefly after the events: the parent must
		// dispatch them while the child runs, not at exit.
		time.Sleep(300 * time.Millisecond)
		fmt.Fprintln(os.Stdout, `{"ok":true}`)
	case "stage-ok", "stage-hang":
		// Partial staged output plus an already-published file, then
		// finish or hang as if killed mid-write.
		if spec.Staging == "" {
			fmt.Fprintln(os.Stdout, `{"ok":false,"error":"no staging directory in spec"}`)
			os.Exit(1)
		}
		_ = os.WriteFile(filepath.Join(spec.Staging, "AirPrint.pdf"), []byte("%PDF-partial"), 0o600)
		_ = os.WriteFile(filepath.Join(spec.Folder, "published.pdf"), []byte("%PDF-complete"), 0o600)
		if mode == "stage-hang" {
			time.Sleep(time.Hour)
		}
		fmt.Fprintln(os.Stdout, `{"ok":true}`)
	case "ok":
		if spec.Printer != "Office Laser" || string(doc) != "PDFDATA" || spec.MaxDPI != 300 {
			fmt.Fprintln(os.Stdout, `{"ok":false,"error":"spec did not survive the boundary"}`)
			os.Exit(1)
		}
		fmt.Fprintln(os.Stdout, `{"ok":true}`)
	case "fail":
		fmt.Fprintln(os.Stdout, `{"ok":false,"error":"spool failed for printer 'Office Laser': paper jam","kind":"spool","reason":"paper jam"}`)
		os.Exit(1)
	case "hang":
		time.Sleep(time.Hour)
	case "crash":
		fmt.Fprintln(os.Stderr, "driver exploded")
		os.Exit(3)
	}
	os.Exit(0)
}

func fakeWorkerSupervisor(mode string, timeout time.Duration) *renderSupervisor {
	return &renderSupervisor{
		timeout: timeout,
		command: func(ctx context.Context) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestWorkerHelperProcess")
			cmd.Env = append(os.Environ(), "OPENPRINTCAST_FAKE_WORKER="+mode)
			return cmd
		},
	}
}

func testWorkerSpec() workerSpec {
	return workerSpec{Printer: "Office Laser", Mime: "application/pdf", MaxDPI: 300}
}

func TestWorkerSuccess(t *testing.T) {
	sup := fakeWorkerSupervisor("ok", 10*time.Second)
	if err := sup.run(context.Background(), testWorkerSpec(), []byte("PDFDATA")); err != nil {
		t.Fatal(err)
	}
}

func TestWorkerFailureRebuildsBackendError(t *testing.T) {
	sup := fakeWorkerSupervisor("fail", 10*time.Second)
	err := sup.run(context.Background(), testWorkerSpec(), []byte("PDFDATA"))
	var backendErr *winspool.BackendError
	if !errors.As(err, &backendErr) {
		t.Fatalf("error = %v, want BackendError", err)
	}
	if backendErr.Kind != winspool.KindSpool || backendErr.Reason != "paper jam" {
		t.Fatalf("backend error = %+v", backendErr)
	}
}

func TestWorkerHangTimesOutAndIsKilled(t *testing.T) {
	sup := fakeWorkerSupervisor("hang", 300*time.Millisecond)
	start := time.Now()
	err := sup.run(context.Background(), testWorkerSpec(), []byte("PDFDATA"))
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("hang error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("hang took %s; the worker was not killed", elapsed)
	}
}

func TestWorkerCrashFailsCleanly(t *testing.T) {
	sup := fakeWorkerSupervisor("crash", 10*time.Second)
	err := sup.run(context.Background(), testWorkerSpec(), []byte("PDFDATA"))
	if err == nil || !strings.Contains(err.Error(), "driver exploded") {
		t.Fatalf("crash error = %v", err)
	}
}

func TestWorkerCancelKillsChild(t *testing.T) {
	sup := fakeWorkerSupervisor("hang", time.Hour)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(200 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	err := sup.run(ctx, testWorkerSpec(), []byte("PDFDATA"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("cancel took %s; the worker was not killed", elapsed)
	}
}

func TestWorkerSpoolerPassesSettingsAndOptions(t *testing.T) {
	var gotSpec workerSpec
	sup := &renderSupervisor{
		timeout: 10 * time.Second,
		command: func(ctx context.Context) *exec.Cmd {
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=TestWorkerHelperProcess")
			cmd.Env = append(os.Environ(), "OPENPRINTCAST_FAKE_WORKER=ok")
			return cmd
		},
	}
	spooler := workerSpooler{
		backendForwarder: backendForwarder{backend: descriptorBackend{}},
		supervisor:       sup,
		settings: func() workerSpec {
			gotSpec = workerSpec{MaxDPI: 300, Reverse: true}
			return gotSpec
		},
	}
	if err := spooler.SpoolJobContext(context.Background(), "Office Laser",
		[]byte("PDFDATA"), "application/pdf", core.PrintOptions{Monochrome: true}); err != nil {
		t.Fatal(err)
	}
	if !gotSpec.Reverse {
		t.Fatal("render settings were not read for the job")
	}
}

func TestTailBufferKeepsOnlyTail(t *testing.T) {
	b := &tailBuffer{limit: 8}
	for _, chunk := range []string{"0123", "4567", "89ab", "cdef"} {
		if _, err := b.Write([]byte(chunk)); err != nil {
			t.Fatal(err)
		}
	}
	if got := b.String(); got != "89abcdef" {
		t.Fatalf("tail = %q, want %q", got, "89abcdef")
	}
}

// Worker progress, page-count and queue-status events must reach the
// caller's context reporters while the child runs — that heartbeat is
// what keeps the 15-minute stall watchdog from aborting a healthy
// long print inside the 30-minute worker timeout.
func TestWorkerEventsReachContextReporters(t *testing.T) {
	sup := fakeWorkerSupervisor("events", 10*time.Second)
	var mu sync.Mutex
	var got []string
	ctx := core.WithProgressReporter(context.Background(), func() {
		mu.Lock()
		got = append(got, "progress")
		mu.Unlock()
	})
	ctx = core.WithPageCounter(ctx, func(pages int) {
		mu.Lock()
		got = append(got, fmt.Sprintf("pages:%d", pages))
		mu.Unlock()
	})
	ctx = core.WithQueueStatusReporter(ctx, func(message, reason string, pagesPrinted, totalPages int) {
		mu.Lock()
		got = append(got, fmt.Sprintf("queue:%s:%d/%d", message, pagesPrinted, totalPages))
		mu.Unlock()
	})
	start := time.Now()
	if err := sup.run(ctx, testWorkerSpec(), []byte("PDFDATA")); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"pages:3", "progress", "queue:Windows queue: printing (1/3 pages):1/3"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("events = %v, want %v", got, want)
	}
	if elapsed := time.Since(start); elapsed < 300*time.Millisecond {
		t.Fatalf("run returned in %s; the child sleeps 300ms after its events", elapsed)
	}
}

// Events emitted before a hang must still be delivered: the watchdog
// is fed by them even though the job ultimately times out.
func TestWorkerEventsDeliveredBeforeTimeout(t *testing.T) {
	sup := fakeWorkerSupervisor("events-hang", 500*time.Millisecond)
	progress := make(chan struct{}, 1)
	ctx := core.WithProgressReporter(context.Background(), func() {
		select {
		case progress <- struct{}{}:
		default:
		}
	})
	err := sup.run(ctx, testWorkerSpec(), []byte("PDFDATA"))
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("hang error = %v", err)
	}
	select {
	case <-progress:
	default:
		t.Fatal("progress event was not delivered before the timeout")
	}
}

// A folder job's staging directory is the supervisor's: it is gone
// after the child settles, killed or not, and the published file in
// the destination folder is preserved.
func TestWorkerFolderStagingCleanedAfterKill(t *testing.T) {
	for _, tc := range []struct {
		mode    string
		timeout time.Duration
		wantErr string
	}{
		{"stage-ok", 10 * time.Second, ""},
		{"stage-hang", 400 * time.Millisecond, "timed out"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			folder := t.TempDir()
			sup := fakeWorkerSupervisor(tc.mode, tc.timeout)
			spec := workerSpec{Mime: "application/pdf", Folder: folder, JobName: "job.pdf"}
			err := sup.run(context.Background(), spec, []byte("PDFDATA"))
			if tc.wantErr == "" && err != nil {
				t.Fatal(err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("error = %v, want %q", err, tc.wantErr)
			}
			entries, readErr := os.ReadDir(folder)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(entries) != 1 || entries[0].Name() != "published.pdf" {
				names := []string{}
				for _, e := range entries {
					names = append(names, e.Name())
				}
				t.Fatalf("folder holds %v, want only the published file (staging cleaned)", names)
			}
		})
	}
}

// The real worker reports page counts as event lines and stages a
// folder job in the supervisor's directory, publishing into the
// destination folder.
func TestRunWorkerFolderJobEmitsEventsAndPublishes(t *testing.T) {
	folder := t.TempDir()
	staging, err := os.MkdirTemp(folder, "job-")
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	var doc bytes.Buffer
	if err := png.Encode(&doc, img); err != nil {
		t.Fatal(err)
	}
	spec := workerSpec{
		Mime: "image/png", Folder: folder, JobName: "photo.png",
		Staging: staging, DocBytes: doc.Len(),
	}
	header, err := json.Marshal(spec)
	if err != nil {
		t.Fatal(err)
	}
	stdin := io.MultiReader(bytes.NewReader(append(header, '\n')), bytes.NewReader(doc.Bytes()))
	var stdout bytes.Buffer
	if code := RunWorker(stdin, &stdout); code != 0 {
		t.Fatalf("worker exit = %d, stdout = %s", code, stdout.String())
	}
	if !strings.Contains(stdout.String(), `{"event":"pages","pages":1}`) {
		t.Errorf("no page-count event in worker stdout: %s", stdout.String())
	}
	if !strings.Contains(stdout.String(), `{"ok":true}`) {
		t.Errorf("no ok result in worker stdout: %s", stdout.String())
	}
	entries, err := os.ReadDir(folder)
	if err != nil {
		t.Fatal(err)
	}
	published := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".pdf") {
			published++
		}
	}
	if published != 1 {
		t.Errorf("folder entries = %v, want one published PDF", entries)
	}
	if _, err := os.Stat(filepath.Join(staging, "AirPrint.pdf")); !os.IsNotExist(err) {
		t.Errorf("staged file left behind: %v", err)
	}
}
