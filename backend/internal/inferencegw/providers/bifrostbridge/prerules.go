package bifrostbridge

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func forEachBlock(m map[string]any, fn func(block map[string]any)) {
	for _, msg := range list(m[keyMessages]) {
		mo, ok := msg.(map[string]any)
		if !ok {
			continue
		}
		for _, b := range list(mo[keyContent]) {
			if bo, ok := b.(map[string]any); ok {
				fn(bo)
			}
		}
	}
}

// rewriteToolResults swaps unsupported images for a text notice and marks error
// results. bifrost keeps only a status flag for an error result, so the model
// would never see it.
func (c *Conversion) rewriteToolResults(m map[string]any) {
	forEachBlock(m, func(block map[string]any) {
		if block[keyType] != blockToolResult {
			return
		}
		if !c.opt.ToolResultImages {
			replaceImages(block)
		}
		if block[keyIsError] == true {
			prefixError(block)
		}
	})
}

func replaceImages(result map[string]any) {
	parts := list(result[keyContent])
	for i, p := range parts {
		if po, ok := p.(map[string]any); ok && po[keyType] == blockImage {
			parts[i] = map[string]any{keyType: blockText, keyText: imageNotice}
		}
	}
}

func prefixError(result map[string]any) {
	switch content := result[keyContent].(type) {
	case string:
		result[keyContent] = errorPrefix + " " + content
	case []any:
		prefixErrorParts(result, content)
	case nil:
		result[keyContent] = errorPrefix
	}
}

func prefixErrorParts(result map[string]any, parts []any) {
	if len(parts) > 0 {
		if first, ok := parts[0].(map[string]any); ok && first[keyType] == blockText {
			text, _ := first[keyText].(string)
			first[keyText] = errorPrefix + " " + text
			return
		}
	}
	notice := map[string]any{keyType: blockText, keyText: errorPrefix}
	result[keyContent] = append([]any{notice}, parts...)
}

// collectThoughts keeps each assistant message's thinking text: bifrost drops
// thinking blocks from history, so replay needs the original request.
func (c *Conversion) collectThoughts(m map[string]any) {
	if !c.opt.ReplayThinking {
		return
	}
	for _, msg := range list(m[keyMessages]) {
		mo, ok := msg.(map[string]any)
		if !ok || mo[keyRole] != roleAssistant {
			continue
		}
		c.thoughts = append(c.thoughts, thinkingTexts(mo))
	}
}

func thinkingTexts(message map[string]any) []string {
	var texts []string
	for _, b := range list(message[keyContent]) {
		bo, ok := b.(map[string]any)
		if !ok || bo[keyType] != blockThinking {
			continue
		}
		if text, _ := bo[keyThinking].(string); text != "" {
			texts = append(texts, text)
		}
	}
	return texts
}
