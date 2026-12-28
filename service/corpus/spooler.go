package corpus

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/google/uuid"
)

type Stats struct {
	Accepted              uint64
	Stored                uint64
	Dropped               uint64
	Packs                 uint64
	LocalBufferBytes      int64
	HotPackageBytes       int64
	PendingUploadPackages int64
	MaxLocalBytes         int64
}

type Spooler struct {
	*Reader
	cfg         Config
	disk        diskBudget
	lock        *os.File
	mu          sync.Mutex
	closed      bool
	queuedBytes int64
	queue       chan []byte
	done        chan struct{}
	firstErr    error // worker-owned, read only after done closes
	current     *stagingPack
	pendingMu   sync.RWMutex
	pending     map[string]pendingRecordLocation
	lastSealed  string
	accepted    atomic.Uint64
	stored      atomic.Uint64
	dropped     atomic.Uint64
	packs       atomic.Uint64
	lastWarning atomic.Int64
}

// New acquires an exclusive writer lock for Dir and recovers complete records
// from previous staging journals. The caller must call FlushAndClose. Only the
// collector writes spool/ready; an uploader may move ready files into hot or
// remove acknowledged files. It must keep the tar intact while it is local.
func New(cfg Config) (*Spooler, error) {
	cfg, err := cfg.normalized()
	if err != nil {
		return nil, err
	}
	if err := ensureDirectory(cfg.Dir); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(cfg.Dir, ".writer.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := lockStorage(lock); err != nil {
		lock.Close()
		return nil, fmt.Errorf("corpus directory already has a writer: %w", err)
	}
	s := &Spooler{Reader: &Reader{dir: cfg.Dir}, cfg: cfg, disk: diskBudget{dir: cfg.Dir, max: cfg.MaxLocalBytes}, lock: lock, queue: make(chan []byte, cfg.QueueCapacity), done: make(chan struct{}), pending: make(map[string]pendingRecordLocation)}
	for _, name := range []string{"spool", "ready", "hot"} {
		if err := ensureDirectory(filepath.Join(cfg.Dir, name)); err != nil {
			unlockStorage(lock)
			lock.Close()
			return nil, err
		}
	}
	if err := s.pruneHot(time.Now()); err != nil {
		unlockStorage(lock)
		lock.Close()
		return nil, err
	}
	pending, err := s.recoverStaging()
	if err != nil {
		unlockStorage(lock)
		lock.Close()
		return nil, err
	}
	go s.run(pending)
	return s, nil
}

// Enqueue snapshots a completed sample. It never waits for disk I/O or queue
// space. Serialization is synchronous so callers can safely reuse their maps
// after it returns. Accepted records are best-effort until Stored increases.
// Errors on the worker are counted, rate-limited in logs, and returned on close.
func (s *Spooler) Enqueue(record *CorpusRecord) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if record == nil || strings.TrimSpace(record.RequestID) == "" || len(record.RequestID) > 512 || len(record.SessionKey) > 4096 {
		return fmt.Errorf("corpus record requires a request ID of at most 512 bytes and a session key of at most 4096 bytes")
	}
	if len(s.queue) == cap(s.queue) || s.queuedBytes >= s.cfg.MaxQueuedBytes {
		s.dropped.Add(1)
		s.warn(ErrQueueFull)
		return ErrQueueFull
	}
	data, err := common.Marshal(record)
	if err != nil {
		return fmt.Errorf("encode corpus record: %w", err)
	}
	if len(data)+1 > maxRecordBytes {
		s.dropped.Add(1)
		return ErrRecordTooLarge
	}
	if int64(len(data)) > s.cfg.MaxQueuedBytes-s.queuedBytes {
		s.dropped.Add(1)
		s.warn(ErrQueueFull)
		return ErrQueueFull
	}
	s.queuedBytes += int64(len(data))
	s.queue <- data // admission and close share mu; the capacity check is stable
	s.accepted.Add(1)
	return nil
}

// FlushAndClose is safe to call concurrently and repeatedly. It drains accepted
// samples, seals the final pack, and releases the writer lock. Failed staging
// packs remain on disk for a later retry after the underlying problem is fixed.
func (s *Spooler) FlushAndClose() error {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.queue)
	}
	s.mu.Unlock()
	<-s.done
	return s.firstErr
}

func (s *Spooler) Stats() Stats {
	stats, err := s.StorageStats()
	if err == nil {
		return stats
	}
	return s.counterStats()
}

func (s *Spooler) counterStats() Stats {
	return Stats{Accepted: s.accepted.Load(), Stored: s.stored.Load(), Dropped: s.dropped.Load(), Packs: s.packs.Load()}
}

func (s *Spooler) StorageStats() (Stats, error) {
	stats := s.counterStats()
	stats.MaxLocalBytes = s.cfg.MaxLocalBytes
	for _, directory := range []string{"spool", "ready", "hot"} {
		path := filepath.Join(s.cfg.Dir, directory)
		var directoryBytes int64
		err := filepath.WalkDir(path, func(filePath string, entry os.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if entry.IsDir() {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			directoryBytes += info.Size()
			if directory == "ready" && strings.HasSuffix(entry.Name(), ".meta.json") {
				stats.PendingUploadPackages++
			}
			return nil
		})
		if err != nil {
			return stats, err
		}
		if directory == "hot" {
			stats.HotPackageBytes = directoryBytes
		} else {
			stats.LocalBufferBytes += directoryBytes
		}
	}
	return stats, nil
}

func (s *Spooler) warn(err error) {
	now := time.Now().Unix()
	last := s.lastWarning.Load()
	if now-last < 60 || !s.lastWarning.CompareAndSwap(last, now) {
		return
	}
	common.SysError(common.LogText("Corpus collection failed: %v", err))
}

func (s *Spooler) failed(err error) {
	if s.firstErr == nil {
		s.firstErr = err
	}
	s.warn(err)
}

func (s *Spooler) run(pending []*stagingPack) {
	defer close(s.done)
	defer func() { s.firstErr = errors.Join(s.firstErr, unlockStorage(s.lock), s.lock.Close()) }()
	for _, pack := range pending {
		if err := s.seal(pack); err != nil {
			s.failed(err)
			// Preserve every old pack and refuse further writes on this run.
			for data := range s.queue {
				s.releaseQueue(data)
				s.dropped.Add(1)
			}
			return
		}
	}
	period := min(s.cfg.MaxPackAge, time.Minute)
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	for {
		select {
		case data, ok := <-s.queue:
			if !ok {
				if s.current != nil {
					if err := s.seal(s.current); err != nil {
						s.failed(err)
					}
				}
				return
			}
			s.releaseQueue(data)
			if err := s.store(data); err != nil {
				s.dropped.Add(1)
				s.failed(err)
			} else if s.current != nil && (s.current.rawBytes >= s.cfg.MaxPackRawBytes || len(s.current.records) >= s.cfg.MaxRecordsPerPack) {
				if err := s.seal(s.current); err != nil {
					s.failed(err)
				} else {
					s.current = nil
				}
			}
		case now := <-ticker.C:
			if err := s.pruneHot(now); err != nil {
				s.failed(err)
			}
			if s.current != nil && now.Sub(s.current.createdAt) >= s.cfg.MaxPackAge {
				if err := s.seal(s.current); err != nil {
					s.failed(err)
				} else {
					s.current = nil
				}
			}
		}
	}
}

func (s *Spooler) releaseQueue(data []byte) {
	s.mu.Lock()
	s.queuedBytes -= int64(len(data))
	s.mu.Unlock()
}

func (s *Spooler) store(data []byte) error {
	if s.current != nil && (s.current.rawBytes >= s.cfg.MaxPackRawBytes || len(s.current.records) >= s.cfg.MaxRecordsPerPack || time.Since(s.current.createdAt) >= s.cfg.MaxPackAge) {
		if err := s.seal(s.current); err != nil {
			return err
		}
		s.current = nil
	}
	if err := s.disk.check(0); err != nil {
		return err
	}
	var record CorpusRecord
	if err := common.DecodeJsonUseNumber(bytes.NewReader(data), &record); err != nil {
		return fmt.Errorf("decode corpus record: %w", err)
	}
	if record.SessionKey == "" {
		record.SessionKey = record.RequestID
	}
	if record.TS == 0 {
		record.TS = time.Now().UnixMilli()
	}
	if s.current == nil {
		now := time.Now().UTC()
		name := "corpus-" + now.Format("2006-01-02-150405") + "-" + strings.ReplaceAll(uuid.NewString(), "-", "")[:12]
		dir := filepath.Join(s.cfg.Dir, "spool", name)
		if err := ensureDirectory(filepath.Join(dir, "media")); err != nil {
			return err
		}
		s.current = &stagingPack{dir: dir, name: name + ".tar", createdAt: now, media: make(map[string]string), ids: make(map[string]struct{})}
	}
	pack := s.current
	if _, exists := pack.ids[record.RequestID]; exists {
		return ErrDuplicateRequest
	}
	extractor := mediaExtractor{pack: pack, cfg: s.cfg, disk: s.disk}
	committed := false
	defer func() {
		if committed {
			return
		}
		for _, hash := range extractor.created {
			os.Remove(filepath.Join(pack.dir, filepath.FromSlash(pack.media[hash])))
			delete(pack.media, hash)
		}
	}()
	if err := extractor.strip(&record); err != nil {
		return err
	}
	line, err := common.Marshal(record)
	if err != nil {
		return err
	}
	line = append(line, '\n')
	if len(line) > maxRecordBytes {
		return ErrRecordTooLarge
	}
	if err := s.disk.check(int64(len(line))); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(pack.dir, "records.jsonl"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	_, err = file.WriteAt(line, pack.journalBytes)
	if err == nil {
		err = file.Sync()
	}
	if err != nil {
		err = errors.Join(err, file.Truncate(pack.journalBytes), file.Sync(), file.Close())
		return err
	}
	closeErr := file.Close()
	pack.records = append(pack.records, stagedRecord{requestID: record.RequestID, sessionKey: record.SessionKey, ts: record.TS, offset: pack.journalBytes, length: len(line)})
	pack.ids[record.RequestID] = struct{}{}
	s.pendingMu.Lock()
	s.pending[record.RequestID] = pendingRecordLocation{pack: pack.name, offset: pack.journalBytes, length: len(line)}
	s.pendingMu.Unlock()
	pack.journalBytes += int64(len(line))
	pack.rawBytes += int64(len(line))
	for _, hash := range extractor.created {
		info, err := os.Stat(filepath.Join(pack.dir, filepath.FromSlash(pack.media[hash])))
		if err == nil {
			pack.rawBytes += info.Size()
		}
	}
	committed = true
	s.stored.Add(1)
	if closeErr != nil {
		s.failed(closeErr)
	}
	return nil
}
