package wire

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"sync"
)

// MaxLine is the longest message either side reads, past which the line is a protocol error.
const MaxLine = 16 << 20

// MaxResult is the largest a method's result may marshal to, leaving room for the JSON-RPC envelope.
const MaxResult = MaxLine - 1024

// ErrLineTooLong reports a line longer than MaxLine, refused at the budget rather than after a newline.
var ErrLineTooLong = fmt.Errorf("a protocol line exceeds the %d-byte budget", MaxLine)

// frameReader reads one JSON message per line, stripping a trailing carriage return and skipping blanks.
type frameReader struct {
	scan *bufio.Scanner
}

// newFrameReader wraps r with the line budget every reader is held to.
func newFrameReader(r io.Reader) *frameReader {
	scan := bufio.NewScanner(r)
	scan.Buffer(make([]byte, 0, 64*1024), MaxLine)

	return &frameReader{scan: scan}
}

// read returns the next non-empty line's bytes, io.EOF at the end, or ErrLineTooLong at the budget.
func (f *frameReader) read() ([]byte, error) {
	for f.scan.Scan() {
		line := f.scan.Bytes()
		if len(line) == 0 {
			continue
		}

		out := make([]byte, len(line))
		copy(out, line)

		return out, nil
	}

	if err := f.scan.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return nil, ErrLineTooLong
		}

		return nil, err
	}

	return nil, io.EOF
}

// frameWriter writes one JSON message per line, serializing concurrent writers behind a mutex.
type frameWriter struct {
	mu  sync.Mutex
	w   *bufio.Writer
	raw io.Writer
}

// newFrameWriter wraps w so every write is one framed line, flushed before the call returns.
func newFrameWriter(w io.Writer) *frameWriter {
	return &frameWriter{w: bufio.NewWriterSize(w, 64*1024), raw: w}
}

// write sends one message's bytes and a newline, refusing one over the budget rather than wedging the stream.
func (f *frameWriter) write(msg []byte) error {
	if len(msg) > MaxLine {
		return fmt.Errorf("%w (the message is %d bytes)", ErrLineTooLong, len(msg))
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	if _, err := f.w.Write(msg); err != nil {
		return fmt.Errorf("writing a protocol line: %w", err)
	}

	if err := f.w.WriteByte('\n'); err != nil {
		return fmt.Errorf("terminating a protocol line: %w", err)
	}

	return f.w.Flush()
}
