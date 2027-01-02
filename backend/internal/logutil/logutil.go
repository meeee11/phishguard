package logutil

import (
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"phishguard/internal/util"
)

type Level int

const (
	DEBUG Level = iota
	INFO
	WARN
	ERROR
)

func (l Level) String() string {
	if l >= DEBUG && l <= ERROR {
		return [...]string{"DEBUG", "INFO", "WARN", "ERROR"}[l]
	}
	return "INFO"
}

func ParseLevel(s string) Level {
	switch strings.ToLower(s) {
	case "debug":
		return DEBUG
	case "warn":
		return WARN
	case "error":
		return ERROR
	default:
		return INFO
	}
}

type RotatingWriter struct {
	mu           sync.Mutex
	dir, prefix  string
	keepDays     int
	file         *os.File
	curDate      string
	curLoc       *time.Location
	nextMidnight time.Time
	closed       bool
}

func NewRotatingWriter(dir, prefix string, keepDays int) (*RotatingWriter, error) {
	w := &RotatingWriter{dir: dir, prefix: prefix, keepDays: keepDays}
	return w, w.rotate(util.Now())
}

func (w *RotatingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, os.ErrClosed
	}
	now := util.Now()
	if now.Location() != w.curLoc || !now.Before(w.nextMidnight) {
		if err := w.rotate(now); err != nil {
			return 0, err
		}
	}
	return w.file.Write(p)
}

func (w *RotatingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed = true
	if w.file == nil {
		return nil
	}
	err := w.file.Close()
	w.file, w.curDate, w.curLoc, w.nextMidnight = nil, "", nil, time.Time{}
	return err
}

func (w *RotatingWriter) rotate(now time.Time) error {
	if w.file != nil {
		w.file.Close()
	}
	today := now.Format("2006-01-02")
	f, err := os.OpenFile(filepath.Join(w.dir, fmt.Sprintf("%s-%s.log", w.prefix, today)), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
	if err != nil {
		return err
	}
	y, m, d := now.Date()
	w.file, w.curDate, w.curLoc = f, today, now.Location()
	w.nextMidnight = time.Date(y, m, d+1, 0, 0, 0, 0, now.Location())
	go w.cleanOld()
	return nil
}

func (w *RotatingWriter) cleanOld() {
	entries, err := os.ReadDir(w.dir)
	if err != nil {
		return
	}
	cutoff := util.Now().AddDate(0, 0, -w.keepDays)
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && strings.HasPrefix(name, w.prefix+"-") && strings.HasSuffix(name, ".log") {
			if t, err := time.Parse("2006-01-02", name[len(w.prefix)+1:len(name)-4]); err == nil && t.Before(cutoff) {
				os.Remove(filepath.Join(w.dir, name))
			}
		}
	}
}

type Logger struct {
	level  Level
	writer *RotatingWriter
	stdLog *log.Logger
}

func New(level Level, w *RotatingWriter) *Logger {
	return &Logger{level: level, writer: w, stdLog: log.New(w, "", log.LstdFlags)}
}

func (l *Logger) logf(lvl Level, format string, args ...any) {
	if l.level <= lvl {
		l.stdLog.Printf("["+lvl.String()+"] "+format, args...)
	}
}

func (l *Logger) Infof(format string, args ...any)  { l.logf(INFO, format, args...) }
func (l *Logger) Warnf(format string, args ...any)  { l.logf(WARN, format, args...) }
func (l *Logger) Errorf(format string, args ...any) { l.logf(ERROR, format, args...) }

func (l *Logger) Fatalf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	l.stdLog.Printf("[FATAL] %s", msg)
	fmt.Fprintf(os.Stderr, "\n  ✗ 启动失败: %s\n\n", msg)
	os.Exit(1)
}

var defaultLogger atomic.Pointer[Logger]

func SetDefault(l *Logger) { defaultLogger.Store(l) }
func Default() *Logger     { return defaultLogger.Load() }

func logDefault(lvl Level, format string, args ...any) {
	if l := defaultLogger.Load(); l != nil {
		l.logf(lvl, format, args...)
	}
}

func Debugf(format string, args ...any) { logDefault(DEBUG, format, args...) }
func Infof(format string, args ...any)  { logDefault(INFO, format, args...) }
func Warnf(format string, args ...any)  { logDefault(WARN, format, args...) }
func Errorf(format string, args ...any) { logDefault(ERROR, format, args...) }
