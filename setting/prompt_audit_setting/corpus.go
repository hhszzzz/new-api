package prompt_audit_setting

import (
	"fmt"
	"path/filepath"
	"strings"
)

const (
	DefaultCorpusDir               = "/data/prompt-audit-corpus"
	DefaultCorpusMediaMaxMB        = 10
	DefaultCorpusPackMaxMB         = 256
	DefaultCorpusPackMaxHours      = 6
	DefaultCorpusMaxLocalGB        = 3
	DefaultCorpusHotRetentionHours = 48
)

func (setting *PromptAuditSetting) normalizeCorpus() {
	setting.CorpusDir = strings.TrimSpace(setting.CorpusDir)
	if setting.CorpusDir == "" {
		setting.CorpusDir = DefaultCorpusDir
	}
	if setting.CorpusMediaMaxMB == 0 {
		setting.CorpusMediaMaxMB = DefaultCorpusMediaMaxMB
	}
	if setting.CorpusPackMaxMB == 0 {
		setting.CorpusPackMaxMB = DefaultCorpusPackMaxMB
	}
	if setting.CorpusPackMaxHours == 0 {
		setting.CorpusPackMaxHours = DefaultCorpusPackMaxHours
	}
	if setting.CorpusMaxLocalGB == 0 {
		setting.CorpusMaxLocalGB = DefaultCorpusMaxLocalGB
	}
	if setting.CorpusHotRetentionHours == 0 {
		setting.CorpusHotRetentionHours = DefaultCorpusHotRetentionHours
	}
}

func (setting *PromptAuditSetting) validateCorpus() error {
	setting.normalizeCorpus()
	if !filepath.IsAbs(setting.CorpusDir) || filepath.Clean(setting.CorpusDir) == string(filepath.Separator) || strings.ContainsRune(setting.CorpusDir, 0) {
		return fmt.Errorf("corpus directory must be an absolute non-root path")
	}
	if setting.CorpusMediaMaxMB < 1 || setting.CorpusMediaMaxMB > 64 {
		return fmt.Errorf("corpus media size must be between 1 and 64 MiB")
	}
	if setting.CorpusPackMaxMB < 1 || setting.CorpusPackMaxMB > 4096 {
		return fmt.Errorf("corpus pack size must be between 1 and 4096 MiB")
	}
	if setting.CorpusPackMaxHours < 1 || setting.CorpusPackMaxHours > 168 {
		return fmt.Errorf("corpus pack age must be between 1 and 168 hours")
	}
	if setting.CorpusMaxLocalGB < 1 || setting.CorpusMaxLocalGB > 1024 {
		return fmt.Errorf("corpus local disk limit must be between 1 and 1024 GiB")
	}
	if setting.CorpusHotRetentionHours < 1 || setting.CorpusHotRetentionHours > 8760 {
		return fmt.Errorf("corpus hot retention must be between 1 and 8760 hours")
	}
	return nil
}
