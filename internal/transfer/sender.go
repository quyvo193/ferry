package transfer

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"time"

	"github.com/quyvo193/ferry/internal/protocol"
)

type Sender struct {
	BufSize int
}

// Placeholder identity until pairing arrives in M4.
const (
	placeholderDeviceID = "ferry-device"
	placeholderName     = "ferry"
)

func (s *Sender) Send(addr, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	fi, err := f.Stat()
	if err != nil {
		return err
	}

	entry, err := entryFromInfo(fi)
	if err != nil {
		return err
	}

	conn, err := net.DialTimeout("tcp", addr, 5*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()

	r := protocol.NewReader(conn)
	w := protocol.NewWriter(conn)

	hello := protocol.Hello{Version: protocol.Version, DeviceID: placeholderDeviceID, Name: placeholderName}

	start := time.Now()
	if _, err := negotiate(r, w, hello, []protocol.Entry{entry}); err != nil {
		return fmt.Errorf("negotiate: %w", err)
	}

	if err := streamFile(w, f, 0, entry.Size); err != nil {
		return fmt.Errorf("send file: %w", err)
	}

	payload, err := protocol.Done{FileIndex: protocol.TransferComplete, HashAlg: protocol.HashSHA256}.Marshal()
	if err != nil {
		return fmt.Errorf("encode complete: %w", err)
	}
	if err := w.Write(protocol.TypeDone, payload); err != nil {
		return fmt.Errorf("send complete: %w", err)
	}
	if err := w.Flush(); err != nil {
		return fmt.Errorf("send complete: %w", err)
	}

	if err := waitForReceiver(conn, r); err != nil {
		return err
	}

	logRate("sent", entry.Path, int64(entry.Size), time.Since(start))
	return nil
}

// waitForReceiver returns nil once the receiver closes the connection without
// complaint. There is no ACK message yet, so a clean close is the only success
// signal; a receiver that crashes after reading everything looks the same.
func waitForReceiver(conn net.Conn, r *protocol.Reader) error {
	if cw, ok := conn.(interface{ CloseWrite() error }); ok {
		if err := cw.CloseWrite(); err != nil {
			return fmt.Errorf("close write: %w", err)
		}
	}
	if err := conn.SetReadDeadline(time.Now().Add(30 * time.Second)); err != nil {
		return err
	}

	typ, payload, err := r.Read()
	switch {
	case errors.Is(err, io.EOF):
		return nil
	case err != nil:
		return fmt.Errorf("wait for receiver: %w", err)
	case typ == protocol.TypeError:
		em, err := protocol.UnmarshalErrorMsg(payload)
		if err != nil {
			return fmt.Errorf("decode error message: %w", err)
		}
		return &protocol.RemoteError{Code: em.Code, Message: em.Message}
	default:
		return fmt.Errorf("%w: got %d after transfer", protocol.ErrUnexpectedMessage, typ)
	}
}
