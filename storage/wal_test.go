package storage

import (
	"encoding/binary"
	"hash/crc32"
	"os"
	"path/filepath"
	"testing"

	"orderbook-raft/orderbook"
)

func TestWAL_AppendReplay_RoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "test.wal")

	w, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	cmds := []orderbook.Command{
		{Type: orderbook.CommandSubmit, ClientOrderID: "a", Side: orderbook.Buy, PriceTicks: 100, Quantity: 1, TimestampUnixNs: 10},
		{Type: orderbook.CommandSubmit, ClientOrderID: "b", Side: orderbook.Sell, PriceTicks: 110, Quantity: 2, TimestampUnixNs: 20},
	}
	for _, c := range cmds {
		if err := w.Append(c); err != nil {
			t.Fatalf("append: %v", err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	w2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer w2.Close()

	var got []orderbook.Command
	err = w2.Replay(func(cmd orderbook.Command) error {
		got = append(got, cmd)
		return nil
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if len(got) != len(cmds) {
		t.Fatalf("got %d cmds, want %d", len(got), len(cmds))
	}
	for i := range cmds {
		if got[i] != cmds[i] {
			t.Errorf("cmd %d: got %+v want %+v", i, got[i], cmds[i])
		}
	}
}

// Torn tail must be truncated so a second open does not see garbage
func TestWAL_Replay_TruncatesTornTail(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "torn.wal")

	w, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := w.Append(orderbook.Command{
		Type: orderbook.CommandSubmit, ClientOrderID: "good",
		Side: orderbook.Buy, PriceTicks: 1, Quantity: 1, TimestampUnixNs: 1,
	}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Append a partial record: length prefix claiming 100 bytes, but only 3 written
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open append: %v", err)
	}
	lenBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lenBuf, 100)
	if _, err := f.Write(lenBuf); err != nil {
		t.Fatalf("write len: %v", err)
	}
	if _, err := f.Write([]byte{1, 2, 3}); err != nil {
		t.Fatalf("write partial: %v", err)
	}
	f.Close()

	before, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}

	w2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	var n int
	err = w2.Replay(func(cmd orderbook.Command) error {
		n++
		return nil
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if n != 1 {
		t.Fatalf("expected 1 good record, got %d", n)
	}
	if err := w2.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	after, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat after: %v", err)
	}
	if after.Size() >= before.Size() {
		t.Fatalf("expected truncate: before=%d after=%d", before.Size(), after.Size())
	}

	// Second open must still see exactly one record (repair stuck)
	w3, err := Open(path)
	if err != nil {
		t.Fatalf("reopen2: %v", err)
	}
	defer w3.Close()
	n = 0
	if err := w3.Replay(func(cmd orderbook.Command) error { n++; return nil }); err != nil {
		t.Fatalf("replay2: %v", err)
	}
	if n != 1 {
		t.Fatalf("after repair expected 1 record, got %d", n)
	}
}

// Bad CRC is treated like a torn tail: truncate, do not apply
func TestWAL_Replay_TruncatesBadCRC(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "crc.wal")

	w, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := w.Append(orderbook.Command{
		Type: orderbook.CommandSubmit, ClientOrderID: "good",
		Side: orderbook.Sell, PriceTicks: 5, Quantity: 1, TimestampUnixNs: 1,
	}); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Manually write a full-framed record with wrong CRC
	payload := []byte(`{"Type":0,"ClientOrderID":"bad","Side":0,"PriceTicks":1,"Quantity":1}`)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0644)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	hdr := make([]byte, 4)
	binary.BigEndian.PutUint32(hdr, uint32(len(payload)))
	crcBuf := make([]byte, 4)
	// Deliberately wrong CRC (not the castagnoli of payload)
	binary.BigEndian.PutUint32(crcBuf, crc32.ChecksumIEEE(payload)^0xffffffff)
	if _, err := f.Write(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(payload); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write(crcBuf); err != nil {
		t.Fatal(err)
	}
	f.Close()

	w2, err := Open(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer w2.Close()

	var ids []string
	err = w2.Replay(func(cmd orderbook.Command) error {
		ids = append(ids, cmd.ClientOrderID)
		return nil
	})
	if err != nil {
		t.Fatalf("replay: %v", err)
	}
	if len(ids) != 1 || ids[0] != "good" {
		t.Fatalf("expected only good record, got %v", ids)
	}
}

// Replay must return the apply error instead of swallowing it
func TestWAL_Replay_ApplyErrorSurfaces(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "err.wal")

	w, err := Open(path)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if err := w.Append(orderbook.Command{
		Type: orderbook.CommandSubmit, ClientOrderID: "x",
		Side: orderbook.Buy, PriceTicks: 1, Quantity: 1,
	}); err != nil {
		t.Fatalf("append: %v", err)
	}
	defer w.Close()

	err = w.Replay(func(cmd orderbook.Command) error {
		return orderbook.ErrInvalidPrice
	})
	if err == nil {
		t.Fatal("expected apply error to surface")
	}
}
