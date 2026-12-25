package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/tokenkit"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"golang.org/x/time/rate"
)

type UserStreamPacer struct {
	limit            int
	modelName        string
	waiters          []streamRateWaiter
	firstDelayWaiter streamRateWaiter
	firstDelay       time.Duration
	observation      *UserRateLimitObservation
	pacing           atomic.Int32
	sharedPacing     *atomic.Int32

	firstMu        sync.Mutex
	firstDone      chan struct{}
	firstCompleted bool
	firstErr       error
}

func NewUserStreamPacer(limit int, modelName string, observation *UserRateLimitObservation) *UserStreamPacer {
	if limit <= 0 {
		return nil
	}
	return &UserStreamPacer{
		limit:       limit,
		modelName:   modelName,
		waiters:     []streamRateWaiter{rate.NewLimiter(rate.Limit(limit), limit)},
		observation: observation,
	}
}

func newUserStreamPacerWithWaiter(limit int, modelName string, observation *UserRateLimitObservation, waiter streamRateWaiter) *UserStreamPacer {
	return &UserStreamPacer{limit: limit, modelName: modelName, observation: observation, waiters: []streamRateWaiter{waiter}}
}

func newRequestStreamPacer(c *gin.Context, policy UserRateLimitPolicy, modelName string, observation *UserRateLimitObservation) *UserStreamPacer {
	limit := minimumPositive(policy.StreamTPSLimit, policy.SharedStreamTPSLimit)
	if limit <= 0 && policy.FirstTokenDelayMs <= 0 {
		return nil
	}
	waiters := make([]streamRateWaiter, 0, 2)
	if policy.StreamTPSLimit > 0 {
		waiters = append(waiters, rate.NewLimiter(rate.Limit(policy.StreamTPSLimit), policy.StreamTPSLimit))
	}
	if policy.SharedStreamTPSLimit > 0 && policy.Group != "" {
		waiters = append(waiters, &groupStreamRateWaiter{
			c:           c,
			group:       policy.Group,
			limit:       policy.SharedStreamTPSLimit,
			observation: observation,
		})
	}
	pacer := &UserStreamPacer{
		limit:       limit,
		modelName:   modelName,
		waiters:     waiters,
		observation: observation,
	}
	if policy.FirstTokenDelayMs > 0 {
		pacer.firstDelay = time.Duration(policy.FirstTokenDelayMs) * time.Millisecond
		startedAt := common.GetContextKeyTime(c, constant.ContextKeyRequestStartTime)
		if startedAt.IsZero() {
			startedAt = time.Now()
		}
		pacer.firstDelayWaiter = &firstTokenDelayWaiter{
			deadline: startedAt.Add(pacer.firstDelay),
		}
	}
	return pacer
}

func (p *UserStreamPacer) PacePayload(ctx context.Context, payload []byte) error {
	if p == nil {
		return nil
	}
	text := streamPayloadText(payload)
	visibleText := streamPayloadVisibleText(payload)
	hasRateLimit := p.limit > 0 && len(p.waiters) > 0 && text != ""
	hasFirstDelay := p.firstDelayWaiter != nil && visibleText != ""
	if !hasRateLimit && !hasFirstDelay {
		return nil
	}
	tokens := 1
	if hasRateLimit {
		tokens = tokenkit.Count(p.modelName, text)
		if tokens < 1 {
			tokens = 1
		}
	}
	p.pacingCounter().Add(1)
	defer p.pacingCounter().Add(-1)

	if hasFirstDelay {
		leader, done := p.beginFirstVisibleText()
		if leader {
			started := time.Now()
			waiters := []streamRateWaiter{p.firstDelayWaiter}
			if hasRateLimit {
				waiters = append(waiters, streamRateWaiterFunc(p.waitForRateTokens))
			}
			err := waitForStreamRates(ctx, waiters, tokens)
			p.finishFirstVisibleText(err)
			if err == nil {
				p.observation.noteFirstTokenWait(time.Since(started))
			}
			return err
		}
		if done != nil {
			select {
			case <-done:
				if err := p.firstVisibleTextError(); err != nil {
					return err
				}
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}

	if hasRateLimit {
		return p.waitForRateTokens(ctx, tokens)
	}
	return nil
}

func (p *UserStreamPacer) NewRealtimeResponsePacer(startedAt time.Time) *UserStreamPacer {
	if p == nil || p.firstDelay <= 0 {
		return p
	}
	if startedAt.IsZero() {
		startedAt = time.Now()
	}
	return &UserStreamPacer{
		limit:            p.limit,
		modelName:        p.modelName,
		waiters:          p.waiters,
		firstDelayWaiter: &firstTokenDelayWaiter{deadline: startedAt.Add(p.firstDelay)},
		firstDelay:       p.firstDelay,
		observation:      p.observation,
		sharedPacing:     p.pacingCounter(),
	}
}

func (p *UserStreamPacer) pacingCounter() *atomic.Int32 {
	if p.sharedPacing != nil {
		return p.sharedPacing
	}
	return &p.pacing
}

func (p *UserStreamPacer) waitForRateTokens(ctx context.Context, tokens int) error {
	started := time.Now()
	remaining := tokens
	for remaining > 0 {
		chunk := remaining
		if chunk > p.limit {
			chunk = p.limit
		}
		if err := waitForStreamRates(ctx, p.waiters, chunk); err != nil {
			return err
		}
		remaining -= chunk
	}
	p.observation.notePacing(tokens, time.Since(started))
	return nil
}

func (p *UserStreamPacer) beginFirstVisibleText() (bool, <-chan struct{}) {
	p.firstMu.Lock()
	defer p.firstMu.Unlock()
	if p.firstCompleted {
		return false, nil
	}
	if p.firstDone != nil {
		return false, p.firstDone
	}
	p.firstDone = make(chan struct{})
	return true, p.firstDone
}

func (p *UserStreamPacer) finishFirstVisibleText(err error) {
	p.firstMu.Lock()
	p.firstErr = err
	p.firstCompleted = true
	if p.firstDone != nil {
		close(p.firstDone)
	}
	p.firstMu.Unlock()
}

func (p *UserStreamPacer) firstVisibleTextError() error {
	p.firstMu.Lock()
	defer p.firstMu.Unlock()
	return p.firstErr
}

func waitForStreamRates(ctx context.Context, waiters []streamRateWaiter, tokens int) error {
	if len(waiters) == 1 {
		return waiters[0].WaitN(ctx, tokens)
	}
	waitContext, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan error, len(waiters))
	for _, waiter := range waiters {
		go func(waiter streamRateWaiter) {
			results <- waiter.WaitN(waitContext, tokens)
		}(waiter)
	}
	var firstError error
	for range waiters {
		if err := <-results; err != nil && firstError == nil {
			firstError = err
			cancel()
		}
	}
	return firstError
}

type groupStreamRateWaiter struct {
	c           *gin.Context
	group       string
	limit       int
	observation *UserRateLimitObservation
}

func (w *groupStreamRateWaiter) WaitN(ctx context.Context, tokens int) error {
	if tokens <= 0 || w == nil || w.limit <= 0 || w.group == "" {
		return nil
	}
	started := time.Now()
	wait, err := reserveGroupStreamTokens(ctx, w.group, w.limit, tokens)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		w.observation.noteRedisFailOpen("shared_tps")
		logger.LogWarn(w.c, fmt.Sprintf("group shared TPS limiter failed open: group=%s request=%s error=%s", w.group, w.c.GetString(common.RequestIdKey), err.Error()))
		return nil
	}
	if wait > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	w.observation.noteSharedPacing(tokens, time.Since(started))
	return nil
}

func reserveGroupStreamTokens(ctx context.Context, group string, limit, tokens int) (time.Duration, error) {
	if limit <= 0 || tokens <= 0 || strings.TrimSpace(group) == "" {
		return 0, nil
	}
	client, enabled := getUserRateLimitRedisClient()
	if !enabled {
		return 0, errors.New("redis disabled")
	}
	delayMicros, err := client.Eval(ctx, `
	local now = redis.call('TIME')
	local now_us = tonumber(now[1]) * 1000000 + tonumber(now[2])
	local rate = tonumber(ARGV[1])
	local requested = tonumber(ARGV[2])
	local tokens = tonumber(redis.call('HGET', KEYS[1], 'tokens'))
	local last_us = tonumber(redis.call('HGET', KEYS[1], 'last_us'))
	if not tokens or not last_us then
	  tokens = rate
	  last_us = now_us
	end
	if now_us > last_us then
	  tokens = math.min(rate, tokens + ((now_us - last_us) * rate / 1000000))
	  last_us = now_us
	end
	local delay_us = 0
	if tokens >= requested then
	  tokens = tokens - requested
	else
	  local deficit = requested - tokens
	  tokens = 0
	  last_us = last_us + math.ceil(deficit * 1000000 / rate)
	  delay_us = math.max(0, last_us - now_us)
	end
	redis.call('HSET', KEYS[1], 'tokens', tokens, 'last_us', last_us)
	redis.call('PEXPIRE', KEYS[1], math.ceil(delay_us / 1000) + 2000)
	return math.ceil(delay_us)`, []string{groupStreamTPSKey(group)}, limit, tokens).Int64()
	if err != nil {
		return 0, err
	}
	return time.Duration(delayMicros) * time.Microsecond, nil
}

func groupStreamTPSKey(group string) string {
	return "group_rate_limit:stream_tps:" + groupRateLimitKeyID(group)
}

func streamPayloadText(payload []byte) string {
	return streamPayloadTexts(payload, true)
}

func streamPayloadVisibleText(payload []byte) string {
	return streamPayloadTexts(payload, false)
}

func streamPayloadTexts(payload []byte, includeToolArguments bool) string {
	raw := strings.TrimSpace(string(payload))
	if raw == "" || raw == "[DONE]" || !gjson.Valid(raw) {
		return ""
	}
	root := gjson.Parse(raw)
	eventType := root.Get("type").String()
	var texts []string
	appendString := func(result gjson.Result) {
		if result.Type == gjson.String && result.String() != "" {
			texts = append(texts, result.String())
		}
	}
	appendJSON := func(result gjson.Result) {
		if result.Exists() && result.Raw != "" && result.Raw != "null" && result.Raw != "{}" {
			texts = append(texts, result.Raw)
		}
	}

	if strings.Contains(eventType, "delta") && !strings.Contains(eventType, "audio.delta") {
		switch {
		case strings.Contains(eventType, "output_text"),
			strings.Contains(eventType, "reasoning"),
			strings.Contains(eventType, "thinking"),
			strings.Contains(eventType, "transcript"):
			appendString(root.Get("delta"))
		case includeToolArguments && (strings.Contains(eventType, "function_call_arguments") || strings.Contains(eventType, "tool")):
			appendString(root.Get("delta"))
		}
	}

	root.Get("choices").ForEach(func(_, choice gjson.Result) bool {
		delta := choice.Get("delta")
		appendString(delta.Get("content"))
		appendString(delta.Get("reasoning_content"))
		appendString(delta.Get("reasoning"))
		if includeToolArguments {
			appendString(delta.Get("function_call.arguments"))
			delta.Get("tool_calls").ForEach(func(_, tool gjson.Result) bool {
				appendString(tool.Get("function.arguments"))
				return true
			})
		}
		appendString(choice.Get("text"))
		return true
	})

	appendString(root.Get("delta.text"))
	appendString(root.Get("delta.thinking"))
	if includeToolArguments {
		appendString(root.Get("delta.partial_json"))
	}
	appendString(root.Get("content_block.text"))

	root.Get("candidates").ForEach(func(_, candidate gjson.Result) bool {
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			appendString(part.Get("text"))
			if includeToolArguments {
				appendJSON(part.Get("functionCall.args"))
			}
			return true
		})
		return true
	})

	return strings.Join(texts, "")
}
