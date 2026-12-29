package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func modelRadarFiveTaskTestRow(model, effort string, score float64) modelRadarFiveTaskRowPayload {
	return modelRadarFiveTaskRowPayload{
		Model:  model,
		Effort: effort,
		Grades: map[string]float64{
			"nailong":  100,
			"combined": 100,
			"pompeii":  1,
			"pelican":  100,
			"candy":    1,
		},
		Score150: &score,
		Metrics: modelRadarFiveTaskMetricsPayload{
			CostUSD:        float64Pointer(1),
			ElapsedSeconds: float64Pointer(60),
		},
		TotalMetrics: modelRadarFiveTaskMetricsPayload{
			CostUSD:        float64Pointer(5),
			ElapsedSeconds: float64Pointer(600),
		},
	}
}

func modelRadarFiveTaskTestPayload() modelRadarFiveTaskResultsPayload {
	firstScore := 150.0
	secondScore := 150.0
	first := modelRadarFiveTaskTestRow("gpt-test", "high", firstScore)
	second := modelRadarFiveTaskTestRow("gpt-test", "low", secondScore)
	first.Review.Scores = map[string]float64{
		"likeness":     38.5,
		"riding":       20,
		"bicycle":      18,
		"animation":    9,
		"presentation": 9,
	}
	second.Review.Scores = map[string]float64{}
	return modelRadarFiveTaskResultsPayload{
		Schema:      1,
		RoundID:     "codex-five-nailong-test",
		VerifiedAt:  "2026-12-23T00:00:00Z",
		StartedAt:   "2026-12-22T23:00:00Z",
		CompletedAt: "2026-12-22T23:30:00Z",
		Rows:        []modelRadarFiveTaskRowPayload{first, second},
	}
}

func TestNormalizeModelRadarFiveTaskUsesOnlyFiveTaskRows(t *testing.T) {
	payload := modelRadarFiveTaskTestPayload()
	board, err := normalizeModelRadarFiveTask(
		payload,
		"https://codexradar.com/data/codex-nailong-test-final.json",
	)

	require.NoError(t, err)
	assert.Equal(t, []string{"gpt-test"}, board.ModelOrder)
	assert.Equal(t, "gpt-test", board.ModelNames["gpt-test"])
	assert.Equal(t, 2, board.Expected)
	assert.Equal(t, 2, board.Graded)
	assert.Equal(t, 100.0, board.Cells[0].TaskScores["pompeii"])
	assert.Equal(t, 5.0, *board.Cells[0].CostUSD)
	assert.Equal(t, 10.0, *board.Cells[0].DurationMinutes)
	assert.Equal(t, 38.5, board.Cells[0].NailongRubric.Scores["likeness"])
}

func TestNormalizeModelRadarFiveTaskRejectsDuplicateConfiguration(t *testing.T) {
	payload := modelRadarFiveTaskTestPayload()
	payload.Rows[1].Effort = payload.Rows[0].Effort

	_, err := normalizeModelRadarFiveTask(payload, "https://codexradar.com/data/test.json")
	require.ErrorContains(t, err, "duplicate five-task row")
}

func TestFetchModelRadarFiveTaskDiscoversPublishedResults(t *testing.T) {
	payload, err := common.Marshal(modelRadarFiveTaskTestPayload())
	require.NoError(t, err)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/page":
			writer.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = writer.Write([]byte(`<a href="/data/codex-nailong-20261228-r2-final.json">Five-task results</a>`))
		case "/data/codex-nailong-20261228-r2-final.json":
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write(payload)
		default:
			writer.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	board, err := fetchModelRadarFiveTask(context.Background(), server.Client(), server.URL+"/page")
	require.NoError(t, err)
	assert.Equal(t, "codex-five-nailong-test", board.RoundID)
	assert.Equal(t, server.URL+"/data/codex-nailong-20261228-r2-final.json", board.ResultsURL)
}

func TestFindModelRadarFiveTaskResultsURLValidatesPublishedFilenames(t *testing.T) {
	pageURL := "https://codexradar.com/en/?station=codex"
	tests := []struct {
		name      string
		href      string
		want      string
		wantError bool
	}{
		{
			name: "revisioned publication",
			href: "/data/codex-nailong-20261228-r2-final.json",
			want: "https://codexradar.com/data/codex-nailong-20261228-r2-final.json",
		},
		{
			name: "unversioned publication",
			href: "/data/codex-nailong-20261223-final.json",
			want: "https://codexradar.com/data/codex-nailong-20261223-final.json",
		},
		{
			name:      "nested path",
			href:      "/data/archive/codex-nailong-20261228-r2-final.json",
			wantError: true,
		},
		{
			name:      "unexpected filename suffix",
			href:      "/data/codex-nailong-20261228-preview-final.json",
			wantError: true,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			page := `<a href="` + test.href + `">Five-task results</a>`
			got, err := findModelRadarFiveTaskResultsURL(page, pageURL)
			if test.wantError {
				require.ErrorContains(t, err, "outside the published data path")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, test.want, got)
		})
	}
}
