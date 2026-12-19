package ipc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestAuthorizeIPC(t *testing.T) {
	admin := ClientInfo{Admin: true, Known: true}
	user := ClientInfo{Admin: false, Known: true}
	unknown := ClientInfo{}
	for _, method := range []string{"status", "printers", "jobs", "config.get", "jobs.cancel", "events"} {
		if err := Authorize(method, unknown); err != nil {
			t.Errorf("%s must be open to any local user: %v", method, err)
		}
	}
	for _, method := range []string{"pause", "resume", "printers.share", "printers.set",
		"config.set", "config.set_key", "jobs.clear_finished", "jobs.reinstate"} {
		if err := Authorize(method, admin); err != nil {
			t.Errorf("%s must allow admin: %v", method, err)
		}
		if err := Authorize(method, user); err == nil {
			t.Errorf("%s must refuse non-admin", method)
		}
		if err := Authorize(method, unknown); err == nil {
			t.Errorf("%s must fail closed when client is unknown", method)
		}
	}
	// The one-shot legacy import is for the unelevated original user,
	// but only from an identified local client; the engine's pending
	// gate does the rest.
	if err := Authorize("config.import_legacy", user); err != nil {
		t.Errorf("import_legacy must allow identified non-admin: %v", err)
	}
	if err := Authorize("config.import_legacy", unknown); err == nil {
		t.Error("import_legacy must fail closed when client is unknown")
	}
	// Scan Again takes no client data and overlays the saved choices
	// the engine already holds, so an identified local user may ask
	// for it from the unelevated tray; an unknown caller may not.
	if err := Authorize("printers.rescan", user); err != nil {
		t.Errorf("rescan must allow identified non-admin: %v", err)
	}
	if err := Authorize("printers.rescan", admin); err != nil {
		t.Errorf("rescan must allow admin: %v", err)
	}
	if err := Authorize("printers.rescan", unknown); err == nil {
		t.Error("rescan must fail closed when client is unknown")
	}
}

func TestNilClientCallDoesNotPanic(t *testing.T) {
	var client *Client
	if err := client.Call("status", nil, nil); err == nil {
		t.Fatal("nil client call succeeded")
	}
	client.Close() // must not panic
}

func TestReadLineCapsUnboundedLine(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader(strings.Repeat("x", maxLineBytes+1)))
	if _, err := readLine(reader); err == nil {
		t.Fatal("oversized line accepted")
	}
	reader = bufio.NewReader(strings.NewReader("{\"v\":1}\nnext\n"))
	line, err := readLine(reader)
	if err != nil || string(line) != "{\"v\":1}\n" {
		t.Fatalf("normal line = %q, %v", line, err)
	}
}

// fakeHandler is a Handler with scripted subscription behaviour.
type fakeHandler struct {
	subscribe func() (<-chan Event, func())
}

func (h fakeHandler) Call(string, json.RawMessage) (any, error) { return nil, nil }
func (h fakeHandler) SubscribeEvents() (<-chan Event, func())   { return h.subscribe() }

// The event listener must be registered before the subscription is
// acknowledged, or an event emitted in between is lost.
func TestEventsListenerRegisteredBeforeAck(t *testing.T) {
	release := make(chan struct{})
	unsubscribed := make(chan struct{}, 1)
	handler := fakeHandler{subscribe: func() (<-chan Event, func()) {
		<-release // registration in progress; no ack may go out yet
		events := make(chan Event, 1)
		events <- Event{Version: ProtocolVersion, Event: "job"}
		return events, func() { unsubscribed <- struct{}{} }
	}}
	server := &Server{Handler: handler}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	go server.handleConn(ctx, serverConn)

	go func() {
		_ = json.NewEncoder(clientConn).Encode(Request{Version: ProtocolVersion, ID: 1, Method: "events"})
	}()
	reader := bufio.NewReader(clientConn)
	_ = clientConn.SetReadDeadline(time.Now().Add(200 * time.Millisecond))
	if line, err := reader.ReadBytes('\n'); err == nil {
		t.Fatalf("ack sent before listener registration completed: %s", line)
	}
	close(release)
	_ = clientConn.SetReadDeadline(time.Now().Add(2 * time.Second))
	ack, err := reader.ReadBytes('\n')
	if err != nil {
		t.Fatalf("reading ack: %v", err)
	}
	var resp Response
	if err := json.Unmarshal(ack, &resp); err != nil || resp.ID != 1 || resp.Error != nil {
		t.Fatalf("ack = %s, %v", ack, err)
	}
	line, err := reader.ReadBytes('\n')
	if err != nil {
		t.Fatalf("reading event: %v", err)
	}
	var event Event
	if err := json.Unmarshal(line, &event); err != nil || event.Event != "job" {
		t.Fatalf("event = %s, %v", line, err)
	}
	clientConn.Close()
	select {
	case <-unsubscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("listener not unsubscribed after client disconnect")
	}
}

// If the acknowledgement cannot be sent, the just-registered
// listener is removed again.
func TestEventsAckFailureUnsubscribes(t *testing.T) {
	unsubscribed := make(chan struct{}, 1)
	handler := fakeHandler{subscribe: func() (<-chan Event, func()) {
		return make(chan Event), func() { unsubscribed <- struct{}{} }
	}}
	server := &Server{Handler: handler}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clientConn, serverConn := net.Pipe()
	go server.handleConn(ctx, serverConn)
	go func() {
		_ = json.NewEncoder(clientConn).Encode(Request{Version: ProtocolVersion, ID: 1, Method: "events"})
	}()
	// Give the server a moment to read the request and block on the
	// ack write (nobody reads it), then vanish.
	time.Sleep(200 * time.Millisecond)
	clientConn.Close()
	select {
	case <-unsubscribed:
	case <-time.After(2 * time.Second):
		t.Fatal("listener not unsubscribed after ack failure")
	}
}

// pipeClient builds a Client over net.Pipe with a scripted server.
// The script runs per request; returning false closes the server end.
func pipeClient(t *testing.T, script func(req Request, enc *json.Encoder) bool) (*Client, *atomic.Int32) {
	t.Helper()
	clientConn, serverConn := net.Pipe()
	requests := &atomic.Int32{}
	go func() {
		defer serverConn.Close()
		reader := bufio.NewReader(serverConn)
		enc := json.NewEncoder(serverConn)
		for {
			line, err := reader.ReadBytes('\n')
			if err != nil {
				return
			}
			var req Request
			if err := json.Unmarshal(line, &req); err != nil {
				return
			}
			requests.Add(1)
			if !script(req, enc) {
				return
			}
		}
	}()
	client := &Client{conn: clientConn, reader: bufio.NewReader(clientConn), callTimeout: 2 * time.Second}
	t.Cleanup(client.Close)
	return client, requests
}

// After a transport failure or a desynchronised reply the connection
// must be invalidated: a late reply must never be consumed as the
// next call's answer.
func TestClientInvalidatesConnectionAfterFailure(t *testing.T) {
	cases := map[string]func(req Request, enc *json.Encoder) bool{
		"wrong id": func(req Request, enc *json.Encoder) bool {
			_ = enc.Encode(Response{Version: ProtocolVersion, ID: req.ID + 99, Result: json.RawMessage(`{}`)})
			return true
		},
		"wrong version": func(req Request, enc *json.Encoder) bool {
			_ = enc.Encode(Response{Version: ProtocolVersion + 1, ID: req.ID, Result: json.RawMessage(`{}`)})
			return true
		},
		"unreadable reply": func(req Request, enc *json.Encoder) bool {
			// Encode a JSON string: valid JSON, not a Response object
			// with matching id/version.
			_ = enc.Encode("not a response")
			return true
		},
		"connection drops": func(req Request, enc *json.Encoder) bool {
			return false
		},
	}
	for name, script := range cases {
		t.Run(name, func(t *testing.T) {
			client, requests := pipeClient(t, script)
			if err := client.Call("status", nil, nil); err == nil {
				t.Fatal("first call succeeded, want failure")
			}
			if err := client.Call("status", nil, nil); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("second call error = %v, want ErrUnavailable (connection invalidated)", err)
			}
			if got := requests.Load(); got != 1 {
				t.Fatalf("server saw %d requests, want 1: the dead connection was reused", got)
			}
		})
	}
}

func TestClientTimeoutInvalidatesConnection(t *testing.T) {
	release := make(chan struct{})
	client, requests := pipeClient(t, func(req Request, enc *json.Encoder) bool {
		<-release // answer only after the client has timed out
		_ = enc.Encode(Response{Version: ProtocolVersion, ID: req.ID, Result: json.RawMessage(`{}`)})
		return true
	})
	client.callTimeout = 150 * time.Millisecond
	if err := client.Call("status", nil, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("timed-out call error = %v, want ErrUnavailable", err)
	}
	close(release) // the late reply now arrives on the dead connection
	if err := client.Call("pause", nil, nil); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("call after timeout error = %v, want ErrUnavailable, not the late reply", err)
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("server saw %d requests, want 1", got)
	}
}

// A well-formed error reply keeps the connection in sync and usable.
func TestClientErrorReplyKeepsConnection(t *testing.T) {
	client, _ := pipeClient(t, func(req Request, enc *json.Encoder) bool {
		if req.Method == "pause" {
			_ = enc.Encode(Response{Version: ProtocolVersion, ID: req.ID,
				Error: &Error{Code: "unauthorized", Message: "no"}})
		} else {
			_ = enc.Encode(Response{Version: ProtocolVersion, ID: req.ID, Result: json.RawMessage(`{"ok":true}`)})
		}
		return true
	})
	err := client.Call("pause", nil, nil)
	var ipcErr *Error
	if !errors.As(err, &ipcErr) || ipcErr.Code != "unauthorized" {
		t.Fatalf("pause error = %v, want unauthorized", err)
	}
	var out struct {
		OK bool `json:"ok"`
	}
	if err := client.Call("status", nil, &out); err != nil || !out.OK {
		t.Fatalf("call after error reply = %v, out=%+v", err, out)
	}
}

// A subscription whose connection ends before ctx is cancelled must
// not leak its cancellation waiter goroutine.
func TestSubscribeEventsWaiterDoesNotLeak(t *testing.T) {
	runOnce := func() {
		client, _ := pipeClient(t, func(req Request, enc *json.Encoder) bool {
			_ = enc.Encode(Response{Version: ProtocolVersion, ID: req.ID,
				Result: json.RawMessage(`{"subscribed":true}`)})
			_ = enc.Encode(Event{Version: ProtocolVersion, Event: "job"})
			return false // connection ends; ctx never cancels
		})
		events := 0
		_ = subscribeEvents(context.Background(), client, func(Event) { events++ })
		if events != 1 {
			t.Errorf("events = %d, want 1", events)
		}
		client.Close()
	}
	runOnce() // warm up
	runtime.GC()
	baseline := runtime.NumGoroutine()
	for range 20 {
		runOnce()
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseline+2 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("goroutines = %d, baseline %d: subscription waiters leaked",
		runtime.NumGoroutine(), baseline)
}
