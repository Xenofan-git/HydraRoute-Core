package diagnostic

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const FileLimit int64 = 4 << 20
const Files = 4
const maxRecord = 8192
const QueueLimit = 256

type Record struct {
	Time time.Time       `json:"time"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}
type Status struct {
	Available           bool      `json:"available"`
	ExtendedUntil       time.Time `json:"extended_until"`
	Extended            bool      `json:"extended"`
	WriteErrors         uint64    `json:"write_errors"`
	Dropped             uint64    `json:"dropped"`
	CorruptAtStartup    uint64    `json:"corrupt_records_at_startup"`
	StartupScanComplete bool      `json:"startup_scan_complete"`
	LastError           string    `json:"last_error,omitempty"`
	Async               bool      `json:"async"`
	Pending             int       `json:"pending"`
	QueueCapacity       int       `json:"queue_capacity"`
}
type Journal struct {
	mu                   sync.Mutex
	diskMu               sync.Mutex
	queue                chan []byte
	done                 chan struct{}
	pending              int
	closing              bool
	dir                  string
	limit                int64
	files                int
	until                time.Time
	writeErrors, dropped uint64
	corruptAtStartup     uint64
	startupScanComplete  bool
	lastError            string
	nextSample           time.Time
	retryAt              time.Time
}

func New(dir string) *Journal {
	j := &Journal{dir: dir, limit: FileLimit, files: Files}
	if dir != "" {
		if err := j.load(); err != nil {
			j.lastError = "diagnostic settings unavailable"
			j.writeErrors++
		}
		if err := j.scanStartup(); err != nil {
			j.lastError = "diagnostic integrity scan failed"
			j.writeErrors++
		} else {
			j.startupScanComplete = true
		}
	}
	return j
}
func (j *Journal) ensureDir() error {
	if j.dir == "" {
		return fmt.Errorf("diagnostic storage unavailable")
	}
	_, statErr := os.Lstat(j.dir)
	if statErr != nil && !os.IsNotExist(statErr) {
		return statErr
	}
	if err := os.MkdirAll(j.dir, 0700); err != nil {
		return err
	}
	info, err := os.Lstat(j.dir)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("diagnostic directory must be private")
	}
	if os.IsNotExist(statErr) {
		return syncDirectory(filepath.Dir(j.dir))
	}
	return nil
}

// Directory metadata needs its own durability barrier after create/rename.
func syncDirectory(path string) error {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	return errors.Join(f.Sync(), f.Close())
}

func decodeRecord(line []byte) (Record, bool) {
	var r Record
	if !utf8.Valid(line) {
		return r, false
	}
	err := json.Unmarshal(line, &r)
	return r, err == nil && !r.Time.IsZero() && r.Kind != ""
}

// Scan bounded retained files once at startup. Preserve damaged bytes as
// forensic evidence; Recent skips invalid records and append separates tails.
// The count describes the files retained at startup, not lifetime losses.
func (j *Journal) scanStartup() error {
	if _, err := os.Lstat(j.dir); os.IsNotExist(err) {
		return nil
	} else if err != nil {
		return err
	}
	if err := j.ensureDir(); err != nil {
		return err
	}
	for i := 0; i < j.files; i++ {
		f, err := privateFile(j.path(i), os.O_RDONLY)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		st, err := f.Stat()
		if err != nil || st.Size() > j.limit {
			f.Close()
			return fmt.Errorf("invalid diagnostic file size")
		}
		scan := bufio.NewScanner(io.LimitReader(f, j.limit+1))
		scan.Buffer(make([]byte, 4096), int(j.limit)+1)
		for scan.Scan() {
			if _, ok := decodeRecord(scan.Bytes()); !ok {
				j.corruptAtStartup++
			}
		}
		err = errors.Join(scan.Err(), f.Close())
		if err != nil {
			return err
		}
	}
	return nil
}

func privateFile(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		f.Close()
		return nil, fmt.Errorf("unsafe diagnostic file")
	}
	if st, ok := info.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
		f.Close()
		return nil, fmt.Errorf("unsafe diagnostic hard link")
	}
	return f, nil
}
func (j *Journal) load() error {
	if _, err := os.Lstat(j.dir); os.IsNotExist(err) {
		return nil
	}
	if err := j.ensureDir(); err != nil {
		return err
	}
	f, err := privateFile(filepath.Join(j.dir, "mode.json"), os.O_RDONLY)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 1025))
	if err != nil || len(data) > 1024 {
		return fmt.Errorf("invalid diagnostic settings")
	}
	var until time.Time
	if json.Unmarshal(data, &until) != nil {
		return fmt.Errorf("invalid diagnostic settings")
	}
	if until.After(time.Now().Add(24 * time.Hour)) {
		return fmt.Errorf("invalid diagnostic expiry")
	}
	j.until = until
	return nil
}
func (j *Journal) SetExtended(enabled bool) error {
	j.diskMu.Lock()
	defer j.diskMu.Unlock()
	if err := j.ensureDir(); err != nil {
		return err
	}
	until := time.Time{}
	if enabled {
		until = time.Now().UTC().Add(24 * time.Hour)
	}
	data, err := json.Marshal(until)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(j.dir, ".mode-")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(name, filepath.Join(j.dir, "mode.json")); err != nil {
		return err
	}
	if err = syncDirectory(j.dir); err != nil {
		return err
	}
	j.mu.Lock()
	j.until = until
	j.nextSample = time.Time{}
	j.mu.Unlock()
	return nil
}
func (j *Journal) Status() Status {
	j.mu.Lock()
	defer j.mu.Unlock()
	return Status{Available: j.dir != "", ExtendedUntil: j.until, Extended: time.Now().Before(j.until), WriteErrors: j.writeErrors, Dropped: j.dropped, CorruptAtStartup: j.corruptAtStartup, StartupScanComplete: j.startupScanComplete, LastError: j.lastError, Async: j.queue != nil && !j.closing, Pending: j.pending, QueueCapacity: QueueLimit}
}
func (j *Journal) SampleDue(now time.Time) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.dir == "" || now.Before(j.retryAt) || now.Before(j.nextSample) {
		return false
	}
	delay := time.Minute
	if now.Before(j.until) {
		delay = 3 * time.Second
	}
	j.nextSample = now.Add(delay)
	return true
}
func (j *Journal) path(index int) string {
	if index == 0 {
		return filepath.Join(j.dir, "health.jsonl")
	}
	return filepath.Join(j.dir, fmt.Sprintf("health.jsonl.%d", index))
}

// StartAsync enables a single bounded writer for the serving lifecycle.
// Constructors and offline callers retain synchronous writes until started.
func (j *Journal) StartAsync() {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.dir == "" || j.queue != nil || j.closing {
		return
	}
	j.queue = make(chan []byte, QueueLimit)
	j.done = make(chan struct{})
	go func(q <-chan []byte, done chan struct{}) {
		defer close(done)
		for line := range q {
			j.writeLine(line)
			j.mu.Lock()
			j.pending--
			j.mu.Unlock()
		}
	}(j.queue, j.done)
}

// Close stops accepting records and drains the bounded queue. Cancellation
// bounds the caller's wait even if the storage operation itself is stuck.
func (j *Journal) Close(ctx context.Context) error {
	j.mu.Lock()
	if !j.closing {
		j.closing = true
		if j.queue != nil {
			close(j.queue)
		}
	}
	done := j.done
	j.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Append copies structured data before queueing. In serving mode it never
// acquires diskMu or waits for filesystem writes. Full queues drop newest.
func (j *Journal) Append(kind string, data any) {
	if j.dir == "" {
		return
	}
	payload, err := json.Marshal(data)
	var line []byte
	if err == nil {
		line, err = json.Marshal(Record{time.Now().UTC(), kind, payload})
	}
	line = append(line, '\n')
	j.mu.Lock()
	if err != nil || len(line) > maxRecord || int64(len(line)+1) > j.limit {
		j.dropped++
		j.mu.Unlock()
		return
	}
	if j.closing || time.Now().Before(j.retryAt) {
		j.dropped++
		j.mu.Unlock()
		return
	}
	if j.queue != nil {
		if j.pending >= QueueLimit {
			j.dropped++
			j.mu.Unlock()
			return
		}
		select {
		case j.queue <- line:
			j.pending++
		default:
			j.dropped++
		}
		j.mu.Unlock()
		return
	}
	j.mu.Unlock()
	j.writeLine(line)
}
func (j *Journal) writeLine(line []byte) {
	j.diskMu.Lock()
	defer j.diskMu.Unlock()
	j.mu.Lock()
	if time.Now().Before(j.retryAt) {
		j.dropped++
		j.mu.Unlock()
		return
	}
	j.mu.Unlock()
	err := j.appendLocked(line)
	j.mu.Lock()
	defer j.mu.Unlock()
	if err != nil {
		j.writeErrors++
		j.dropped++
		j.lastError = "diagnostic append failed"
		j.retryAt = time.Now().Add(30 * time.Second)
	} else {
		j.lastError = ""
	}
}
func (j *Journal) appendLocked(line []byte) error {
	var err error
	if err = j.ensureDir(); err != nil {
		return err
	}
	f, err := privateFile(j.path(0), os.O_CREATE|os.O_RDWR|os.O_APPEND)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	if info.Size() > 0 && info.Size() <= j.limit {
		var last [1]byte
		if _, err = f.ReadAt(last[:], info.Size()-1); err != nil {
			f.Close()
			return err
		}
		if last[0] != '\n' {
			// A crash may leave a partial record. Separate it from the next valid one.
			line = append([]byte{'\n'}, line...)
		}
	}
	newFile := info.Size() == 0
	if info.Size()+int64(len(line)) > j.limit {
		if err = errors.Join(f.Sync(), f.Close()); err != nil {
			return err
		}
		// Validate all existing archive paths before moving them.
		for i := 0; i < j.files; i++ {
			old, e := privateFile(j.path(i), os.O_RDONLY)
			if os.IsNotExist(e) {
				continue
			}
			if e != nil {
				return e
			}
			old.Close()
		}
		for i := j.files - 1; i > 0; i-- {
			if e := os.Rename(j.path(i-1), j.path(i)); e != nil && !os.IsNotExist(e) {
				return e
			}
		}
		if err = syncDirectory(j.dir); err != nil {
			return err
		}
		f, err = privateFile(j.path(0), os.O_CREATE|os.O_RDWR|os.O_APPEND)
		if err != nil {
			return err
		}
		newFile = true
	}
	n, err := f.Write(line)
	if err == nil && n != len(line) {
		err = io.ErrShortWrite
	}
	// A successful close alone does not commit buffered data to storage.
	// Sync every complete record in the bounded asynchronous writer; normal
	// sampling is once a minute, extended sampling is limited by SampleDue.
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err == nil && newFile {
		err = syncDirectory(j.dir)
	}
	return err
}

// Read bounded recent records. Ignore an interrupted/invalid final line.
// No raw application messages or credentials are included by callers.
func (j *Journal) Recent(limit int) ([]Record, error) {
	j.diskMu.Lock()
	defer j.diskMu.Unlock()
	if limit < 1 || limit > 200 {
		return nil, fmt.Errorf("invalid diagnostic limit")
	}
	result := make([]Record, 0, limit)
	if j.dir == "" {
		return result, nil
	}
	if _, err := os.Lstat(j.dir); os.IsNotExist(err) {
		return result, nil
	}
	if err := j.ensureDir(); err != nil {
		return nil, err
	}
	for i := 0; i < j.files && len(result) < limit; i++ {
		f, err := privateFile(j.path(i), os.O_RDONLY)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		info, err := f.Stat()
		if err != nil || info.Size() > j.limit {
			f.Close()
			return nil, fmt.Errorf("invalid diagnostic file size")
		}
		ring := make([]Record, 0, limit)
		scan := bufio.NewScanner(io.LimitReader(f, j.limit+1))
		scan.Buffer(make([]byte, 4096), int(j.limit)+1)
		for scan.Scan() {
			if r, ok := decodeRecord(scan.Bytes()); ok {
				if len(ring) == limit {
					copy(ring, ring[1:])
					ring = ring[:limit-1]
				}
				ring = append(ring, r)
			}
		}
		err = scan.Err()
		f.Close()
		if err != nil {
			return nil, err
		}
		for k := len(ring) - 1; k >= 0 && len(result) < limit; k-- {
			result = append(result, ring[k])
		}
	}
	return result, nil
}
