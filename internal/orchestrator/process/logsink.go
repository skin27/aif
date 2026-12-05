package process

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
)

// maxLineBytes bounds how much of one log line is kept to look for an error.
const maxLineBytes = 16 << 10

// logSink receives what a runtime writes to stdout and stderr. It appends
// everything to a file that it keeps under a size cap (the file is moved to
// <path>.1 when it is full, so at most twice the cap is on disk), and it
// remembers the last error the current run reported.
//
// Write never fails: a log that cannot be written must not stop the runtime
// whose output it is. The first write error of a run is kept for the owner
// to log.
type logSink struct {
	path string
	max  int64

	mu        sync.Mutex
	file      *os.File
	size      int64
	line      []byte
	overflow  bool // the current line was longer than maxLineBytes
	lastError string
	writeErr  error
}

func newLogSink(path string, max int64) *logSink {
	return &logSink{path: path, max: max}
}

// beginRun forgets the error of the previous run.
func (s *logSink) beginRun() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.line, s.overflow, s.lastError, s.writeErr = s.line[:0], false, "", nil
}

// result returns the last error the run reported ("" when none) and the
// first failure to write its log.
func (s *logSink) result() (lastError string, writeErr error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.endLine() // a last line without a newline counts too
	return s.lastError, s.writeErr
}

// Write implements io.Writer for exec.Cmd.
func (s *logSink) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.append(p); err != nil && s.writeErr == nil {
		s.writeErr = err
	}
	for rest := p; len(rest) > 0; {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			s.keep(rest)
			break
		}
		s.keep(rest[:i])
		s.endLine()
		rest = rest[i+1:]
	}
	return len(p), nil
}

func (s *logSink) keep(part []byte) {
	room := maxLineBytes - len(s.line)
	if len(part) > room {
		part, s.overflow = part[:room], true
	}
	s.line = append(s.line, part...)
}

func (s *logSink) endLine() {
	if !s.overflow {
		if text, ok := errorOf(s.line); ok {
			s.lastError = text
		}
	}
	s.line, s.overflow = s.line[:0], false
}

// errorOf reads one log line of a runtime. An error is a JSON record of
// level ERROR (its msg, and its error field when it has one), or the line
// "Error: ..." that dif prints when it gives up.
func errorOf(line []byte) (string, bool) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 {
		return "", false
	}
	if line[0] == '{' {
		var rec struct {
			Level string `json:"level"`
			Msg   string `json:"msg"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(line, &rec); err != nil || !strings.EqualFold(rec.Level, "ERROR") {
			return "", false
		}
		if rec.Error == "" {
			return rec.Msg, true
		}
		return rec.Msg + ": " + rec.Error, true
	}
	if rest, ok := bytes.CutPrefix(line, []byte("Error: ")); ok {
		return string(rest), true
	}
	return "", false
}

func (s *logSink) append(p []byte) error {
	if s.file != nil && s.size+int64(len(p)) > s.max {
		if err := s.rotate(); err != nil {
			return err
		}
	}
	if s.file == nil {
		f, err := os.OpenFile(s.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
		if err != nil {
			return fmt.Errorf("open runtime log: %w", err)
		}
		info, err := f.Stat()
		if err != nil {
			_ = f.Close() // the stat error is the one to report
			return fmt.Errorf("open runtime log: %w", err)
		}
		s.file, s.size = f, info.Size()
		if s.size+int64(len(p)) > s.max && s.size > 0 {
			if err := s.rotate(); err != nil {
				return err
			}
			return s.append(p)
		}
	}
	n, err := s.file.Write(p)
	s.size += int64(n)
	if err != nil {
		return fmt.Errorf("write runtime log: %w", err)
	}
	return nil
}

func (s *logSink) rotate() error {
	err := s.file.Close()
	s.file, s.size = nil, 0
	if err != nil {
		return fmt.Errorf("rotate runtime log: %w", err)
	}
	if err := os.Rename(s.path, s.path+".1"); err != nil {
		return fmt.Errorf("rotate runtime log: %w", err)
	}
	return nil
}

// close closes the file. The sink may be written to again; it reopens.
func (s *logSink) close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.file == nil {
		return nil
	}
	err := s.file.Close()
	s.file, s.size = nil, 0
	if err != nil {
		return fmt.Errorf("close runtime log: %w", err)
	}
	return nil
}
