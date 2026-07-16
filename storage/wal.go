package storage

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"log"
	"orderbook-raft/orderbook"
	"os"
	"sync"
)

// MaxRecordSize caps a single WAL payload so a corrupt length prefix cannot
// force us to allocate gigabytes
const MaxRecordSize = 1 << 20 // 1 MiB

// crcTable is the castagnoli polynomial; same table for append and verify
var crcTable = crc32.MakeTable(crc32.Castagnoli)

type WAL struct {
	mu   sync.Mutex
	file *os.File
	path string
}

func Open(path string) (*WAL, error) {

	flags := os.O_CREATE | os.O_APPEND | os.O_RDWR

	file, err := os.OpenFile(path, flags, 0644)

	if err != nil {
		return nil, err
	}

	return &WAL{
		file: file,
		path: path,
	}, nil

}

func (w *WAL) Append(cmd orderbook.Command) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	data, err := json.Marshal(cmd)
	if err != nil {
		return err
	}

	if len(data) > MaxRecordSize {
		return fmt.Errorf("wal record too large: %d bytes (max %d)", len(data), MaxRecordSize)
	}

	// Record layout [4-byte length][json payload][4-byte CRC32 of payload]
	lengthBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lengthBuf, uint32(len(data)))

	crcBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(crcBuf, crc32.Checksum(data, crcTable))

	if _, err := w.file.Write(lengthBuf); err != nil {
		return err
	}
	if _, err := w.file.Write(data); err != nil {
		return err
	}
	if _, err := w.file.Write(crcBuf); err != nil {
		return err
	}

	// fsync failure must surface to the caller so we never acknowledge without durability
	return w.file.Sync()
}

// Replay walks durable records and calls fn for each. On a torn/corrupt tail it
// truncates back to the last good offset and fsyncs so a later crash cannot
// re-read garbage. fn errors abort replay
func (w *WAL) Replay(fn func(orderbook.Command) error) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, err := w.file.Seek(0, io.SeekStart); err != nil {
		return err
	}

	// lastGood is the file offset after the last fully verified record
	var lastGood int64

	for {
		lengthBuf := make([]byte, 4)

		_, err := io.ReadFull(w.file, lengthBuf)
		if err == io.EOF {
			// Clean end of file
			break
		}
		if err == io.ErrUnexpectedEOF {
			// Torn length prefix: drop the partial tail
			log.Printf("WAL replay: torn write on length prefix; truncating to offset %d", lastGood)
			if err := w.truncateTo(lastGood); err != nil {
				return err
			}
			break
		}
		if err != nil {
			return err
		}

		recordLength := binary.BigEndian.Uint32(lengthBuf)
		// Corrupt or hostile length: treat as unrecoverable tail and truncate
		if recordLength == 0 || recordLength > MaxRecordSize {
			log.Printf("WAL replay: invalid record length %d; truncating to offset %d", recordLength, lastGood)
			if err := w.truncateTo(lastGood); err != nil {
				return err
			}
			break
		}

		// Payload + trailing CRC.
		dataBuf := make([]byte, recordLength)
		_, err = io.ReadFull(w.file, dataBuf)
		if err == io.ErrUnexpectedEOF {
			log.Printf("WAL replay: torn write on json data; truncating to offset %d", lastGood)
			if err := w.truncateTo(lastGood); err != nil {
				return err
			}
			break
		}
		if err != nil {
			return err
		}

		crcBuf := make([]byte, 4)
		_, err = io.ReadFull(w.file, crcBuf)
		if err == io.ErrUnexpectedEOF {
			log.Printf("WAL replay: torn write on crc; truncating to offset %d", lastGood)
			if err := w.truncateTo(lastGood); err != nil {
				return err
			}
			break
		}
		if err != nil {
			return err
		}

		wantCRC := binary.BigEndian.Uint32(crcBuf)
		gotCRC := crc32.Checksum(dataBuf, crcTable)
		if wantCRC != gotCRC {
			// Bitrot / torn CRC: do not apply, truncate so we never re-hit this
			log.Printf("WAL replay: CRC mismatch; truncating to offset %d", lastGood)
			if err := w.truncateTo(lastGood); err != nil {
				return err
			}
			break
		}

		var cmd orderbook.Command
		if err := json.Unmarshal(dataBuf, &cmd); err != nil {
			// Intact framing but bad JSON: same repair, drop from last good
			log.Printf("WAL replay: corrupt json; truncating to offset %d: %v", lastGood, err)
			if err := w.truncateTo(lastGood); err != nil {
				return err
			}
			break
		}

		// Apply must succeed; ignoring errors would leave a warm state that lies
		if err := fn(cmd); err != nil {
			return fmt.Errorf("wal replay apply failed: %w", err)
		}

		// Record fully verified and applied, advance the safe truncate point
		pos, err := w.file.Seek(0, io.SeekCurrent)
		if err != nil {
			return err
		}
		lastGood = pos
	}

	// Leave the file ready for appends after replay
	if _, err := w.file.Seek(0, io.SeekEnd); err != nil {
		return err
	}
	return nil
}

// truncateTo shrinks the file to offset and fsyncs so the repair is durable
func (w *WAL) truncateTo(offset int64) error {
	if err := w.file.Truncate(offset); err != nil {
		return err
	}
	if _, err := w.file.Seek(offset, io.SeekStart); err != nil {
		return err
	}
	return w.file.Sync()
}

func (w *WAL) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	return w.file.Close()
}
