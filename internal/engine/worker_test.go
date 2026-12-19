package engine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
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
		Backend:    descriptorBackend{},
		supervisor: sup,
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
