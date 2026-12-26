package prompt_audit_setting

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
)

func GetSetting() PromptAuditSetting {
	snapshot := promptAuditSettingSnapshot.Load()
	if snapshot == nil {
		return PromptAuditSetting{Mode: ModeOff, OutputMode: ModeOff}
	}
	return cloneSetting(*snapshot)
}

func (setting *PromptAuditSetting) PublishConfig() {
	snapshot := cloneSetting(*setting)
	snapshot.normalizeCorpus()
	snapshot.Mode = strings.ToLower(strings.TrimSpace(snapshot.Mode))
	if snapshot.Mode == "" {
		snapshot.Mode = ModeOff
	}
	snapshot.OutputMode = strings.ToLower(strings.TrimSpace(snapshot.OutputMode))
	if snapshot.OutputMode == "" {
		snapshot.OutputMode = ModeOff
	}
	snapshot.ResumeMode = strings.ToLower(strings.TrimSpace(snapshot.ResumeMode))
	if snapshot.ResumeMode == "" {
		snapshot.ResumeMode = snapshot.Mode
	}
	snapshot.ResumeOutputMode = strings.ToLower(strings.TrimSpace(snapshot.ResumeOutputMode))
	if snapshot.ResumeOutputMode == "" {
		snapshot.ResumeOutputMode = snapshot.OutputMode
	}
	snapshot.ManualWordlistAction = normalizedWordlistAction(snapshot.ManualWordlistAction)
	if snapshot.OutputMaxBytes == 0 {
		snapshot.OutputMaxBytes = DefaultOutputMaxBytes
	}
	if snapshot.OutputMemoryBytes == 0 {
		snapshot.OutputMemoryBytes = DefaultOutputMemoryBytes
	}
	if snapshot.ControversialBlocks == nil {
		snapshot.ControversialBlocks = []string{"jailbreak", "pii", "suicide_and_self_harm"}
	}
	if snapshot.ProbePhrases == nil {
		snapshot.ProbePhrases = defaultProbePhrases()
	}
	if snapshot.ProbeSemanticThreshold == 0 {
		snapshot.ProbeSemanticThreshold = DefaultProbeSemanticThreshold
	}
	for index := range snapshot.EnabledCategories {
		snapshot.EnabledCategories[index] = strings.ToLower(strings.TrimSpace(snapshot.EnabledCategories[index]))
	}
	for index := range snapshot.ControversialBlocks {
		snapshot.ControversialBlocks[index] = strings.ToLower(strings.TrimSpace(snapshot.ControversialBlocks[index]))
	}
	snapshot.ReviewPrompt = strings.TrimSpace(snapshot.ReviewPrompt)
	if snapshot.ChunkConcurrency == 0 {
		snapshot.ChunkConcurrency = DefaultChunkConcurrency
	}
	for index := range snapshot.Groups {
		snapshot.Groups[index] = strings.TrimSpace(snapshot.Groups[index])
	}
	for index := range snapshot.Endpoints {
		snapshot.Endpoints[index] = normalizeEndpoint(snapshot.Endpoints[index], index)
	}
	snapshot.ConfigVersion = settingFingerprint(snapshot)
	promptAuditSettingSnapshot.Store(&snapshot)
}

func cloneSetting(setting PromptAuditSetting) PromptAuditSetting {
	if setting.ManualWordlistEnabled != nil {
		value := *setting.ManualWordlistEnabled
		setting.ManualWordlistEnabled = &value
	}
	if setting.ScopePolicies != nil {
		setting.ScopePolicies = setting.EffectiveScopePolicies()
	}
	setting.EnabledCategories = append([]string(nil), setting.EnabledCategories...)
	setting.ControversialBlocks = append([]string(nil), setting.ControversialBlocks...)
	setting.Groups = append([]string(nil), setting.Groups...)
	setting.ProbePhrases = slices.Clone(setting.ProbePhrases)
	setting.Endpoints = append([]Endpoint(nil), setting.Endpoints...)
	for index := range setting.Endpoints {
		setting.Endpoints[index].Directions = append([]string(nil), setting.Endpoints[index].Directions...)
	}
	return setting
}

func settingFingerprint(setting PromptAuditSetting) string {
	var builder strings.Builder
	builder.WriteString(strconv.FormatBool(setting.ManualWordlistActive()) + "|")
	for _, scope := range dto.PromptAuditScopes() {
		policy := setting.PolicyFor(scope)
		ids := append([]string(nil), policy.LibraryIDs...)
		sort.Strings(ids)
		builder.WriteString(string(scope) + ":" + strconv.FormatBool(policy.ModelAudit) + ":" + strings.Join(ids, ",") + "|")
	}
	builder.WriteString(setting.Mode)
	builder.WriteByte('|')
	builder.WriteString(setting.OutputMode)
	builder.WriteByte('|')
	builder.WriteString(setting.ManualWordlistAction)
	builder.WriteByte('|')
	categories := append([]string(nil), setting.EnabledCategories...)
	sort.Strings(categories)
	builder.WriteString(strings.Join(categories, ","))
	builder.WriteByte('|')
	controversial := append([]string(nil), setting.ControversialBlocks...)
	sort.Strings(controversial)
	builder.WriteString(strings.Join(controversial, ","))
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatBool(setting.ReviewEnabled))
	builder.WriteByte('|')
	builder.WriteString(setting.ReviewPrompt)
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatBool(setting.AllGroups))
	builder.WriteByte('|')
	// Include the conversation window and execution limits so policy changes
	// cannot reuse verdicts produced under a different configuration.
	builder.WriteString(strconv.FormatBool(setting.BlockingLatestTurnOnly))
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatBool(setting.ProbeBlockEnabled))
	builder.WriteByte('|')
	builder.WriteString(strings.Join(setting.ProbePhrases, ","))
	builder.WriteByte('|')
	// Semantic probe detection and base64 expansion change which text reaches a
	// verdict, and the semantic probe itself is a cached model call, so both the
	// switch and its threshold belong in the cache key.
	builder.WriteString(strconv.FormatBool(setting.ProbeSemanticEnabled))
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatFloat(setting.ProbeSemanticThreshold, 'f', -1, 64))
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatBool(setting.ProbeIncludeAdmins))
	builder.WriteByte('|')
	// Whether administrators are checked changes who the same verdict applies
	// to, so it belongs in the cache key beside the probe's own switch.
	builder.WriteString(strconv.FormatBool(setting.IncludeAdmins))
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatBool(setting.ExpandBase64))
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatBool(setting.InspectAttachments))
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatBool(setting.InspectImages))
	builder.WriteByte('|')
	groups := append([]string(nil), setting.Groups...)
	sort.Strings(groups)
	builder.WriteString(strings.Join(groups, ","))
	for _, value := range []int{setting.TotalTimeoutMS, setting.ChunkOverlap, setting.ChunkConcurrency, setting.CacheTTLSeconds, setting.WorkerCount, setting.MaxAttempts, setting.RetentionDays, setting.GlobalConcurrency, setting.EndpointConcurrency, setting.OutputMaxBytes, setting.OutputMemoryBytes, setting.FullPromptRetentionLimit()} {
		builder.WriteByte('|')
		builder.WriteString(strconv.Itoa(value))
	}
	builder.WriteByte('|')
	builder.WriteString(strconv.FormatBool(setting.SharedContentEnabled))
	for _, value := range []string{
		strconv.FormatBool(setting.CorpusEnabled), setting.CorpusDir,
		strconv.FormatBool(setting.CorpusStoreMedia), strconv.Itoa(setting.CorpusMediaMaxMB),
		strconv.Itoa(setting.CorpusPackMaxMB), strconv.Itoa(setting.CorpusPackMaxHours),
		strconv.Itoa(setting.CorpusMaxLocalGB), strconv.Itoa(setting.CorpusHotRetentionHours),
	} {
		builder.WriteByte('|')
		builder.WriteString(value)
	}
	for _, endpoint := range setting.Endpoints {
		builder.WriteByte('|')
		builder.WriteString(endpoint.ID)
		builder.WriteByte('|')
		builder.WriteString(endpoint.Name)
		builder.WriteByte('|')
		builder.WriteString(endpoint.BaseURL)
		builder.WriteByte('|')
		builder.WriteString(endpoint.Model)
		builder.WriteByte('|')
		builder.WriteString(strconv.Itoa(endpoint.TimeoutMS))
		builder.WriteByte('|')
		builder.WriteString(strconv.Itoa(endpoint.InputLimit))
		builder.WriteByte('|')
		builder.WriteString(strconv.Itoa(endpoint.Concurrency))
		builder.WriteByte('|')
		builder.WriteString(strconv.FormatBool(endpoint.Enabled))
		builder.WriteByte('|')
		builder.WriteString(endpoint.Purpose)
		builder.WriteByte('|')
		builder.WriteString(endpoint.Protocol)
		builder.WriteByte('|')
		builder.WriteString(strconv.FormatFloat(endpoint.BlockThreshold, 'f', -1, 64))
		builder.WriteByte('|')
		builder.WriteString(strconv.FormatFloat(endpoint.ReviewThreshold, 'f', -1, 64))
		builder.WriteByte('|')
		builder.WriteString(strings.Join(endpoint.Directions, ","))
		tokenDigest := sha256.Sum256([]byte(endpoint.Token))
		builder.WriteByte('|')
		builder.WriteString(hex.EncodeToString(tokenDigest[:]))
	}
	digest := sha256.Sum256([]byte(builder.String()))
	return hex.EncodeToString(digest[:])
}
