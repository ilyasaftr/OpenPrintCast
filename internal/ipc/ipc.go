package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// The IPC channel is how the tray and CLI talk to the engine that owns
// sharing — the Windows service, or a `serve --headless` process. One
// engine serves; every other process is a client, so the tray and the
// service can run together without fighting over the IPP port.
//
// Wire format: newline-delimited JSON. A client sends one Request per
// line and reads one Response per line. The "events" method turns the
// connection into a stream of Event lines after its response.
const ProtocolVersion = 1

// maxLineBytes bounds one newline-delimited message in either
// direction. Requests carry printer entries and job lists, responses
// carry the full status snapshot; both are far below this. The cap
// stops a local client (or a squatted pipe server) from making the
// other side buffer an unbounded line.
const maxLineBytes = 16 << 20

// readLine reads one newline-terminated line, refusing lines longer
// than maxLineBytes instead of buffering without limit.
func readLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		line = append(line, chunk...)
		if len(line) > maxLineBytes {
			return nil, fmt.Errorf("ipc message exceeds %d bytes", maxLineBytes)
		}
		if err == bufio.ErrBufferFull {
			continue
		}
		return line, err
	}
}

// Request is one call from a client.
type Request struct {
	Version int             `json:"v"`
	ID      int             `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

// Response answers one request; Result or Error is set.
type Response struct {
	Version int             `json:"v"`
	ID      int             `json:"id"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error is a failed call. Code is stable for clients to branch on:
// "unauthorized", "not_found", "bad_request", "internal".
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Message }

// Event is one pushed change on an events connection.
type Event struct {
	Version int            `json:"v"`
	Event   string         `json:"event"` // job, paused, printers, config, jobs, listen
	Job     *core.JobEntry `json:"job,omitempty"`
	Paused  *bool          `json:"paused,omitempty"`
	Listen  *ListenStatus  `json:"listen,omitempty"`
}

// Printer is the wire form of core.PrinterInfo, including the runtime
// fields PrinterInfo itself does not serialize.
type Printer struct {
	ID              string `json:"id"`
	WindowsName     string `json:"windows_name"`
	AirPrintName    string `json:"airprint_name"`
	Location        string `json:"location"`
	Enabled         bool   `json:"enabled"`
	ColorCapable    *bool  `json:"color_capable,omitempty"`
	DuplexCapable   *bool  `json:"duplex_capable,omitempty"`
	DriverName      string `json:"driver,omitempty"`
	IsVirtual       bool   `json:"virtual"`
	IsRemote        bool   `json:"remote"`
	IsDefault       bool   `json:"default"`
	DetectedVirtual bool   `json:"detected_virtual"`
	VirtualReason   string `json:"virtual_reason,omitempty"`
	VirtualOverride *bool  `json:"virtual_override,omitempty"`
	FolderPath      string `json:"folder_path,omitempty"`
}

func PrinterFrom(p core.PrinterInfo) Printer {
	return Printer{
		ID: p.ID, WindowsName: p.WindowsName, AirPrintName: p.AirPrintName,
		Location: p.Location, Enabled: p.Enabled,
		ColorCapable: p.ColorCapable, DuplexCapable: p.DuplexCapable,
		DriverName: p.DriverName, IsVirtual: p.IsVirtual, IsRemote: p.IsRemote,
		IsDefault: p.IsDefault, DetectedVirtual: p.DetectedVirtual,
		VirtualReason: p.VirtualReason, VirtualOverride: p.VirtualOverride,
		FolderPath: p.FolderPath,
	}
}

func (p Printer) ToCore() core.PrinterInfo {
	out := core.PrinterInfo{
		ID: p.ID, WindowsName: p.WindowsName, AirPrintName: p.AirPrintName,
		Location: p.Location, Enabled: p.Enabled,
		ColorCapable: p.ColorCapable, DuplexCapable: p.DuplexCapable,
		DriverName: p.DriverName, IsRemote: p.IsRemote, IsDefault: p.IsDefault,
		FolderPath: p.FolderPath,
	}
	out.SetDetectedVirtual(p.DetectedVirtual, p.VirtualReason)
	out.SetVirtualOverride(p.VirtualOverride)
	return out
}

// ListenStatus is the IPP server's listening state as the engine
// reports it; clients never guess it from their own sockets.
type ListenStatus struct {
	Attempted bool   `json:"attempted"`
	Listening bool   `json:"listening"`
	Addr      string `json:"addr,omitempty"`
	Err       string `json:"err,omitempty"`
}

// DeviceFacts is what a printer says about itself, read by the engine.
type DeviceFacts struct {
	Serial       string   `json:"serial,omitempty"`
	Firmware     string   `json:"firmware,omitempty"`
	StateReasons []string `json:"state_reasons,omitempty"`
	TotalPages   int      `json:"total_pages,omitempty"`
	PagesKnown   bool     `json:"pages_known,omitempty"`
}

// PrinterDetails is the live per-printer state only the engine can
// read: queue condition, supply levels, device facts and the IPP/2.0
// compatibility verdict. Status is the winspool queue-state code
// ("ready", "printing", "paused", "offline", "unknown").
type PrinterDetails struct {
	WindowsName string        `json:"windows_name"`
	Status      string        `json:"status"`
	Reasons     []string      `json:"reasons,omitempty"`
	Supplies    []core.Supply `json:"supplies,omitempty"`
	Facts       DeviceFacts   `json:"facts"`
	CompatGaps  []string      `json:"compat_gaps,omitempty"`
	CompatKnown bool          `json:"compat_known"`
}

// Status is the engine snapshot clients render from.
type Status struct {
	Version  string           `json:"version"`
	Mode     string           `json:"mode"` // service or headless
	Host     string           `json:"host"`
	Paused   bool             `json:"paused"`
	Config   core.AppConfig   `json:"config"`
	Printers []Printer        `json:"printers"`
	Jobs     []core.JobEntry  `json:"jobs"`
	Details  []PrinterDetails `json:"details,omitempty"`
	Listen   ListenStatus     `json:"listen"`
	// ConfigPath and LogDir name the files the engine owns, so the
	// tray's About page and Open Log point at the service's files.
	ConfigPath string `json:"config_path,omitempty"`
	LogDir     string `json:"log_dir,omitempty"`
	// ImportPending: the one-shot legacy per-user import is still
	// owed; the tray performs it as the original user (see
	// LegacyImport). Only ever true in service mode.
	ImportPending bool `json:"import_pending,omitempty"`
}

// LegacyImport is the tray's one-shot import of the original user's
// pre-service config and finished-job history into a freshly
// installed service. The engine accepts it only while its import is
// pending (no trusted service config existed at install time) and
// clears that state as it applies, so it cannot be replayed to
// overwrite later administrator changes.
type LegacyImport struct {
	Config  core.AppConfig  `json:"config"`
	History []core.JobEntry `json:"history,omitempty"`
}

// ClientInfo is what the platform layer knows about a connection, for
// authorization. Admin is only meaningful when Known is true.
type ClientInfo struct {
	Admin bool
	Known bool
}

// MethodAdmin reports whether a method mutates shared state and so
// needs an administrator. Reads and job cancel are open to any local
// user, per the locked permission model.
func MethodAdmin(method string) bool {
	switch method {
	case "status", "printers", "jobs", "config.get", "jobs.cancel", "events",
		"config.import_legacy", "printers.rescan":
		// config.import_legacy mutates, but the tray performing it is
		// the original, unelevated user by design; the engine's
		// one-shot pending gate is its authorization, and Authorize
		// still requires an identified local client for it.
		// printers.rescan takes no client data: it re-enumerates the
		// spooler and overlays the saved choices the engine already
		// holds, so an identified local user may ask for it (Scan
		// Again from the unelevated tray); Authorize still requires
		// an identified client, so an unknown caller cannot make the
		// service churn discovery and persistence.
		return false
	default:
		return true
	}
}

// Authorize decides whether a client may call method. When the
// platform cannot identify the client (Known=false), mutating calls are
// refused: fail closed, never silently allow.
func Authorize(method string, client ClientInfo) error {
	if (method == "config.import_legacy" || method == "printers.rescan") && !client.Known {
		return &Error{Code: "unauthorized",
			Message: "this change needs an identified local client"}
	}
	if !MethodAdmin(method) {
		return nil
	}
	if client.Known && client.Admin {
		return nil
	}
	return &Error{Code: "unauthorized",
		Message: "this change needs administrator rights; run OpenPrintCast as administrator"}
}

// Handler is the control surface an IPC server exposes: the engine
// that owns sharing (the Windows service, or serve --headless).
type Handler interface {
	Call(method string, params json.RawMessage) (any, error)
	SubscribeEvents() (<-chan Event, func())
}

// Server serves one engine to local clients.
type Server struct {
	Handler Handler
	// identify reports who is on a connection; nil means unknown.
	Identify func(net.Conn) ClientInfo
}

// Serve accepts clients until ctx is cancelled or the listener fails.
func (s *Server) Serve(ctx context.Context, listener net.Listener) {
	go func() {
		<-ctx.Done()
		listener.Close()
	}()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() == nil {
				slog.Default().With("component", "ipc").Warn("ipc accept failed", "err", err)
			}
			return
		}
		go s.handleConn(ctx, conn)
	}
}

func (s *Server) handleConn(ctx context.Context, conn net.Conn) {
	defer conn.Close()
	client := ClientInfo{}
	if s.Identify != nil {
		client = s.Identify(conn)
	}
	reader := bufio.NewReader(conn)
	encoder := json.NewEncoder(conn)
	for {
		line, err := readLine(reader)
		if err != nil {
			return
		}
		var req Request
		if err := json.Unmarshal(line, &req); err != nil {
			_ = encoder.Encode(Response{Version: ProtocolVersion,
				Error: &Error{Code: "bad_request", Message: "unreadable request"}})
			continue
		}
		if req.Version != ProtocolVersion {
			_ = encoder.Encode(Response{Version: ProtocolVersion, ID: req.ID,
				Error: &Error{Code: "bad_request",
					Message: fmt.Sprintf("unsupported protocol version %d", req.Version)}})
			continue
		}
		if err := Authorize(req.Method, client); err != nil {
			var ipcErr *Error
			errors.As(err, &ipcErr)
			_ = encoder.Encode(Response{Version: ProtocolVersion, ID: req.ID, Error: ipcErr})
			continue
		}
		if req.Method == "events" {
			// Register before acknowledging: an event emitted after
			// the ack but before registration would be lost, and a
			// status poll cannot replay its notification.
			events, unsubscribe := s.Handler.SubscribeEvents()
			if err := encoder.Encode(Response{Version: ProtocolVersion, ID: req.ID,
				Result: json.RawMessage(`{"subscribed":true}`)}); err != nil {
				unsubscribe()
				return
			}
			s.streamEvents(ctx, conn, encoder, events, unsubscribe)
			return
		}
		result, callErr := s.Handler.Call(req.Method, req.Params)
		resp := Response{Version: ProtocolVersion, ID: req.ID}
		if callErr != nil {
			var ipcErr *Error
			if errors.As(callErr, &ipcErr) {
				resp.Error = ipcErr
			} else {
				resp.Error = &Error{Code: "internal", Message: callErr.Error()}
			}
		} else {
			data, err := json.Marshal(result)
			if err != nil {
				resp.Error = &Error{Code: "internal", Message: err.Error()}
			} else {
				resp.Result = data
			}
		}
		if err := encoder.Encode(resp); err != nil {
			return
		}
	}
}

// streamEvents pushes engine events from an already-registered
// subscription until the client goes away.
func (s *Server) streamEvents(ctx context.Context, conn net.Conn, encoder *json.Encoder, events <-chan Event, unsubscribe func()) {
	defer unsubscribe()
	done := make(chan struct{})
	go func() {
		// Any read error (or stray input) ends the subscription.
		buf := make([]byte, 1)
		_, _ = conn.Read(buf)
		close(done)
	}()
	for {
		select {
		case <-ctx.Done():
			return
		case <-done:
			return
		case event := <-events:
			if err := encoder.Encode(event); err != nil {
				return
			}
		}
	}
}

// Client is one connection to the engine. Calls are serialised; the
// events subscription uses its own connection.
type Client struct {
	mu     sync.Mutex
	conn   net.Conn
	reader *bufio.Reader
	nextID int
	// dead marks a connection that must not be reused: after a
	// transport failure or a desynchronised reply, a late response
	// could otherwise be consumed as the next call's answer.
	dead atomic.Bool
	// callTimeout bounds one call; tests shorten it.
	callTimeout time.Duration
}

// ErrUnavailable means no engine answered on the IPC channel.
var ErrUnavailable = errors.New("service not running")

// Dial connects to the running engine, or reports ErrUnavailable.
func Dial(timeout time.Duration) (*Client, error) {
	conn, err := dialConn(timeout)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return &Client{conn: conn, reader: bufio.NewReader(conn), callTimeout: 10 * time.Second}, nil
}

// call sends one request and decodes the result into out (may be nil).
func (c *Client) Call(method string, params, out any) error {
	if c == nil {
		// A typed nil must never panic the tray: a disconnected
		// startup holds no client, and the reconnect path replaces it.
		return ErrUnavailable
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dead.Load() {
		return fmt.Errorf("%w: connection closed after an earlier failure", ErrUnavailable)
	}
	c.nextID++
	req := Request{Version: ProtocolVersion, ID: c.nextID, Method: method}
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return err
		}
		req.Params = data
	}
	timeout := c.callTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	_ = c.conn.SetDeadline(time.Now().Add(timeout))
	defer c.conn.SetDeadline(time.Time{})
	if err := json.NewEncoder(c.conn).Encode(req); err != nil {
		c.invalidate()
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	line, err := readLine(c.reader)
	if err != nil {
		// The reply may still arrive later; this connection can no
		// longer be trusted to pair replies with requests.
		c.invalidate()
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	var resp Response
	if err := json.Unmarshal(line, &resp); err != nil {
		c.invalidate()
		return fmt.Errorf("unreadable service reply: %w", err)
	}
	if resp.Version != ProtocolVersion || resp.ID != req.ID {
		c.invalidate()
		return fmt.Errorf("%w: service reply id %d version %d does not answer request id %d version %d",
			ErrUnavailable, resp.ID, resp.Version, req.ID, ProtocolVersion)
	}
	if resp.Error != nil {
		return resp.Error
	}
	if out != nil && len(resp.Result) > 0 {
		return json.Unmarshal(resp.Result, out)
	}
	return nil
}

// invalidate closes the connection and refuses further calls on it,
// so the next refresh reconnects instead of consuming a stale reply.
func (c *Client) invalidate() {
	c.dead.Store(true)
	c.conn.Close()
}

func (c *Client) Close() {
	if c == nil {
		return
	}
	c.dead.Store(true)
	c.conn.Close()
}

// status fetches the engine snapshot.
func (c *Client) Status() (Status, error) {
	var status Status
	err := c.Call("status", nil, &status)
	return status, err
}

// subscribeEvents opens a dedicated connection and streams events to fn
// until ctx is cancelled or the connection drops; it returns the error
// that ended the stream.
func SubscribeEvents(ctx context.Context, fn func(Event)) error {
	client, err := Dial(3 * time.Second)
	if err != nil {
		return err
	}
	defer client.Close()
	return subscribeEvents(ctx, client, fn)
}

// subscribeEvents streams events over an already-dialled client.
func subscribeEvents(ctx context.Context, client *Client, fn func(Event)) error {
	var ack struct {
		Subscribed bool `json:"subscribed"`
	}
	if err := client.Call("events", nil, &ack); err != nil {
		return err
	}
	// The cancellation waiter must not outlive the subscription:
	// when the connection ends first, done releases it instead of
	// leaking one goroutine (and the client) per reconnect.
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			client.Close()
		case <-done:
		}
	}()
	for {
		line, err := readLine(client.reader)
		if err != nil {
			return err
		}
		var event Event
		if err := json.Unmarshal(line, &event); err == nil {
			fn(event)
		}
	}
}

// Probe reports whether an engine is serving IPC, returning its
// status snapshot. The tray uses it to connect, or to show its setup
// state when no engine answers.
func Probe(timeout time.Duration) (Status, *Client, bool) {
	client, err := Dial(timeout)
	if err != nil {
		return Status{}, nil, false
	}
	status, err := client.Status()
	if err != nil {
		client.Close()
		return Status{}, nil, false
	}
	return status, client, true
}
