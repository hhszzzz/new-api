package prompt_audit_setting

import (
	"slices"
	"sort"
	"strconv"
	"strings"
)

func normalizeEndpoint(endpoint Endpoint, index int) Endpoint {
	endpoint.ID = strings.TrimSpace(endpoint.ID)
	if endpoint.ID == "" {
		endpoint.ID = "endpoint-" + strconv.Itoa(index+1)
	}
	endpoint.Name = strings.TrimSpace(endpoint.Name)
	if endpoint.Name == "" {
		endpoint.Name = endpoint.ID
	}
	endpoint.BaseURL = strings.TrimRight(strings.TrimSpace(endpoint.BaseURL), "/")
	endpoint.Token = strings.TrimSpace(endpoint.Token)
	endpoint.Model = strings.TrimSpace(endpoint.Model)
	endpoint.Protocol = NormalizeEndpointProtocol(endpoint.Protocol)
	endpoint.Purpose = strings.ToLower(strings.TrimSpace(endpoint.Purpose))
	if endpoint.Purpose == "" {
		endpoint.Purpose = EndpointPurposeClassify
	}
	if endpoint.Purpose == EndpointPurposeClassify && endpoint.Directions == nil {
		endpoint.Directions = []string{"input", "output"}
	}
	for index := range endpoint.Directions {
		endpoint.Directions[index] = strings.ToLower(strings.TrimSpace(endpoint.Directions[index]))
	}
	sort.Strings(endpoint.Directions)
	if endpoint.Model == "" {
		// TypeSafe and Moderation nodes have their own defaults: DefaultModel is a
		// Qwen3Guard repository id that those APIs would reject.
		switch endpoint.Protocol {
		case EndpointProtocolTypeSafe:
			endpoint.Model = DefaultTypeSafeModel
		case EndpointProtocolModeration:
			endpoint.Model = DefaultModerationModel
		default:
			endpoint.Model = DefaultModel
		}
	}
	if endpoint.Protocol == EndpointProtocolTypeSafe {
		if endpoint.BlockThreshold == 0 {
			endpoint.BlockThreshold = DefaultBlockThreshold
		}
		if endpoint.ReviewThreshold == 0 {
			endpoint.ReviewThreshold = DefaultReviewThreshold
		}
	}
	if endpoint.TimeoutMS == 0 {
		endpoint.TimeoutMS = DefaultEndpointTimeoutMS
	}
	if endpoint.InputLimit == 0 {
		endpoint.InputLimit = DefaultEndpointInputLimit
	}
	if endpoint.Concurrency == 0 {
		endpoint.Concurrency = DefaultEndpointConcurrency
	}
	return endpoint
}

// NormalizeEndpointProtocol maps a stored protocol to one of the supported
// values, treating an empty value as the original Qwen3Guard node. It is
// exported because async audit workers rebuild a snapshot from an older record
// and must resolve the same protocol the live configuration uses.
func NormalizeEndpointProtocol(protocol string) string {
	switch strings.ToLower(strings.TrimSpace(protocol)) {
	case EndpointProtocolTypeSafe:
		return EndpointProtocolTypeSafe
	case EndpointProtocolModeration:
		return EndpointProtocolModeration
	default:
		return EndpointProtocolQwen3Guard
	}
}

// IsTypeSafeEndpoint reports whether the node is called over the TypeSafe
// /v1/systemone API rather than as an OpenAI-compatible chat completion.
func (endpoint Endpoint) IsTypeSafeEndpoint() bool {
	return NormalizeEndpointProtocol(endpoint.Protocol) == EndpointProtocolTypeSafe
}

// IsModerationEndpoint reports whether the node is called over the
// OpenAI-compatible /v1/moderations API.
func (endpoint Endpoint) IsModerationEndpoint() bool {
	return NormalizeEndpointProtocol(endpoint.Protocol) == EndpointProtocolModeration
}

// HasEnabledModerationInputEndpoint reports whether at least one enabled
// moderation classification endpoint accepts input direction requests.
func (setting PromptAuditSetting) HasEnabledModerationInputEndpoint() bool {
	for _, endpoint := range setting.Endpoints {
		if !endpoint.Enabled || endpoint.Purpose == EndpointPurposeReview || !endpoint.IsModerationEndpoint() {
			continue
		}
		if len(endpoint.Directions) == 0 || slices.Contains(endpoint.Directions, "input") {
			return true
		}
	}
	return false
}

func normalizedWordlistAction(action string) string {
	action = strings.ToLower(strings.TrimSpace(action))
	if action == "" {
		return WordlistActionBlock
	}
	return action
}

func NormalizeWordlistAction(action string) string {
	return normalizedWordlistAction(action)
}
