package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting"

	kitreasoning "github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupModelRadarServiceTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	previousDB := model.DB
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "model-radar-service.db")), &gorm.Config{})
	require.NoError(t, err)
	model.DB = db
	require.NoError(t, db.AutoMigrate(&model.ModelRadarSnapshot{}))
	t.Cleanup(func() { model.DB = previousDB })
	return db
}

func TestFetchModelRadarSourceRejectsResponseOverLimit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"value":"` + string(make([]byte, 100)) + `"}`))
	}))
	defer server.Close()

	read, err := fetchModelRadarSource(context.Background(), server.Client(), server.URL, 64, nil, func(body io.Reader) error {
		_, readErr := io.ReadAll(body)
		return readErr
	})

	require.ErrorContains(t, err, "response exceeds 64 bytes")
	assert.Equal(t, int64(65), read, "the reader stops at the cap plus one byte")
}

func TestFetchModelRadarHonorsRequestDeadline(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{}`))
	}))
	defer server.Close()

	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	var payload struct{}
	err := fetchModelRadarJSON(ctx, server.Client(), server.URL, 1024, &payload)
	require.ErrorContains(t, err, "context deadline exceeded")
}

func TestFetchModelRadarRejectsNonJSONContentType(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html")
		_, _ = writer.Write([]byte(`{}`))
	}))
	defer server.Close()

	var payload struct{}
	err := fetchModelRadarJSON(context.Background(), server.Client(), server.URL, 1024, &payload)
	require.ErrorContains(t, err, "expected application/json response")
}

func TestFetchModelRadarJSONUnwrapsDataEnvelope(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"data":{"value":7}}`))
	}))
	defer server.Close()

	var payload struct {
		Value int `json:"value"`
	}
	require.NoError(t, fetchModelRadarJSON(context.Background(), server.Client(), server.URL, 1024, &payload))
	assert.Equal(t, 7, payload.Value)
}

func TestGetModelRadarTreatsFreshFetchAsCurrentWhenSourceHasNotChanged(t *testing.T) {
	setupModelRadarServiceTestDB(t)
	t.Setenv("MODEL_RADAR_SYNC_INTERVAL_MINUTES", "10")
	payload, err := common.Marshal(ModelRadarData{
		SchemaVersion: modelRadarSchemaVersion,
		FiveTask: &ModelRadarFiveTask{
			VerifiedAt: 1,
			ModelOrder: []string{"gpt-test"},
			Cells:      []ModelRadarFiveTaskCell{{Model: "gpt-test", Effort: "high"}},
		},
	})
	require.NoError(t, err)
	require.NoError(t, model.SaveModelRadarSnapshot(context.Background(), &model.ModelRadarSnapshot{
		SchemaVersion:   modelRadarSchemaVersion,
		Payload:         payload,
		SourceUpdatedAt: 1,
		FetchedAt:       common.GetTimestamp(),
	}))

	data, err := GetModelRadar(context.Background())
	require.NoError(t, err)
	assert.False(t, data.Stale)
}

func TestGetModelRadarIgnoresLegacyFourTaskSnapshot(t *testing.T) {
	setupModelRadarServiceTestDB(t)
	// A snapshot written by the legacy build may still carry four_task. The
	// five-task-only API ignores it and waits for the next successful sync.
	payload, err := common.Marshal(map[string]any{
		"schema_version":      1,
		"model_count":         24,
		"configuration_count": 89,
		"source_updated_at":   100,
		"four_task": map[string]any{
			"verified_at": 900,
			"model_order": []string{"gpt-a", "gpt-b"},
			"cells": []map[string]any{
				{"model": "gpt-a", "effort": "low"},
				{"model": "gpt-a", "effort": "high"},
				{"model": "gpt-b", "effort": "low"},
			},
		},
	})
	require.NoError(t, err)
	require.NoError(t, model.SaveModelRadarSnapshot(context.Background(), &model.ModelRadarSnapshot{
		SchemaVersion:   1,
		Payload:         payload,
		SourceUpdatedAt: 100,
		FetchedAt:       common.GetTimestamp(),
	}))

	data, err := GetModelRadar(context.Background())
	require.NoError(t, err)
	assert.Zero(t, data.ModelCount)
	assert.Zero(t, data.ConfigurationCount)
	assert.True(t, data.Stale)
	assert.Nil(t, data.FiveTask)
	assert.Equal(t, 1, data.SchemaVersion)
}

func TestMarkModelRadarSnapshotStalePreservesFiveTaskBoard(t *testing.T) {
	setupModelRadarServiceTestDB(t)
	payload, err := common.Marshal(ModelRadarData{
		FiveTask: &ModelRadarFiveTask{
			VerifiedAt: 900,
			ModelOrder: []string{"gpt-test"},
			Cells:      []ModelRadarFiveTaskCell{{Model: "gpt-test", Effort: "high"}},
		},
	})
	require.NoError(t, err)
	require.NoError(t, model.SaveModelRadarSnapshot(context.Background(), &model.ModelRadarSnapshot{
		SchemaVersion: modelRadarSchemaVersion,
		Payload:       payload,
		FetchedAt:     common.GetTimestamp(),
	}))

	markModelRadarSnapshotStale(context.Background())
	data, err := GetModelRadar(context.Background())
	require.NoError(t, err)
	assert.True(t, data.Stale)
	require.NotNil(t, data.FiveTask)
	assert.Equal(t, "gpt-test", data.FiveTask.Cells[0].Model)
}

func TestIsModelRadarStaleUsesLastSuccessfulFetch(t *testing.T) {
	now := int64(10_000)
	threshold := 30 * time.Minute
	assert.False(t, IsModelRadarStale(now, 9_000, threshold))
	assert.True(t, IsModelRadarStale(now, 8_000, threshold))
	assert.True(t, IsModelRadarStale(now, 0, threshold))
}

func TestModelRadarSyncIntervalUsesTenMinuteFloor(t *testing.T) {
	t.Setenv("MODEL_RADAR_SYNC_INTERVAL_MINUTES", "1")
	assert.Equal(t, 10*time.Minute, ModelRadarSyncInterval())
	t.Setenv("MODEL_RADAR_SYNC_INTERVAL_MINUTES", "25")
	assert.Equal(t, 25*time.Minute, ModelRadarSyncInterval())
	assert.Equal(t, 75*time.Minute, ModelRadarStaleAfter())
}

func TestSyncModelRadarLiveSource(t *testing.T) {
	if os.Getenv("TEST_MODEL_RADAR_LIVE") != "1" {
		t.Skip("set TEST_MODEL_RADAR_LIVE=1 to run the live CodexRadar smoke test")
	}
	setupModelRadarServiceTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	result, err := SyncModelRadar(ctx)
	require.NoError(t, err)
	assert.Positive(t, result.ModelCount)
	assert.Positive(t, result.ConfigurationCount)

	snapshot, err := GetModelRadar(ctx)
	require.NoError(t, err)
	require.NotNil(t, snapshot)
	require.NotNil(t, snapshot.FiveTask)
	assert.Equal(t, 53, snapshot.FiveTask.Expected)
	assert.Equal(t, 53, snapshot.FiveTask.Graded)
	assert.Equal(t, 53, len(snapshot.FiveTask.Cells))
	assert.Contains(t, snapshot.FiveTask.ResultsURL, "/data/codex-nailong-")
	assert.Equal(t, modelRadarSourceURL, snapshot.Source.URL)
}

func float64Pointer(value float64) *float64 { return &value }

func TestBuildModelRadarAutoEffortIndexFiltersAndOrders(t *testing.T) {
	score := func(value float64) *float64 { return &value }
	data := &ModelRadarData{
		FetchedAt: 1700000000,
		FiveTask: &ModelRadarFiveTask{Cells: []ModelRadarFiveTaskCell{
			{Model: "gpt-test", Effort: "high", Score: score(135), GradedTasks: 4,
				CostUSD: float64Pointer(2)},
			{Model: "gpt-test", Effort: "medium", Score: score(135), GradedTasks: 4},
			{Model: "gpt-test", Effort: "xhigh", Score: score(120), GradedTasks: 4},
			{Model: "gpt-test", Effort: "low", Score: score(105), GradedTasks: 4},
			// Excluded from automatic selection by name.
			{Model: "gpt-test", Effort: "ultra", Score: score(150), GradedTasks: 4},
			// Too few graded tasks to drive an automatic change.
			{Model: "gpt-test", Effort: "max", Score: score(148), GradedTasks: modelRadarAutoEffortMinValidTasks - 1},
			{Model: "hidden-model", Effort: "high", Score: score(142.5), GradedTasks: 4},
		}},
	}
	settings := setting.ModelRadarSettings{
		AutoEffortEnabled: true,
		Models: map[string]setting.ModelRadarModelOverride{
			"hidden-model": {Hidden: true},
			"gpt-test":     {Aliases: []string{"gpt-local", "GPT-Local-Upper"}},
		},
	}

	index := buildModelRadarAutoEffortIndex(data, settings, `{}`)

	candidates, ok := index.byModel["gpt-test"]
	require.True(t, ok)
	assert.Equal(t, "gpt-test", candidates.Model)
	assert.Equal(t, int64(1700000000), candidates.FetchedAt)
	require.Len(t, candidates.Candidates, 4)
	// Descending IQ; equal IQ resolves to the lower tier first.
	assert.Equal(t, []kitreasoning.Effort{
		kitreasoning.EffortMedium,
		kitreasoning.EffortHigh,
		kitreasoning.EffortXHigh,
		kitreasoning.EffortLow,
	}, []kitreasoning.Effort{
		candidates.Candidates[0].Effort,
		candidates.Candidates[1].Effort,
		candidates.Candidates[2].Effort,
		candidates.Candidates[3].Effort,
	})
	assert.Equal(t, 90.0, candidates.Candidates[0].IQ, "150-point scores convert to the 0-100 IQ scale")
	require.NotNil(t, candidates.Candidates[1].PriceUSD)
	assert.Equal(t, 2.0, *candidates.Candidates[1].PriceUSD)

	alias, ok := index.byModel["gpt-local"]
	require.True(t, ok)
	assert.Equal(t, candidates.Candidates, alias.Candidates)
	// Aliases are matched against a normalized lookup, so they are stored
	// normalized regardless of how the administrator spelled them.
	upper, ok := index.byModel["gpt-local-upper"]
	require.True(t, ok)
	assert.Equal(t, candidates.Candidates, upper.Candidates)
	_, hidden := index.byModel["hidden-model"]
	assert.False(t, hidden, "a hidden model never reaches auto-effort")
}

func TestBuildModelRadarAutoEffortIndexRequiresFiveTaskScores(t *testing.T) {
	settings := setting.ModelRadarSettings{AutoEffortEnabled: true}
	index := buildModelRadarAutoEffortIndex(&ModelRadarData{FetchedAt: 1}, settings, `{}`)
	assert.Empty(t, index.byModel, "there is no other score source to fall back to")

	index = buildModelRadarAutoEffortIndex(&ModelRadarData{
		FetchedAt: 1,
		FiveTask: &ModelRadarFiveTask{Cells: []ModelRadarFiveTaskCell{
			{Model: "gpt-test", Effort: "high", GradedTasks: 5},
		}},
	}, settings, `{}`)
	assert.Empty(t, index.byModel, "a tier without a score cannot be selected")
}

func TestBuildModelRadarAutoEffortIndexUsesFiveTaskScoresAndSkipsWorkflowTiers(t *testing.T) {
	settings := setting.ModelRadarSettings{AutoEffortEnabled: true}
	persistentScore := 149.0
	highScore := 135.0
	data := &ModelRadarData{
		FetchedAt: 1_800_000_000,
		FiveTask: &ModelRadarFiveTask{Cells: []ModelRadarFiveTaskCell{
			{Model: "gpt-test", Effort: "persistent", Score: &persistentScore, GradedTasks: 5, CostUSD: float64Pointer(5)},
			{Model: "gpt-test", Effort: "high", Score: &highScore, GradedTasks: 5, CostUSD: float64Pointer(2)},
		}},
	}

	index := buildModelRadarAutoEffortIndex(data, settings, `{}`)

	candidates, ok := index.byModel["gpt-test"]
	require.True(t, ok)
	assert.Equal(t, int64(1_800_000_000), candidates.FetchedAt)
	require.Len(t, candidates.Candidates, 1)
	assert.Equal(t, kitreasoning.EffortHigh, candidates.Candidates[0].Effort)
	assert.Equal(t, 90.0, candidates.Candidates[0].IQ)
}

func TestLookupModelRadarCandidatesResolvesNames(t *testing.T) {
	setupModelRadarServiceTestDB(t)
	score := 120.0
	RebuildModelRadarAutoEffortIndex(&ModelRadarData{
		FetchedAt: common.GetTimestamp(),
		FiveTask: &ModelRadarFiveTask{Cells: []ModelRadarFiveTaskCell{
			{Model: "GPT-Test", Effort: "high", Score: &score, GradedTasks: 5},
		}},
	})

	candidates, ok := LookupModelRadarCandidates("gpt-test")
	require.True(t, ok)
	assert.Equal(t, "GPT-Test", candidates.Model)

	candidates, ok = LookupModelRadarCandidates("openai/gpt-test")
	require.True(t, ok)
	assert.Equal(t, "GPT-Test", candidates.Model)

	_, ok = LookupModelRadarCandidates("unlisted-model")
	assert.False(t, ok)
	_, ok = LookupModelRadarCandidates("")
	assert.False(t, ok)
}
