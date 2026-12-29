package model

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPromptAuditStorageDeduplicatesPolicyAndKeepsOnlyL2Body(t *testing.T) {
	db := withPromptAuditTestDB(t)
	policy := `{"version":2,"enabled_categories":["pii"]}`

	allow := &PromptAudit{
		RequestID: "l1", ConfigVersion: "same-policy-version", Status: PromptAuditStatusDone,
		Decision: "pass", Action: "allow", PolicySnapshot: policy,
		FullPrompt: []byte("private full prompt"), ScanPayload: []byte(`{"text":"private scan"}`),
		ContentSnapshot: []byte("private snapshot"), RawRequestBody: []byte(`{"prompt":"raw"}`),
		RedactedPreview: strings.Repeat("p", 300),
	}
	require.NoError(t, CreatePromptAudit(allow))

	flaggedText := "redacted review prompt with [base64 payload removed]"
	flaggedBody, truncated, err := CompressPromptAuditFlaggedBody(flaggedText)
	require.NoError(t, err)
	require.False(t, truncated)
	block := &PromptAudit{
		RequestID: "l2", ConfigVersion: "same-policy-version", Status: PromptAuditStatusDone,
		Decision: "block", Action: "block", FlaggedBody: flaggedBody, PolicySnapshot: policy,
	}
	require.NoError(t, CreatePromptAudit(block))

	var policyCount int64
	require.NoError(t, db.Model(&PromptAuditPolicyVersion{}).Count(&policyCount).Error)
	assert.EqualValues(t, 1, policyCount)
	var storedPolicy PromptAuditPolicyVersion
	require.NoError(t, db.First(&storedPolicy, "config_version = ?", "same-policy-version").Error)
	assert.Equal(t, policy, storedPolicy.Snapshot)

	var l1 PromptAudit
	require.NoError(t, db.First(&l1, allow.ID).Error)
	assert.Empty(t, l1.PolicySnapshot)
	assert.Empty(t, l1.FullPrompt)
	assert.JSONEq(t, `{"text":"private scan"}`, string(l1.ScanPayload))
	assert.Empty(t, l1.ContentSnapshot)
	assert.Empty(t, l1.ContentManifest)
	assert.LessOrEqual(t, len([]rune(l1.RedactedPreview)), 256)

	var l2 PromptAudit
	require.NoError(t, db.First(&l2, block.ID).Error)
	assert.LessOrEqual(t, len(l2.FlaggedBody), PromptAuditFlaggedBodyMaxBytes)
	loaded, err := GetPromptAudit(block.ID)
	require.NoError(t, err)
	response := loaded.ToResponse(true)
	require.NotNil(t, response.ScanPayload)
	assert.Equal(t, flaggedText, *response.ScanPayload)
	assert.Equal(t, policy, response.PolicySnapshot)

	var casRows int64
	require.NoError(t, db.Model(&PromptAuditContent{}).Count(&casRows).Error)
	assert.Zero(t, casRows)
}

func TestPromptAuditFlaggedBodyIsZstdCompressedAndBounded(t *testing.T) {
	var builder strings.Builder
	for index := range 100000 {
		fmt.Fprintf(&builder, "%08x: sensitive review body\n", index*7919)
	}

	compressed, truncated, err := CompressPromptAuditFlaggedBody(builder.String())
	require.NoError(t, err)
	assert.True(t, truncated)
	assert.LessOrEqual(t, len(compressed), PromptAuditFlaggedBodyMaxBytes)
	decoded, err := DecompressPromptAuditFlaggedBody(compressed)
	require.NoError(t, err)
	assert.True(t, strings.HasPrefix(builder.String(), string(decoded)))
}

func TestPromptAuditCleanupDeletesExpiredRowsAndOrphanCASRows(t *testing.T) {
	db := withPromptAuditTestDB(t)
	old := &PromptAudit{RequestID: "expired", Status: PromptAuditStatusDone, CreatedAt: 10}
	recent := &PromptAudit{RequestID: "recent", Status: PromptAuditStatusDone, CreatedAt: 21}
	require.NoError(t, CreatePromptAudit(old))
	require.NoError(t, CreatePromptAudit(recent))

	content := &PromptAuditContent{Hash: strings.Repeat("a", 64), Data: []byte("legacy CAS body"), RawBytes: 15, StoredBytes: 15}
	require.NoError(t, db.Create(content).Error)

	deleted, err := CleanupPromptAuditRowsBefore(db, 20, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	var auditRows int64
	require.NoError(t, db.Model(&PromptAudit{}).Count(&auditRows).Error)
	assert.EqualValues(t, 1, auditRows)

	deleted, err = CleanupPromptAuditOrphanContent(db, 10)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted)
	var casRows int64
	require.NoError(t, db.Model(&PromptAuditContent{}).Count(&casRows).Error)
	assert.Zero(t, casRows)
}

func TestPromptAuditPartitionHelpersAreNoOpsOutsidePostgres(t *testing.T) {
	db := withPromptAuditTestDB(t)
	partitioned, err := IsPromptAuditPartitioned(db)
	require.NoError(t, err)
	assert.False(t, partitioned)
	require.NoError(t, EnsurePromptAuditPartitions(db, 3))
	dropped, err := DropExpiredPromptAuditPartitions(db, 30)
	require.NoError(t, err)
	assert.Zero(t, dropped)
}
