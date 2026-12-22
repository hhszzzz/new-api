package toolconv

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
)

type claudeChatTool struct {
	definition json.RawMessage
	active     bool
}

type claudeToolChange struct {
	Type       string          `json:"type"`
	Name       string          `json:"name"`
	ToolName   string          `json:"tool_name"`
	Definition json.RawMessage `json:"definition"`
}

// materializeClaudeDeferredTools applies Claude Code's deferred-tool history
// to the request's current tool set. Chat has no mid-conversation tool controls,
// so tool changes are folded into its one top-level tools list before rendering.
func materializeClaudeDeferredTools(request *dto.ClaudeRequest) error {
	if request == nil {
		return nil
	}
	initialTools, err := claudeRequestToolList(request)
	if err != nil {
		return err
	}

	entries := make([]claudeChatTool, 0, len(initialTools))
	byName := make(map[string]int, len(initialTools))
	for index, tool := range initialTools {
		definition, err := claudeToolJSON(tool)
		if err != nil {
			return fmt.Errorf("tools[%d]: %w", index, err)
		}
		name, deferred, err := claudeToolDefinitionInfo(definition)
		if err != nil {
			return fmt.Errorf("tools[%d]: %w", index, err)
		}
		appendClaudeChatTool(&entries, byName, definition, name, !deferred)
	}
	for messageIndex, message := range request.Messages {
		if message.IsStringContent() {
			continue
		}
		blocks, err := message.ParseContent()
		if err != nil {
			return fmt.Errorf("messages[%d].content: %w", messageIndex, err)
		}
		if err := applyClaudeToolChanges(blocks, &entries, byName); err != nil {
			return fmt.Errorf("messages[%d].content: %w", messageIndex, err)
		}
	}

	if len(entries) == 0 && request.Tools == nil {
		return nil
	}
	activeTools := make([]any, 0, len(entries))
	for _, entry := range entries {
		if entry.active {
			activeTools = append(activeTools, append(json.RawMessage(nil), entry.definition...))
		}
	}
	request.Tools = activeTools
	return nil
}

func claudeRequestToolList(request *dto.ClaudeRequest) ([]any, error) {
	if request.Tools == nil {
		return nil, nil
	}
	if tools := request.GetTools(); tools != nil {
		return tools, nil
	}
	raw, err := kitutil.Marshal(request.Tools)
	if err != nil {
		return nil, fmt.Errorf("invalid Claude tools: %w", err)
	}
	var items []json.RawMessage
	if err := kitutil.Unmarshal(raw, &items); err != nil || items == nil {
		if err == nil {
			err = fmt.Errorf("expected an array")
		}
		return nil, fmt.Errorf("invalid Claude tools: %w", err)
	}
	tools := make([]any, 0, len(items))
	for _, item := range items {
		tools = append(tools, item)
	}
	return tools, nil
}

func applyClaudeToolChanges(blocks []dto.ClaudeMediaMessage, entries *[]claudeChatTool, byName map[string]int) error {
	for _, block := range blocks {
		switch block.Type {
		case "tool_addition":
			change, err := parseClaudeToolChange(block.Tool)
			if err != nil {
				return err
			}
			switch change.Type {
			case "tool_definition":
				name, _, err := claudeToolDefinitionInfo(change.Definition)
				if err != nil {
					return fmt.Errorf("tool_addition: %w", err)
				}
				if name == "" {
					return fmt.Errorf("tool_addition definition has no tool name")
				}
				appendClaudeChatTool(entries, byName, change.Definition, name, true)
			case "tool_reference":
				if err := activateClaudeChatTool(entries, byName, change.toolName()); err != nil {
					return fmt.Errorf("tool_addition: %w", err)
				}
			default:
				return fmt.Errorf("tool_addition has unsupported tool type %q", change.Type)
			}
		case "tool_removal":
			change, err := parseClaudeToolChange(block.Tool)
			if err != nil {
				return err
			}
			if change.Type != "tool_reference" {
				return fmt.Errorf("tool_removal has unsupported tool type %q", change.Type)
			}
			if index, exists := byName[change.toolName()]; exists {
				(*entries)[index].active = false
			}
		case "tool_reference":
			if err := activateClaudeChatTool(entries, byName, block.ToolName); err != nil {
				return err
			}
		}

		if block.Content == nil {
			continue
		}
		var nested []dto.ClaudeMediaMessage
		switch content := block.Content.(type) {
		case []dto.ClaudeMediaMessage:
			nested = content
		case []any:
			var err error
			nested, err = kitutil.Any2Type[[]dto.ClaudeMediaMessage](content)
			if err != nil {
				return fmt.Errorf("%s content: %w", block.Type, err)
			}
		case map[string]any:
			if _, isBlock := content["type"]; !isBlock {
				continue
			}
			item, err := kitutil.Any2Type[dto.ClaudeMediaMessage](content)
			if err != nil {
				return fmt.Errorf("%s content: %w", block.Type, err)
			}
			nested = []dto.ClaudeMediaMessage{item}
		default:
			continue
		}
		if err := applyClaudeToolChanges(nested, entries, byName); err != nil {
			return err
		}
	}
	return nil
}

func parseClaudeToolChange(raw json.RawMessage) (claudeToolChange, error) {
	var change claudeToolChange
	if len(raw) == 0 {
		return change, nil
	}
	if err := kitutil.Unmarshal(raw, &change); err != nil {
		return change, fmt.Errorf("invalid tool change: %w", err)
	}
	change.Type = strings.TrimSpace(change.Type)
	return change, nil
}

func (change claudeToolChange) toolName() string {
	if name := strings.TrimSpace(change.Name); name != "" {
		return name
	}
	return strings.TrimSpace(change.ToolName)
}

func claudeToolJSON(tool any) (json.RawMessage, error) {
	switch value := tool.(type) {
	case json.RawMessage:
		if len(value) == 0 {
			return nil, fmt.Errorf("tool definition is empty")
		}
		return append(json.RawMessage(nil), value...), nil
	case []byte:
		if len(value) == 0 {
			return nil, fmt.Errorf("tool definition is empty")
		}
		return append(json.RawMessage(nil), value...), nil
	default:
		encoded, err := kitutil.Marshal(value)
		if err != nil {
			return nil, err
		}
		return json.RawMessage(encoded), nil
	}
}

func claudeToolDefinitionInfo(raw json.RawMessage) (string, bool, error) {
	var tool struct {
		Name         string `json:"name"`
		DeferLoading bool   `json:"defer_loading"`
	}
	if err := kitutil.Unmarshal(raw, &tool); err != nil {
		return "", false, fmt.Errorf("invalid Claude tool definition: %w", err)
	}
	return strings.TrimSpace(tool.Name), tool.DeferLoading, nil
}

func appendClaudeChatTool(entries *[]claudeChatTool, byName map[string]int, definition json.RawMessage, name string, active bool) {
	name = strings.TrimSpace(name)
	if name != "" {
		if index, exists := byName[name]; exists {
			(*entries)[index].definition = append(json.RawMessage(nil), definition...)
			(*entries)[index].active = active
			return
		}
		byName[name] = len(*entries)
	}
	*entries = append(*entries, claudeChatTool{
		definition: append(json.RawMessage(nil), definition...),
		active:     active,
	})
}

func activateClaudeChatTool(entries *[]claudeChatTool, byName map[string]int, name string) error {
	name = strings.TrimSpace(name)
	index, exists := byName[name]
	if name == "" || !exists {
		return fmt.Errorf("tool reference %q has no definition in tools or earlier tool additions", name)
	}
	(*entries)[index].active = true
	return nil
}
