package printerdev

import (
	"bytes"
	"io"
	"testing"
	"time"
)

func TestDrainStopsOnEmptyRead(t *testing.T) {
	rw := &emptyTimeoutRW{}
	drain(rw)
	if rw.reads != 1 {
		t.Fatalf("drain read %d times, want one empty read", rw.reads)
	}
}

func TestReadPacketResynchronizesAfterPadding(t *testing.T) {
	var rw bytes.Buffer
	// One padding byte, then an enter reply packet: socket zero, length 8,
	// credit 1, payload c5 00.
	rw.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x08, 0x01, 0x00, 0xc5, 0x00})
	session := &d4Session{rw: &rw, queues: make(map[uint8][][]byte)}
	pkt, err := session.readPacketRaw()
	if err != nil {
		t.Fatal(err)
	}
	if pkt.psid != 0 || !bytes.Equal(pkt.payload, []byte{0xc5, 0x00}) {
		t.Fatalf("got socket %x payload %x", pkt.psid, pkt.payload)
	}
}

func TestFillUsesAFullSizeUSBRead(t *testing.T) {
	rw := &sizingRW{}
	session := &d4Session{rw: rw, queues: make(map[uint8][][]byte)}
	_ = session.fill(1)
	if rw.readSize != 1024 {
		t.Fatalf("fill read size: got %d, want 1024", rw.readSize)
	}
}

type emptyTimeoutRW struct {
	timeout time.Duration
	reads   int
}

func (rw *emptyTimeoutRW) Read([]byte) (int, error) {
	rw.reads++
	if rw.reads == 1 {
		return 0, nil
	}
	return 0, io.ErrNoProgress
}
func (rw *emptyTimeoutRW) Write(p []byte) (int, error)          { return len(p), nil }
func (rw *emptyTimeoutRW) setReadTimeout(timeout time.Duration) { rw.timeout = timeout }

type sizingRW struct{ readSize int }

func (rw *sizingRW) Read(p []byte) (int, error) {
	rw.readSize = len(p)
	return 0, io.ErrNoProgress
}
func (rw *sizingRW) Write(p []byte) (int, error) { return len(p), nil }
