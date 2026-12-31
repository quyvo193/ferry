package transfer

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"time"

	"github.com/quyvo193/ferry/internal/protocol"
)

type Receiver struct {
	Dir     string
	Discard bool
}

func (r *Receiver) Serve(ln net.Listener) error {
	for {
		conn, err := ln.Accept()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}

			slog.Error("accept connection failed", "err", err)
			continue
		}

		go func(conn net.Conn) {
			defer conn.Close()
			if err := r.receive(conn); err != nil {
				slog.Error("receive failed", "remote", conn.RemoteAddr().String(), "err", err)
			}
		}(conn)
	}
}

func (r *Receiver) receive(conn net.Conn) error {
	rd := protocol.NewReader(conn)
	w := protocol.NewWriter(conn)

	hello := protocol.Hello{Version: protocol.Version, DeviceID: placeholderDeviceID, Name: placeholderName}

	start := time.Now()
	offer, err := answerOffer(rd, w, hello, r.vet)
	if err != nil {
		return fmt.Errorf("negotiate: %w", err)
	}
	entry := offer.Entries[0]
	if err := r.store(rd, w, entry); err != nil {
		return err
	}

	logRate("received", entry.Path, int64(entry.Size), time.Since(start))
	return nil
}

func (r *Receiver) store(rd *protocol.Reader, w *protocol.Writer, entry protocol.Entry) error {
	if r.Discard {
		return receiveAll(rd, w, io.Discard, entry)
	}

	final := filepath.Join(r.Dir, entry.Path)
	//Lstat used as safety net
	if _, err := os.Lstat(final); err == nil {
		return fmt.Errorf("%s: already exists", final)
	}

	part := final + ".part"
	f, err := os.OpenFile(part, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			f.Close()
			os.Remove(part)
		}
	}()

	if err := receiveAll(rd, w, f, entry); err != nil {
		return err
	}

	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync %s: %w", part, err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close %s: %w", part, err)
	}
	if err := os.Rename(part, final); err != nil {
		return err
	}
	done = true
	return nil
}

// receiveAll receives the single offered file into dst and then waits for the
// sender's transfer-complete marker, so nothing is kept for a sender that
// vanished before finishing.
func receiveAll(rd *protocol.Reader, w *protocol.Writer, dst io.Writer, entry protocol.Entry) error {
	if err := receiveFile(rd, w, dst, 0, entry.Size); err != nil {
		return fmt.Errorf("receive file: %w", err)
	}

	typ, payload, err := rd.Read()
	if err != nil {
		return fmt.Errorf("read complete: %w", err)
	}
	if typ != protocol.TypeDone {
		return fmt.Errorf("%w: got %d, want done", protocol.ErrUnexpectedMessage, typ)
	}
	done, err := protocol.UnmarshalDone(payload)
	if err != nil {
		return fmt.Errorf("decode complete: %w", err)
	}
	if !done.IsComplete() {
		return fmt.Errorf("done for file %d, want transfer complete", done.FileIndex)
	}
	return nil
}

func (r *Receiver) vet(offer protocol.Offer) (uint16, error) {
	if r.Discard {
		return 0, nil
	}

	name := offer.Entries[0].Path
	final := filepath.Join(r.Dir, name)

	checks := []struct{ path, msg string }{
		{final, fmt.Sprintf("%q already exists", name)},
		{final + ".part", fmt.Sprintf("%q is already being received", name)},
	}
	for _, c := range checks {
		_, err := os.Lstat(c.path)
		switch {
		case err == nil:
			return protocol.RejectExists, errors.New(c.msg)
		case errors.Is(err, fs.ErrNotExist):
			continue
		default:
			slog.Error("check destination failed", "path", c.path, "err", err)
			return protocol.RejectDeclined, errors.New("cannot check destination")
		}
	}
	return 0, nil
}
