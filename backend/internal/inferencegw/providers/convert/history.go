package convert

import (
	"encoding/json"
	"strings"

	"github.com/openai/openai-go/v3/responses"
)

// PendingCalls tracks outstanding functions during a single stateless
// translation. Each result must follow its call. Parallel calls may finish
// in any order.
type PendingCalls map[string]bool

func (p PendingCalls) Add(id, name, arguments string) error {
	if id == "" || name == "" || p[id] {
		return &TranslationError{Message: "invalid or duplicate tool call"}
	}
	// Validate the original object without converting large integers to float64.
	args := strings.TrimLeft(arguments, " \t\r\n")
	if !strings.HasPrefix(args, "{") || !json.Valid([]byte(args)) {
		return &TranslationError{Message: "tool arguments must be a JSON object"}
	}
	p[id] = true
	return nil
}

func (p PendingCalls) Resolve(id string) error {
	if !p[id] {
		return &TranslationError{Message: "unmatched tool result"}
	}
	delete(p, id)
	return nil
}

func (p PendingCalls) Complete() error {
	if len(p) != 0 {
		return &TranslationError{Message: "tool call without a result"}
	}
	return nil
}

func validateResponseItems(items []responses.ResponseInputItemUnionParam) error {
	pending := PendingCalls{}
	for i := range items {
		item := &items[i]
		var err error
		switch {
		case item.OfFunctionCall != nil:
			f := item.OfFunctionCall
			err = pending.Add(f.CallID, f.Name, f.Arguments)
		case item.OfFunctionCallOutput != nil:
			f := item.OfFunctionCallOutput
			if !f.Output.OfString.Valid() && len(f.Output.OfResponseFunctionCallOutputItemArray) == 0 {
				return &TranslationError{Message: "missing tool result content"}
			}
			err = pending.Resolve(f.CallID.Value)
		case item.OfMessage != nil:
			err = validateParts(string(item.OfMessage.Role), item.OfMessage.Content.OfInputItemContentList)
		case item.OfInputMessage != nil:
			err = validateParts(item.OfInputMessage.Role, item.OfInputMessage.Content)
		case item.OfItemReference != nil:
			return &TranslationError{TargetSpecific: true, Message: "item references require native Responses"}
		}
		if err != nil {
			return err
		}
	}
	return pending.Complete()
}

func validateParts(role string, parts responses.ResponseInputMessageContentListParam) error {
	for _, part := range parts {
		if part.OfInputText != nil {
			continue
		}
		img := part.OfInputImage
		if img == nil || role != "user" || !img.ImageURL.Valid() || img.ImageURL.Value == "" {
			return &TranslationError{TargetSpecific: true, Message: "cannot translate this attachment, supply a user image URL or base64 image"}
		}
		if strings.HasPrefix(img.ImageURL.Value, "data:") {
			if _, _, ok := parseDataURI(img.ImageURL.Value); !ok {
				return &TranslationError{Message: "expected a base64 image data URI"}
			}
		}
	}
	return nil
}
