package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"

	html "golang.org/x/net/html"
)

const (
	modelRadarFiveTaskResultsMaxBytes = 2 << 20
	modelRadarFiveTaskPageMaxBytes    = 16 << 20
	modelRadarFiveTaskScoreMax        = 150.0
	// Automatic effort keeps the station score on its 0-100 IQ scale.
	modelRadarFiveTaskDisplayMultiplier = 1.5
)

var (
	modelRadarFiveTaskEfforts = []string{"persistent", "ultra", "max", "xhigh", "high", "medium", "low"}
	modelRadarFiveTaskWeights = map[string]float64{
		"nailong":  90,
		"combined": 24,
		"pompeii":  18,
		"pelican":  9,
		"candy":    9,
	}
	modelRadarFiveTaskURLPattern = regexp.MustCompile(`^/data/codex-nailong-[0-9]{8}(-r[1-9][0-9]*)?-final\.json$`)
)

type ModelRadarFiveTask struct {
	RoundID         string                   `json:"round_id"`
	ScoreMax        int                      `json:"score_max"`
	VerifiedAt      int64                    `json:"verified_at"`
	TestStartedAt   int64                    `json:"test_started_at"`
	TestCompletedAt int64                    `json:"test_completed_at"`
	Graded          int                      `json:"graded"`
	Expected        int                      `json:"expected"`
	TaskWeights     map[string]float64       `json:"task_weights"`
	ModelNames      map[string]string        `json:"model_names"`
	ModelOrder      []string                 `json:"model_order"`
	ResultsURL      string                   `json:"results_url"`
	Cells           []ModelRadarFiveTaskCell `json:"cells"`
}

type ModelRadarFiveTaskCell struct {
	Model           string                          `json:"model"`
	Effort          string                          `json:"effort"`
	Score           *float64                        `json:"score"`
	GradedTasks     int                             `json:"graded_tasks"`
	RequiredTasks   int                             `json:"required_tasks"`
	TaskScores      map[string]float64              `json:"task_scores"`
	CostUSD         *float64                        `json:"cost_usd"`
	DurationMinutes *float64                        `json:"duration_minutes"`
	NailongRubric   ModelRadarFiveTaskNailongRubric `json:"nailong_rubric"`
}

type ModelRadarFiveTaskNailongRubric struct {
	Scores map[string]float64 `json:"scores"`
}

type modelRadarFiveTaskMetricsPayload struct {
	CostUSD        *float64 `json:"cost_usd"`
	ElapsedSeconds *float64 `json:"elapsed_seconds"`
}

type modelRadarFiveTaskRowPayload struct {
	Model    string             `json:"model"`
	Effort   string             `json:"effort"`
	Grades   map[string]float64 `json:"grades"`
	Score150 *float64           `json:"score150"`
	Review   struct {
		Scores map[string]float64 `json:"scores"`
	} `json:"review"`
	Metrics      modelRadarFiveTaskMetricsPayload `json:"metrics"`
	TotalMetrics modelRadarFiveTaskMetricsPayload `json:"total_metrics"`
}

type modelRadarFiveTaskResultsPayload struct {
	Schema      int                            `json:"schema"`
	RoundID     string                         `json:"round_id"`
	VerifiedAt  string                         `json:"verified_at"`
	StartedAt   string                         `json:"started_at"`
	CompletedAt string                         `json:"completed_at"`
	Rows        []modelRadarFiveTaskRowPayload `json:"rows"`
}

func fetchModelRadarFiveTask(ctx context.Context, client *http.Client, pageURL string) (*ModelRadarFiveTask, error) {
	resultsURL, err := discoverModelRadarFiveTaskResults(ctx, client, pageURL)
	if err != nil {
		return nil, err
	}
	var payload modelRadarFiveTaskResultsPayload
	if err := fetchModelRadarJSON(ctx, client, resultsURL, modelRadarFiveTaskResultsMaxBytes, &payload); err != nil {
		return nil, fmt.Errorf("five-task results: %w", err)
	}
	return normalizeModelRadarFiveTask(payload, resultsURL)
}

func discoverModelRadarFiveTaskResults(ctx context.Context, client *http.Client, pageURL string) (string, error) {
	parsedPage, err := url.Parse(pageURL)
	if err != nil || !isModelRadarFiveTaskPageOrigin(parsedPage) {
		return "", errors.New("five-task page URL is invalid")
	}
	var page strings.Builder
	_, err = fetchModelRadarSourceWithContentType(ctx, client, pageURL, modelRadarFiveTaskPageMaxBytes, nil, "text/html", func(body io.Reader) error {
		_, readErr := io.Copy(&page, body)
		return readErr
	})
	if err != nil {
		return "", fmt.Errorf("read results link: %w", err)
	}

	return findModelRadarFiveTaskResultsURL(page.String(), pageURL)
}

func findModelRadarFiveTaskResultsURL(pageHTML string, pageURL string) (string, error) {
	parsedPage, err := url.Parse(pageURL)
	if err != nil || !isModelRadarFiveTaskPageOrigin(parsedPage) {
		return "", errors.New("five-task page URL is invalid")
	}
	tokenizer := html.NewTokenizer(strings.NewReader(pageHTML))
	var anchorURL string
	var anchorText strings.Builder
	inAnchor := false
	for {
		tokenType := tokenizer.Next()
		switch tokenType {
		case html.ErrorToken:
			if tokenizer.Err() == io.EOF {
				return "", errors.New("five-task results link was not published")
			}
			return "", fmt.Errorf("parse station page: %w", tokenizer.Err())
		case html.StartTagToken:
			token := tokenizer.Token()
			if token.Data != "a" {
				continue
			}
			inAnchor = true
			anchorURL = ""
			anchorText.Reset()
			for _, attribute := range token.Attr {
				if attribute.Key == "href" {
					anchorURL = attribute.Val
					break
				}
			}
		case html.TextToken:
			if inAnchor {
				anchorText.WriteString(tokenizer.Token().Data)
			}
		case html.EndTagToken:
			token := tokenizer.Token()
			if token.Data != "a" || !inAnchor {
				continue
			}
			inAnchor = false
			if !strings.Contains(strings.ToLower(anchorText.String()), "five-task results") {
				continue
			}
			reference, parseErr := url.Parse(anchorURL)
			if parseErr != nil {
				return "", errors.New("five-task results link is invalid")
			}
			resolved := parsedPage.ResolveReference(reference)
			if resolved.Scheme != parsedPage.Scheme || resolved.Host != parsedPage.Host || !modelRadarFiveTaskURLPattern.MatchString(resolved.Path) {
				return "", errors.New("five-task results link is outside the published data path")
			}
			return resolved.String(), nil
		}
	}
}

func isModelRadarFiveTaskPageOrigin(parsed *url.URL) bool {
	if parsed == nil {
		return false
	}
	if parsed.Scheme == "https" && parsed.Hostname() == "codexradar.com" {
		return true
	}
	return parsed.Scheme == "http" && slices.Contains([]string{"localhost", "127.0.0.1", "::1"}, parsed.Hostname())
}

func normalizeModelRadarFiveTask(payload modelRadarFiveTaskResultsPayload, resultsURL string) (*ModelRadarFiveTask, error) {
	if payload.Schema != 1 {
		return nil, fmt.Errorf("unsupported five-task schema %d", payload.Schema)
	}
	if !strings.HasPrefix(payload.RoundID, "codex-five-nailong-") || len(payload.Rows) == 0 {
		return nil, errors.New("five-task round identity or rows are missing")
	}
	verifiedAt, err := parseModelRadarTimestamp(payload.VerifiedAt)
	if err != nil {
		return nil, fmt.Errorf("invalid five-task verification time: %w", err)
	}
	startedAt, err := parseModelRadarTimestamp(payload.StartedAt)
	if err != nil {
		return nil, fmt.Errorf("invalid five-task start time: %w", err)
	}
	completedAt, err := parseModelRadarTimestamp(payload.CompletedAt)
	if err != nil || completedAt < startedAt {
		return nil, errors.New("five-task test interval is invalid")
	}

	board := &ModelRadarFiveTask{
		RoundID:         payload.RoundID,
		ScoreMax:        int(modelRadarFiveTaskScoreMax),
		VerifiedAt:      verifiedAt,
		TestStartedAt:   startedAt,
		TestCompletedAt: completedAt,
		Expected:        len(payload.Rows),
		TaskWeights:     modelRadarFiveTaskWeights,
		ModelNames:      make(map[string]string),
		ModelOrder:      make([]string, 0),
		ResultsURL:      resultsURL,
		Cells:           make([]ModelRadarFiveTaskCell, 0, len(payload.Rows)),
	}
	seen := make(map[string]struct{}, len(payload.Rows))
	for _, row := range payload.Rows {
		modelName, effort, key, err := validateModelRadarIdentity(row.Model, row.Effort)
		if err != nil {
			return nil, err
		}
		if modelName != row.Model || effort != row.Effort {
			return nil, errors.New("five-task row identity is not normalized")
		}
		if _, duplicate := seen[key]; duplicate {
			return nil, fmt.Errorf("duplicate five-task row %s", key)
		}
		seen[key] = struct{}{}
		if !slices.Contains(modelRadarFiveTaskEfforts, row.Effort) {
			return nil, fmt.Errorf("five-task row %s has an unsupported effort", key)
		}
		if _, known := board.ModelNames[row.Model]; !known {
			board.ModelNames[row.Model] = row.Model
			board.ModelOrder = append(board.ModelOrder, row.Model)
		}
		if row.Score150 == nil || !isFiniteInRange(*row.Score150, 0, modelRadarFiveTaskScoreMax) {
			return nil, fmt.Errorf("five-task score for %s is invalid", key)
		}
		if len(row.Grades) != len(modelRadarFiveTaskWeights) {
			return nil, fmt.Errorf("five-task row %s does not contain every task grade", key)
		}
		taskScores := make(map[string]float64, len(row.Grades))
		var total float64
		for task, weight := range modelRadarFiveTaskWeights {
			grade, ok := row.Grades[task]
			if !ok {
				return nil, fmt.Errorf("five-task row %s is missing %s", key, task)
			}
			if task == "pompeii" || task == "candy" {
				if !isFiniteInRange(grade, 0, 1) {
					return nil, fmt.Errorf("five-task %s grade for %s is out of range", task, key)
				}
				grade *= 100
			} else if !isFiniteInRange(grade, 0, 100) {
				return nil, fmt.Errorf("five-task %s grade for %s is out of range", task, key)
			}
			taskScores[task] = grade
			total += grade * weight / 100
		}
		if math.Abs(total-*row.Score150) > 0.011 {
			return nil, fmt.Errorf("five-task score for %s differs from its published task grades", key)
		}
		if row.Metrics.CostUSD == nil || row.Metrics.ElapsedSeconds == nil || row.TotalMetrics.CostUSD == nil || row.TotalMetrics.ElapsedSeconds == nil ||
			!isFiniteInRange(*row.Metrics.CostUSD, 0, math.MaxFloat64) || !isFiniteInRange(*row.Metrics.ElapsedSeconds, 0, math.MaxFloat64) ||
			!isFiniteInRange(*row.TotalMetrics.CostUSD, 0, math.MaxFloat64) || !isFiniteInRange(*row.TotalMetrics.ElapsedSeconds, 0, math.MaxFloat64) {
			return nil, fmt.Errorf("five-task metrics for %s are invalid", key)
		}
		cellCost := *row.TotalMetrics.CostUSD
		cellMinutes := *row.TotalMetrics.ElapsedSeconds / 60
		if !isFiniteInRange(cellMinutes, 0, math.MaxFloat64) {
			return nil, fmt.Errorf("five-task runtime for %s is out of range", key)
		}
		cell := ModelRadarFiveTaskCell{
			Model: row.Model, Effort: row.Effort, Score: row.Score150,
			GradedTasks: len(modelRadarFiveTaskWeights), RequiredTasks: len(modelRadarFiveTaskWeights),
			TaskScores: taskScores,
			CostUSD:    &cellCost, DurationMinutes: &cellMinutes,
			NailongRubric: ModelRadarFiveTaskNailongRubric{Scores: row.Review.Scores},
		}
		board.Cells = append(board.Cells, cell)
	}
	board.Graded = len(board.Cells)
	return board, nil
}
