package corpus

import (
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/QuantumNous/new-api/setting/prompt_audit_setting"
)

const (
	DefaultDir        = "/data/prompt-audit-corpus"
	defaultFrameBytes = 1 << 20
	// A single long JSONL record stays in one frame. Both queue admission and
	// decompression enforce this bound, including when reading untrusted refs.
	maxRecordBytes          = 64 << 20
	maxCompressedFrameBytes = maxRecordBytes + (1 << 20)
)

var (
	ErrClosed           = errors.New("corpus spooler is closed")
	ErrQueueFull        = errors.New("corpus queue capacity exceeded")
	ErrDiskFull         = errors.New("corpus local disk budget exceeded")
	ErrRecordTooLarge   = errors.New("corpus record exceeds 64 MiB")
	ErrDuplicateRequest = errors.New("duplicate corpus request ID in pack")
)

type Config struct {
	Dir               string
	StoreMedia        bool
	MediaMaxBytes     int64
	MaxPackRawBytes   int64
	MaxPackAge        time.Duration
	MaxLocalBytes     int64
	HotRetention      time.Duration
	QueueCapacity     int
	MaxQueuedBytes    int64
	FrameRawBytes     int
	MaxRecordsPerPack int
	// OnPackReady runs on the worker after durable publication. Keep callbacks
	// short and do not call FlushAndClose from them. Index maps request IDs to
	// refs suitable for Reader.ReadRecord. A callback may be repeated on recovery.
	OnPackReady func(PackMeta, *PackIndex)
}

// ConfigFromSettings does not enable collection by itself. The host controls
// the spooler lifecycle using CorpusEnabled and calls FlushAndClose on shutdown.
func ConfigFromSettings(setting prompt_audit_setting.PromptAuditSetting) Config {
	return Config{
		Dir: setting.CorpusDir, StoreMedia: setting.CorpusStoreMedia,
		MediaMaxBytes:   int64(setting.CorpusMediaMaxMB) << 20,
		MaxPackRawBytes: int64(setting.CorpusPackMaxMB) << 20,
		MaxPackAge:      time.Duration(setting.CorpusPackMaxHours) * time.Hour,
		MaxLocalBytes:   int64(setting.CorpusMaxLocalGB) << 30,
		HotRetention:    time.Duration(setting.CorpusHotRetentionHours) * time.Hour,
	}
}

func (c Config) normalized() (Config, error) {
	if c.Dir == "" {
		c.Dir = DefaultDir
	}
	if !filepath.IsAbs(c.Dir) || filepath.Clean(c.Dir) == string(filepath.Separator) {
		return c, fmt.Errorf("corpus directory must be an absolute non-root path")
	}
	c.Dir = filepath.Clean(c.Dir)
	if c.MediaMaxBytes == 0 {
		c.MediaMaxBytes = 10 << 20
	}
	if c.MaxPackRawBytes == 0 {
		c.MaxPackRawBytes = 256 << 20
	}
	if c.MaxPackAge == 0 {
		c.MaxPackAge = 6 * time.Hour
	}
	if c.MaxLocalBytes == 0 {
		c.MaxLocalBytes = 3 << 30
	}
	if c.HotRetention == 0 {
		c.HotRetention = 48 * time.Hour
	}
	if c.QueueCapacity == 0 {
		c.QueueCapacity = 64
	}
	if c.MaxQueuedBytes == 0 {
		c.MaxQueuedBytes = 64 << 20
	}
	if c.FrameRawBytes == 0 {
		c.FrameRawBytes = defaultFrameBytes
	}
	if c.MaxRecordsPerPack == 0 {
		c.MaxRecordsPerPack = 100000
	}
	if c.MediaMaxBytes < 1 || c.MediaMaxBytes > maxRecordBytes ||
		c.MaxPackRawBytes < 1 || c.MaxPackRawBytes > 4<<30 ||
		c.MaxPackAge < time.Millisecond || c.MaxPackAge > 7*24*time.Hour ||
		c.MaxLocalBytes < 1 || c.MaxLocalBytes > 1<<40 ||
		c.HotRetention < time.Millisecond || c.HotRetention > 365*24*time.Hour ||
		c.QueueCapacity < 1 || c.QueueCapacity > 4096 ||
		c.MaxQueuedBytes < 1 || c.MaxQueuedBytes > 1<<30 ||
		c.FrameRawBytes < 1 || c.FrameRawBytes > 16<<20 ||
		c.MaxRecordsPerPack < 1 || c.MaxRecordsPerPack > 1000000 {
		return c, fmt.Errorf("corpus limits are outside the supported range")
	}
	return c, nil
}
