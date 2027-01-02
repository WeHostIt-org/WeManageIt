package winagent

import (
	"io"
	"os"
	"sync"
)

// maxLog is how large agent.log grows before it becomes agent.log.1.
const maxLog = 10 << 20

// Log is the service's log file: a service has no console, and Windows has
// no journal that keeps what a program prints. It keeps one older file.
type Log struct {
	mu   sync.Mutex
	path string
	f    *os.File
	size int64
}

// OpenLog opens the log at path to append to it.
func OpenLog(path string) (io.Writer, error) {
	l := &Log{path: path}
	return l, l.open()
}

func (l *Log) open() error {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	l.f, l.size = f, 0
	if info, err := f.Stat(); err == nil {
		l.size = info.Size()
	}
	return nil
}

func (l *Log) Write(b []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f == nil || l.size+int64(len(b)) > maxLog {
		if l.f != nil {
			l.f.Close()
			l.f = nil
			_ = os.Remove(l.path + ".1")
			_ = os.Rename(l.path, l.path+".1")
		}
		if err := l.open(); err != nil {
			return 0, err
		}
	}
	n, err := l.f.Write(b)
	l.size += int64(n)
	return n, err
}
