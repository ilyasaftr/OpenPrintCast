package engine

import (
	"log/slog"
	"path/filepath"
	"sync/atomic"

	"github.com/ilyasaftr/OpenPrintCast/internal/applog"
	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/jobhistory"
)

// History is what the UI needs of the stored job History: to switch
// recording on or off, to erase what is stored and to put erased jobs back
// (Undo of Clear Finished). *HistoryRecorder is the production
// implementation.
type History interface {
	SetEnabled(enabled bool)
	Clear() error
	Restore(entries []core.JobEntry) error
}

// HistoryStore is the persistent file behind a HistoryRecorder;
// *jobhistory.Store implements it.
type HistoryStore interface {
	Observe(entry core.JobEntry)
	Clear() error
	Restore(entries []core.JobEntry) error
}

// HistoryRecorder is the JobLog observer that records finished jobs in the
// store while recording is enabled. OnJob runs on the server goroutine, so
// the enabled flag is atomic and nothing UI-owned is read.
type HistoryRecorder struct {
	store   HistoryStore
	enabled atomic.Bool
}

// NewHistoryRecorder builds a recorder that starts with the given state.
func NewHistoryRecorder(store HistoryStore, enabled bool) *HistoryRecorder {
	r := &HistoryRecorder{store: store}
	r.enabled.Store(enabled)
	return r
}

// SetEnabled starts or stops recording; stored history is left alone.
func (r *HistoryRecorder) SetEnabled(enabled bool) { r.enabled.Store(enabled) }

// Clear erases the stored history.
func (r *HistoryRecorder) Clear() error { return r.store.Clear() }

// Restore writes erased jobs back to the stored history, unless recording
// is off: then nothing is kept on disk, as the user chose, and there is
// nothing to restore.
func (r *HistoryRecorder) Restore(entries []core.JobEntry) error {
	if !r.enabled.Load() {
		return nil
	}
	return r.store.Restore(entries)
}

// OnJob is the JobLog observer: it stores finished jobs when enabled.
func (r *HistoryRecorder) OnJob(job core.JobEntry) {
	if r.enabled.Load() {
		r.store.Observe(job)
	}
}

// NopHistory is the history of fixtures that set none.
type NopHistory struct{}

func (NopHistory) SetEnabled(bool)               {}
func (NopHistory) Clear() error                  { return nil }
func (NopHistory) Restore([]core.JobEntry) error { return nil }

// JobHistoryPath is the history file, in the per-user local data dir beside
// the logs: it is machine-specific and holds document and user names.
func JobHistoryPath() string {
	return filepath.Join(applog.DefaultDir(), jobhistory.FileName)
}

// AttachJobHistory restores the stored history into jobs (when kept) and
// then registers the recorder as a finished-job observer. Restoring comes
// first and is silent, so earlier failures never raise notifications. The
// recorder stays registered while the setting is off, so toggling it needs
// no re-registration.
func AttachJobHistory(jobs *core.JobLog, path string, keep bool) *HistoryRecorder {
	store := jobhistory.Open(path, core.MaxLogEntries)
	store.OnError = func(err error) {
		slog.Default().With("component", "history").Warn("could not store finished job", "err", err)
	}
	if keep {
		restoreJobHistory(jobs, store, path)
	}
	recorder := NewHistoryRecorder(store, keep)
	jobs.Observe(recorder.OnJob)
	return recorder
}

// restoreJobHistory loads the store into jobs and logs what it found.
func restoreJobHistory(jobs *core.JobLog, store *jobhistory.Store, path string) {
	entries, skipped, err := store.Load()
	if err != nil {
		slog.Default().With("component", "history").Warn("could not read job history", "path", path, "err", err)
		return
	}
	jobs.Restore(entries)
	log := slog.Default().With("component", "history")
	if skipped > 0 {
		log.Warn("skipped unreadable job history lines", "path", path, "skipped", skipped)
	}
	log.Info("job history restored", "jobs", len(entries), "skipped", skipped)
}
