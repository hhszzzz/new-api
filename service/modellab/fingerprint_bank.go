package modellab

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/model_lab_setting"
	"golang.org/x/sync/singleflight"
)

const (
	defaultBankTTL      = 24 * time.Hour
	memoryDetectorReuse = 30 * time.Minute
	lmfpCacheFileName   = "data.bin"
	lmfpCacheSubdir     = "lmfpd"
)

// BankStatus describes the current state of the cached LMFP reference bank.
type BankStatus struct {
	Loaded          bool     `json:"loaded"`
	BuiltAt         string   `json:"built_at"`
	CachePath       string   `json:"cache_path"`
	CacheExists     bool     `json:"cache_exists"`
	CacheModifiedAt int64    `json:"cache_modified_at"`
	CacheSizeBytes  int64    `json:"cache_size_bytes"`
	Sources         []string `json:"sources"`
	LastLoadedAt    int64    `json:"last_loaded_at"`
	LastError       string   `json:"last_error,omitempty"`
}

type bankManager struct {
	mu           sync.RWMutex
	group        singleflight.Group
	detector     *lmfpd.Detector
	sourcesKey   string
	lastLoadedAt time.Time
	lastError    string
	cachePath    string
	httpClient   *http.Client
}

var defaultBankManager = &bankManager{}

func bankSourcesDigest(sources []string) [sha256.Size]byte {
	encoded, _ := common.Marshal(sources)
	return sha256.Sum256(encoded)
}

// ValidateBankURL validates a user-configured LMFP mirror URL against SSRF.
func ValidateBankURL(raw string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return validateBankSourceURL(ctx, strings.TrimSpace(raw), bankSSRFProtection(), net.DefaultResolver)
}

func resolveBankSources(cfg *model_lab_setting.Setting) ([]string, error) {
	if cfg == nil || len(cfg.LmfpdBankURLs) == 0 {
		return append([]string{}, lmfpd.DefaultDataURLs...), nil
	}
	sources := make([]string, 0, len(cfg.LmfpdBankURLs))
	for _, raw := range cfg.LmfpdBankURLs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if err := validateBankSourceSyntax(trimmed, bankSSRFProtection()); err != nil {
			return nil, fmt.Errorf("unsafe reference bank URL %q: %w", trimmed, err)
		}
		if !strings.HasSuffix(trimmed, "/") {
			trimmed += "/"
		}
		sources = append(sources, trimmed)
	}
	if len(sources) == 0 {
		return append([]string{}, lmfpd.DefaultDataURLs...), nil
	}
	return sources, nil
}

func (m *bankManager) resolveCachePath(sources []string) string {
	key := bankSourcesDigest(sources)
	filename := lmfpCacheFileName[:len(lmfpCacheFileName)-len(filepath.Ext(lmfpCacheFileName))] + "-" + hex.EncodeToString(key[:8]) + filepath.Ext(lmfpCacheFileName)
	m.mu.RLock()
	custom := m.cachePath
	m.mu.RUnlock()
	if custom != "" {
		return filepath.Join(filepath.Dir(custom), filename)
	}
	return filepath.Join(common.GetDiskCacheDir(), lmfpCacheSubdir, filename)
}

// GetFingerprintDetector returns a cached or lazily loaded lmfpd.Detector.
func GetFingerprintDetector(ctx context.Context) (*lmfpd.Detector, error) {
	return defaultBankManager.getDetector(ctx)
}

// RefreshFingerprintBank forces a fresh download of the reference bank without
// replacing a working cache when the network fetch fails.
func RefreshFingerprintBank(ctx context.Context) (*BankStatus, error) {
	return defaultBankManager.refresh(ctx)
}

// GetFingerprintBankStatus returns metadata about the loaded reference bank and disk cache.
func GetFingerprintBankStatus() BankStatus {
	return defaultBankManager.status()
}

func (m *bankManager) getDetector(ctx context.Context) (*lmfpd.Detector, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sources, err := resolveBankSources(model_lab_setting.GetSettingSnapshot())
	if err != nil {
		m.recordError(err)
		return nil, err
	}
	digest := bankSourcesDigest(sources)
	key := hex.EncodeToString(digest[:])

	m.mu.RLock()
	if m.detector != nil && m.sourcesKey == key && time.Since(m.lastLoadedAt) < memoryDetectorReuse {
		d := m.detector
		m.mu.RUnlock()
		return d, nil
	}
	m.mu.RUnlock()

	value, err, _ := m.group.Do("load:"+key, func() (any, error) {
		loadCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
		defer cancel()
		detector, loadErr := loadBank(loadCtx, sources, m.resolveCachePath(sources), defaultBankTTL, m.client())
		if detector == nil {
			return nil, loadErr
		}
		m.publish(detector, key, loadErr)
		return detector, nil
	})
	if err != nil {
		return nil, err
	}
	return value.(*lmfpd.Detector), nil
}

func (m *bankManager) refresh(ctx context.Context) (*BankStatus, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	sources, err := resolveBankSources(model_lab_setting.GetSettingSnapshot())
	if err != nil {
		m.recordError(err)
		status := m.status()
		return &status, err
	}
	digest := bankSourcesDigest(sources)
	key := hex.EncodeToString(digest[:])
	loadCtx, cancel := context.WithTimeout(ctx, 150*time.Second)
	defer cancel()
	detector, err := loadBank(loadCtx, sources, m.resolveCachePath(sources), -1, m.client())
	if err != nil {
		m.recordError(err)
		status := m.status()
		return &status, err
	}
	m.publish(detector, key, nil)
	status := m.status()
	return &status, nil
}

func (m *bankManager) client() *http.Client {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.httpClient == nil {
		m.httpClient = newBankHTTPClient(nil, nil, nil, nil)
	}
	return m.httpClient
}

func (m *bankManager) publish(detector *lmfpd.Detector, key string, loadErr error) {
	m.mu.Lock()
	m.detector = detector
	m.sourcesKey = key
	m.lastLoadedAt = time.Now()
	if loadErr != nil {
		m.lastError = loadErr.Error()
	} else {
		m.lastError = ""
	}
	m.mu.Unlock()
}

func (m *bankManager) recordError(err error) {
	if err == nil {
		return
	}
	m.mu.Lock()
	m.lastError = err.Error()
	m.mu.Unlock()
}

func (m *bankManager) status() BankStatus {
	sources, _ := resolveBankSources(model_lab_setting.GetSettingSnapshot())
	cachePath := m.resolveCachePath(sources)
	m.mu.RLock()
	d := m.detector
	lastLoaded := m.lastLoadedAt
	lastErr := m.lastError
	m.mu.RUnlock()

	status := BankStatus{
		Loaded:    d != nil,
		CachePath: cachePath,
		Sources:   sources,
		LastError: lastErr,
	}
	if d != nil {
		status.BuiltAt = d.BuiltAt()
	}
	if !lastLoaded.IsZero() {
		status.LastLoadedAt = lastLoaded.Unix()
	}
	if info, err := os.Stat(cachePath); err == nil {
		status.CacheExists = true
		status.CacheModifiedAt = info.ModTime().Unix()
		status.CacheSizeBytes = info.Size()
	}
	return status
}
