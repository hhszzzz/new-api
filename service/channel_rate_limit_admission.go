package service

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/model"
	"github.com/go-redis/redis/v8"
)

// Mask bits returned by the acquire script when a limit layer blocks a request.
const (
	channelRateLimitMaskAggregateRPM         = 1
	channelRateLimitMaskAggregateUserRPM     = 2
	channelRateLimitMaskChildRPM             = 4
	channelRateLimitMaskChildUserRPM         = 8
	channelRateLimitMaskAggregateConcurrency = 16
	channelRateLimitMaskChildConcurrency     = 32
)

// noteMaskedRPMRejections records RPM rejections that the script reported via
// the blocked mask, which is the only place a child-only RPM block appears.
func noteMaskedRPMRejections(observation *ChannelRateLimitObservation, channelID, userId int, mask int64) {
	for _, rejection := range []struct {
		bit   int64
		pool  string
		scope string
	}{
		{channelRateLimitMaskAggregateRPM, "total", "aggregate"},
		{channelRateLimitMaskAggregateUserRPM, "user", "aggregate"},
		{channelRateLimitMaskChildRPM, "total", "channel"},
		{channelRateLimitMaskChildUserRPM, "user", "channel"},
	} {
		if mask&rejection.bit != 0 {
			observation.noteRejectedInScope(channelID, userId, "rpm", rejection.pool, rejection.scope)
		}
	}
}

func channelAdmissionResultInt(result []any, index int) int64 {
	if index >= len(result) {
		return 0
	}
	switch value := result[index].(type) {
	case int64:
		return value
	case string:
		parsed, _ := strconv.ParseInt(value, 10, 64)
		return parsed
	case []byte:
		parsed, _ := strconv.ParseInt(string(value), 10, 64)
		return parsed
	default:
		return 0
	}
}

func channelAdmissionResultString(result []any, index int) string {
	if index >= len(result) || result[index] == nil {
		return ""
	}
	switch value := result[index].(type) {
	case string:
		return value
	case []byte:
		return string(value)
	default:
		return fmt.Sprint(value)
	}
}

func removeChannelAdmissionWaiter(client *redis.Client, channel *model.Channel, userID int, leaseID, member, reason string) {
	if client == nil || channel == nil || leaseID == "" || member == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = client.Eval(ctx, channelAdmissionRemoveWaiterScript, channelRateLimitKeysForChannel(channel, userID), leaseID, member, reason, channelAdmissionMetricsTTL.Milliseconds()).Err()
}

const channelAdmissionAcquireScript = `
local now = redis.call('TIME')
local now_ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
local minute = math.floor(now_ms / 60000)
local lease_id = ARGV[1]
local rpm_limit = tonumber(ARGV[2])
local channel_limit = tonumber(ARGV[3])
local user_rpm_limit = tonumber(ARGV[4])
local user_limit = tonumber(ARGV[5])
local lease_ttl = tonumber(ARGV[6])
local priority = tonumber(ARGV[7])
local user_id = ARGV[8]
local max_waiting = tonumber(ARGV[9])
local max_waiting_user = tonumber(ARGV[10])
local wait_ttl = tonumber(ARGV[11])
local soup_mode = ARGV[12]
local soup_after = tonumber(ARGV[13])
local soup_interval = tonumber(ARGV[14])
local soup_ratio = tonumber(ARGV[15])
local no_wait = tonumber(ARGV[16]) == 1
local prefix = ARGV[17]
local user_concurrency_limits = cjson.decode(ARGV[20])
local child_channel_id = tonumber(ARGV[21]) or 0
local child_rpm_limit = tonumber(ARGV[22])
local child_channel_limit = tonumber(ARGV[23])
local child_user_rpm_limit = tonumber(ARGV[24])
local child_user_limit = tonumber(ARGV[25])
local child_priority = tonumber(ARGV[26])
local child_user_concurrency_limits = cjson.decode(ARGV[27])
local model_limit = tonumber(ARGV[28]) or 0
local child_enabled = (child_rpm_limit > 0) or (child_channel_limit > 0) or (child_user_rpm_limit > 0) or (child_user_limit > 0)
local queue_priority = math.max(priority, child_priority)
local active_user_key = prefix .. ':active:user:' .. user_id
local waiting_user_key = prefix .. ':waiting:user:' .. user_id
local child_prefix = prefix .. ':channel:' .. child_channel_id
local child_active_user_key = child_prefix .. ':active:user:' .. user_id
local function metric(name, amount)
  local member = tostring(minute) .. '|' .. name
  redis.call('HINCRBY', KEYS[9], member, amount or 1)
  redis.call('ZADD', KEYS[10], now_ms, member)
  redis.call('PEXPIRE', KEYS[9], tonumber(ARGV[18]))
  redis.call('PEXPIRE', KEYS[10], tonumber(ARGV[18]))
end
local function wait_bucket(elapsed)
  if elapsed <= 100 then return 'wait_le_100ms' end
  if elapsed <= 500 then return 'wait_le_500ms' end
  if elapsed <= 1000 then return 'wait_le_1s' end
  if elapsed <= 5000 then return 'wait_le_5s' end
  if elapsed <= 15000 then return 'wait_le_15s' end
  if elapsed <= 30000 then return 'wait_le_30s' end
  if elapsed <= 60000 then return 'wait_le_60s' end
  if elapsed <= 120000 then return 'wait_le_120s' end
  if elapsed <= 300000 then return 'wait_le_300s' end
  return 'wait_gt_300s'
end
-- Sweep expired aggregate leases and, for each, its nested child lease.
local expired = redis.call('ZRANGEBYSCORE', KEYS[2], '-inf', now_ms - lease_ttl, 'LIMIT', 0, tonumber(ARGV[19]))
for _, id in ipairs(expired) do
  local meta = redis.call('HGET', KEYS[8], id)
  if meta then
    local fields = {}
    for field in string.gmatch(meta, '([^|]+)') do table.insert(fields, field) end
    local uid = fields[1]
    local meta_channel_id = tonumber(fields[3]) or 0
    if uid then
      redis.call('ZREM', prefix .. ':active:user:' .. uid, id)
      if meta_channel_id > 0 then
        redis.call('ZREM', prefix .. ':channel:' .. meta_channel_id .. ':active', id)
        redis.call('ZREM', prefix .. ':channel:' .. meta_channel_id .. ':active:user:' .. uid, id)
        redis.call('HDEL', prefix .. ':channel:' .. meta_channel_id .. ':lease:meta', id)
      end
    end
    redis.call('HDEL', KEYS[8], id)
  end
  redis.call('ZREM', KEYS[2], id)
end
redis.call('ZREMRANGEBYSCORE', active_user_key, '-inf', now_ms - lease_ttl)
local existing_active = redis.call('ZSCORE', KEYS[2], lease_id)
local existing_model_active = model_limit > 0 and redis.call('ZSCORE', KEYS[20], lease_id)
if existing_active or existing_model_active then return {1, 0, 0, 0, 0, 0, 0} end
-- Repair stale queue entries; legacy wait meta has four fields, new meta six.
local stale_members = redis.call('ZRANGE', KEYS[5], 0, -1)
for _, member in ipairs(stale_members) do
  local queued_id = string.match(member, '^%d+|%d+|(.+)$')
  local meta = queued_id and redis.call('HGET', KEYS[6], queued_id) or nil
  local enqueued = tonumber(string.match(member, '^(%d+)|'))
  if not meta or not enqueued or now_ms - enqueued >= wait_ttl then
    local uid = meta and tonumber(string.match(meta, '^([^|]+)')) or nil
    redis.call('ZREM', KEYS[5], member)
    if uid then redis.call('ZREM', prefix .. ':waiting:user:' .. uid, member) end
    if queued_id then redis.call('HDEL', KEYS[6], queued_id) end
  end
end
local stored_wait_meta = redis.call('HGET', KEYS[6], lease_id)
if stored_wait_meta == false then stored_wait_meta = nil end
local waiting_member = nil
local wait_enqueued = nil
local was_waiting = stored_wait_meta ~= nil
if stored_wait_meta then
  -- Field order is user_id|priority|enqueued|sequence|child_id|child_total|child_user;
  -- legacy meta has the same first four fields. Never take the trailing fields.
  local meta_fields = {}
  for field in string.gmatch(stored_wait_meta, '([^|]+)') do table.insert(meta_fields, field) end
  local enqueued = meta_fields[3]
  local sequence = meta_fields[4]
  if enqueued and sequence then
    wait_enqueued = tonumber(enqueued)
    waiting_member = string.format('%013d|%020d|%s', tonumber(enqueued), tonumber(sequence), lease_id)
    -- Re-store the live queue priority and child limits so a tightened cap or
    -- changed priority applies to a request that is already queued.
    redis.call('ZADD', KEYS[5], -queue_priority, waiting_member)
    redis.call('HSET', KEYS[6], lease_id, user_id .. '|' .. queue_priority .. '|' .. enqueued .. '|' .. sequence .. '|' .. child_channel_id .. '|' .. child_channel_limit .. '|' .. child_user_limit)
    redis.call('PEXPIRE', KEYS[6], wait_ttl * 2)
  end
end
-- Four RPM checks: aggregate total/user and this child's total/user.
local aggregate_rpm_blocked = false
if rpm_limit > 0 and tonumber(redis.call('HGET', KEYS[1], 'minute')) == minute then
  aggregate_rpm_blocked = (tonumber(redis.call('HGET', KEYS[1], 'count')) or 0) >= rpm_limit
end
local aggregate_user_rpm_blocked = false
if user_rpm_limit > 0 and tonumber(redis.call('HGET', KEYS[3], 'minute')) == minute then
  aggregate_user_rpm_blocked = (tonumber(redis.call('HGET', KEYS[3], 'count')) or 0) >= user_rpm_limit
end
local child_rpm_blocked = false
if child_rpm_limit > 0 and tonumber(redis.call('HGET', KEYS[14], 'minute')) == minute then
  child_rpm_blocked = (tonumber(redis.call('HGET', KEYS[14], 'count')) or 0) >= child_rpm_limit
end
local child_user_rpm_blocked = false
if child_user_rpm_limit > 0 and tonumber(redis.call('HGET', KEYS[16], 'minute')) == minute then
  child_user_rpm_blocked = (tonumber(redis.call('HGET', KEYS[16], 'count')) or 0) >= child_user_rpm_limit
end
local blocked_mask = 0
if aggregate_rpm_blocked then blocked_mask = blocked_mask + 1 end
if aggregate_user_rpm_blocked then blocked_mask = blocked_mask + 2 end
if child_rpm_blocked then blocked_mask = blocked_mask + 4 end
if child_user_rpm_blocked then blocked_mask = blocked_mask + 8 end
if aggregate_rpm_blocked or aggregate_user_rpm_blocked or child_rpm_blocked or child_user_rpm_blocked then
  if waiting_member then
    redis.call('ZREM', KEYS[5], waiting_member)
    redis.call('ZREM', waiting_user_key, waiting_member)
    redis.call('HDEL', KEYS[6], lease_id)
  end
  return {-1, 0, 0, 0, 0, waiting_member or '', blocked_mask}
end
local total_active = tonumber(redis.call('ZCARD', KEYS[2]))
local total_blocked = channel_limit > 0 and total_active >= channel_limit
local own_active = tonumber(redis.call('ZCARD', active_user_key))
local user_blocked = user_limit > 0 and own_active >= user_limit
local child_total_active = 0
local child_total_blocked = false
local child_own_active = 0
local child_user_blocked = false
if child_enabled then
  child_total_active = tonumber(redis.call('ZCARD', KEYS[15]))
  child_total_blocked = child_channel_limit > 0 and child_total_active >= child_channel_limit
  child_own_active = tonumber(redis.call('ZCARD', child_active_user_key))
  child_user_blocked = child_user_limit > 0 and child_own_active >= child_user_limit
end
local concurrency_blocked = total_blocked or user_blocked or child_total_blocked or child_user_blocked
local waiting_count = tonumber(redis.call('ZCARD', KEYS[5]))
if not waiting_member then
  local needs_wait = concurrency_blocked or (channel_limit > 0 and waiting_count > 0)
  if no_wait and needs_wait then
    local mask = 0
    if total_blocked then mask = mask + 16 end
    if child_total_blocked then mask = mask + 32 end
    return {0, 0, 0, 0, 0, 0, mask}
  end
  if needs_wait then
    local user_wait_count = tonumber(redis.call('ZCARD', waiting_user_key))
    if waiting_count >= max_waiting or user_wait_count >= max_waiting_user then
      metric('queue_full')
      return {-2, 0, 0, 0, 0, 0, 0}
    end
  end
  local sequence = redis.call('INCR', KEYS[12])
  wait_enqueued = now_ms
  waiting_member = string.format('%013d|%020d|%s', now_ms, sequence, lease_id)
  redis.call('ZADD', KEYS[5], -queue_priority, waiting_member)
  redis.call('ZADD', waiting_user_key, now_ms, waiting_member)
  redis.call('HSET', KEYS[6], lease_id, user_id .. '|' .. queue_priority .. '|' .. now_ms .. '|' .. sequence .. '|' .. child_channel_id .. '|' .. child_channel_limit .. '|' .. child_user_limit)
  redis.call('PEXPIRE', KEYS[5], wait_ttl * 2)
  redis.call('PEXPIRE', waiting_user_key, wait_ttl * 2)
  redis.call('PEXPIRE', KEYS[6], wait_ttl * 2)
  redis.call('PEXPIRE', KEYS[12], wait_ttl * 2)
  waiting_count = waiting_count + 1
end
local queue = redis.call('ZRANGE', KEYS[5], 0, -1, 'WITHSCORES')
local eligible = {}
local index = 1
while index <= #queue do
  local member = queue[index]
  local queued_id = string.match(member, '^%d+|%d+|(.+)$')
  local meta = queued_id and redis.call('HGET', KEYS[6], queued_id) or nil
  if not meta then
    redis.call('ZREM', KEYS[5], member)
    if queued_id then redis.call('HDEL', KEYS[6], queued_id) end
  else
    local fields = {}
    for field in string.gmatch(meta, '([^|]+)') do table.insert(fields, field) end
    local uid = tonumber(fields[1])
    local queued_priority = tonumber(fields[2])
    local enqueued = tonumber(fields[3])
    local sequence = tonumber(fields[4])
    local meta_channel_id = tonumber(fields[5]) or 0
    local meta_child_channel_limit = tonumber(fields[6]) or 0
    local meta_child_user_limit = tonumber(fields[7]) or 0
    if not uid or not queued_priority or not enqueued or not sequence or now_ms - enqueued >= wait_ttl then
      redis.call('ZREM', KEYS[5], member)
      if uid then redis.call('ZREM', prefix .. ':waiting:user:' .. uid, member) end
      if queued_id then redis.call('HDEL', KEYS[6], queued_id) end
    else
      local user_active_key = prefix .. ':active:user:' .. uid
      redis.call('ZREMRANGEBYSCORE', user_active_key, '-inf', now_ms - lease_ttl)
      local user_active = tonumber(redis.call('ZCARD', user_active_key))
      local queued_limit = tonumber(user_concurrency_limits[tostring(uid)]) or 0
      local total_ok = channel_limit <= 0 or total_active < channel_limit
      local user_ok = queued_limit <= 0 or user_active < queued_limit
      local child_ok = true
      if meta_channel_id > 0 and (meta_child_channel_limit > 0 or meta_child_user_limit > 0) then
        local meta_child_active = tonumber(redis.call('ZCARD', prefix .. ':channel:' .. meta_channel_id .. ':active'))
        local meta_child_user_active = tonumber(redis.call('ZCARD', prefix .. ':channel:' .. meta_channel_id .. ':active:user:' .. uid))
        local meta_child_user_queued_limit = tonumber(child_user_concurrency_limits[tostring(uid)]) or 0
        local meta_child_total_ok = meta_child_channel_limit <= 0 or meta_child_active < meta_child_channel_limit
        local meta_child_user_ok = meta_child_user_limit <= 0 or meta_child_user_active < meta_child_user_limit
        child_ok = meta_child_total_ok and meta_child_user_ok
      end
      if total_ok and user_ok and child_ok then
        table.insert(eligible, {member=member, id=queued_id, uid=uid, priority=queued_priority, enqueued=enqueued})
      end
    end
  end
  index = index + 2
end
local winner = eligible[1]
local soup = false
if winner and soup_mode ~= 'off' then
  local low = nil
  for i = 2, #eligible do
    if eligible[i].priority < winner.priority then
      low = eligible[i]
      break
    end
  end
  if low and now_ms - low.enqueued >= soup_after then
    local soup_counts = redis.call('HMGET', KEYS[11], 'last_soup', 'grants', 'soup_grants')
    local last_soup = tonumber(soup_counts[1]) or 0
    local grants = tonumber(soup_counts[2]) or 0
    local soup_grants = tonumber(soup_counts[3]) or 0
    if soup_mode == 'interval' and (last_soup == 0 or now_ms - last_soup >= soup_interval) then
      winner = low
      soup = true
    elseif soup_mode == 'ratio' and (soup_grants + 1) * 100 <= (grants + soup_grants + 1) * soup_ratio then
      winner = low
      soup = true
    end
  end
end
if not winner or winner.id ~= lease_id then
  if no_wait and waiting_member then
    redis.call('ZREM', KEYS[5], waiting_member)
    redis.call('ZREM', waiting_user_key, waiting_member)
    redis.call('HDEL', KEYS[6], lease_id)
  end
  local mask = 0
  if concurrency_blocked then mask = mask + 16 end
  if child_enabled and child_total_blocked then mask = mask + 32 end
  return {0, 0, 0, 0, waiting_count, waiting_member or '', mask}
end
if model_limit > 0 then
  redis.call('ZREMRANGEBYSCORE', KEYS[20], '-inf', now_ms - lease_ttl)
  if tonumber(redis.call('ZCARD', KEYS[20])) >= model_limit then
    if waiting_member then
      redis.call('ZREM', KEYS[5], waiting_member)
      redis.call('ZREM', waiting_user_key, waiting_member)
      redis.call('HDEL', KEYS[6], lease_id)
    end
    return {-3, 0, 0, 0, waiting_count, waiting_member or '', 0}
  end
  redis.call('ZADD', KEYS[20], now_ms, lease_id)
  redis.call('PEXPIRE', KEYS[20], lease_ttl * 2)
end
local elapsed = math.max(0, now_ms - (wait_enqueued or now_ms))
-- Only configured layers consume counters; child counters are independent.
if rpm_limit > 0 then
  local count = tonumber(redis.call('HGET', KEYS[1], 'count')) or 0
  if tonumber(redis.call('HGET', KEYS[1], 'minute')) ~= minute then count = 0 end
  redis.call('HSET', KEYS[1], 'minute', minute, 'count', count + 1)
  redis.call('PEXPIRE', KEYS[1], 120000)
end
if user_rpm_limit > 0 or rpm_limit > 0 then
  local count = tonumber(redis.call('HGET', KEYS[3], 'count')) or 0
  if tonumber(redis.call('HGET', KEYS[3], 'minute')) ~= minute then count = 0 end
  redis.call('HSET', KEYS[3], 'minute', minute, 'count', count + 1)
  redis.call('PEXPIRE', KEYS[3], 120000)
  redis.call('ZADD', KEYS[13], now_ms, user_id)
  redis.call('PEXPIRE', KEYS[13], 120000)
end
if child_rpm_limit > 0 then
  local count = tonumber(redis.call('HGET', KEYS[14], 'count')) or 0
  if tonumber(redis.call('HGET', KEYS[14], 'minute')) ~= minute then count = 0 end
  redis.call('HSET', KEYS[14], 'minute', minute, 'count', count + 1)
  redis.call('PEXPIRE', KEYS[14], 120000)
end
if child_user_rpm_limit > 0 or child_rpm_limit > 0 then
  local count = tonumber(redis.call('HGET', KEYS[16], 'count')) or 0
  if tonumber(redis.call('HGET', KEYS[16], 'minute')) ~= minute then count = 0 end
  redis.call('HSET', KEYS[16], 'minute', minute, 'count', count + 1)
  redis.call('PEXPIRE', KEYS[16], 120000)
  redis.call('ZADD', KEYS[19], now_ms, user_id)
  redis.call('PEXPIRE', KEYS[19], 120000)
end
if channel_limit > 0 or user_limit > 0 then
  redis.call('ZADD', KEYS[2], now_ms, lease_id)
  redis.call('HSET', KEYS[8], lease_id, user_id .. '|' .. priority .. '|' .. child_channel_id)
  redis.call('PEXPIRE', KEYS[2], lease_ttl * 2)
  redis.call('PEXPIRE', KEYS[8], lease_ttl * 2)
end
if user_limit > 0 then
  redis.call('ZADD', active_user_key, now_ms, lease_id)
  redis.call('PEXPIRE', active_user_key, lease_ttl * 2)
end
if child_channel_limit > 0 or child_user_limit > 0 then
  redis.call('ZADD', KEYS[15], now_ms, lease_id)
  redis.call('HSET', KEYS[18], lease_id, user_id .. '|' .. child_priority)
  redis.call('PEXPIRE', KEYS[15], lease_ttl * 2)
  redis.call('PEXPIRE', KEYS[18], lease_ttl * 2)
end
if child_user_limit > 0 then
  redis.call('ZADD', child_active_user_key, now_ms, lease_id)
  redis.call('PEXPIRE', child_active_user_key, lease_ttl * 2)
end
if waiting_member then
  redis.call('ZREM', KEYS[5], waiting_member)
  redis.call('ZREM', waiting_user_key, waiting_member)
  redis.call('HDEL', KEYS[6], lease_id)
  redis.call('HINCRBY', KEYS[11], 'grants', soup and 0 or 1)
  redis.call('HINCRBY', KEYS[11], 'soup_grants', soup and 1 or 0)
  if soup then redis.call('HSET', KEYS[11], 'last_soup', now_ms) end
  redis.call('PEXPIRE', KEYS[11], tonumber(ARGV[18]))
  if was_waiting then metric(wait_bucket(elapsed)) end
end
metric('grants')
if queue_priority > 0 then metric('priority_grants') end
if soup then metric('soup_grants') end
return {1, soup and 2 or 0, 0, 0, waiting_count, waiting_member or '', 0}
`

const channelAdmissionRemoveWaiterScript = `
local now = redis.call('TIME')
local now_ms = tonumber(now[1]) * 1000 + math.floor(tonumber(now[2]) / 1000)
local member = ARGV[2]
if member ~= '' then
  redis.call('ZREM', KEYS[5], member)
  redis.call('ZREM', KEYS[7], member)
  redis.call('HDEL', KEYS[6], ARGV[1])
end
local minute = math.floor(now_ms / 60000)
if ARGV[3] == 'timeout' then
  local metric_member = tostring(minute) .. '|timeout'
  redis.call('HINCRBY', KEYS[9], metric_member, 1)
  redis.call('ZADD', KEYS[10], now_ms, metric_member)
  local enqueued = tonumber(string.match(member, '^(%d+)|'))
  if enqueued then
    local elapsed = math.max(0, now_ms - enqueued)
    local wait_metric = 'wait_gt_300s'
    if elapsed <= 100 then wait_metric = 'wait_le_100ms'
    elseif elapsed <= 500 then wait_metric = 'wait_le_500ms'
    elseif elapsed <= 1000 then wait_metric = 'wait_le_1s'
    elseif elapsed <= 5000 then wait_metric = 'wait_le_5s'
    elseif elapsed <= 15000 then wait_metric = 'wait_le_15s'
    elseif elapsed <= 30000 then wait_metric = 'wait_le_30s'
    elseif elapsed <= 60000 then wait_metric = 'wait_le_60s'
    elseif elapsed <= 120000 then wait_metric = 'wait_le_120s'
    elseif elapsed <= 300000 then wait_metric = 'wait_le_300s' end
    local wait_member = tostring(minute) .. '|' .. wait_metric
    redis.call('HINCRBY', KEYS[9], wait_member, 1)
    redis.call('ZADD', KEYS[10], now_ms, wait_member)
  end
  redis.call('PEXPIRE', KEYS[9], tonumber(ARGV[4]))
  redis.call('PEXPIRE', KEYS[10], tonumber(ARGV[4]))
end
return 1
`
