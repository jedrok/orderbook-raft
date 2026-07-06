package storage

import (
	"encoding/binary"
	"encoding/json"
	"io"
	"log"
	"orderbook-raft/orderbook"
	"os"
	"sync"
)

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

	// prep 4byte prefix
	lengthBuf := make([]byte, 4)
	binary.BigEndian.PutUint32(lengthBuf, uint32(len(data)))

	if _, err := w.file.Write(lengthBuf); err != nil {
		return err
	}
	//  write json data
	if _, err := w.file.Write(data); err != nil {
		return err
	}

	return w.file.Sync()
}

func (w *WAL) Replay(fn func(orderbook.Command)) error {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, err := w.file.Seek(0, io.SeekStart); err != nil {
		return err
	}

	for {
		lengthBuf := make([]byte, 4)

		_, err := io.ReadFull(w.file, lengthBuf)
		if err == io.EOF {
			// reached end of file stop replaying
			break
		}
		if err == io.ErrUnexpectedEOF {
			// file ended while we were reading the 4-byte prefix
			log.Printf("Wal replay: detected torn write on length prefix")
			break
		}
		if err != nil {
			return err
		}

		recordLength := binary.BigEndian.Uint32(lengthBuf)

		dataBuf := make([]byte, recordLength)
		_, err = io.ReadFull(w.file, dataBuf)
		if err == io.ErrUnexpectedEOF {
			//read the length well but the file ends before the full json was written
			log.Printf("Wal replay: detected torn write on json data")
			break
		}
		if err != nil {
			return err
		}

		// deserialize json back into command struct
		var cmd orderbook.Command
		if err := json.Unmarshal(dataBuf, &cmd); err != nil {
			return err
		}

		// apply command to rebuild state
		fn(cmd)
	}

	return nil
}

func (w *WAL) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.file == nil {
		return nil
	}
	return w.file.Close()
}
