package bifrostbridge

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
)

const (
	aliasHashBytes = 4                    // 8 hex characters
	aliasSuffixLen = 1 + 2*aliasHashBytes // "_" + hex
)

var unsafeNameChars = regexp.MustCompile(`[^a-zA-Z0-9_-]`)

// aliasToolNames shortens tool names the upstream refuses. Client names of 65
// to 128 characters, such as MCP tool names, are valid on the Anthropic wire.
func (c *Conversion) aliasToolNames(m map[string]any) {
	if c.opt.MaxToolNameLen <= 0 {
		return
	}
	for _, t := range list(m[keyTools]) {
		if tool, ok := t.(map[string]any); ok && isClientTool(tool) {
			c.rename(tool)
		}
	}
	if choice, ok := m[keyToolChoice].(map[string]any); ok && choice[keyType] == toolChoiceTool {
		c.rename(choice)
	}
	forEachBlock(m, func(block map[string]any) {
		if block[keyType] == blockToolUse {
			c.rename(block)
		}
	})
}

// isClientTool excludes typed server tools, which dropNonFunctionTools removes.
func isClientTool(tool map[string]any) bool {
	return tool[keyType] == nil || tool[keyType] == toolTypeCustom
}

func (c *Conversion) rename(object map[string]any) {
	name, _ := object[keyName].(string)
	if len(name) <= c.opt.MaxToolNameLen && !unsafeNameChars.MatchString(name) {
		return
	}
	alias := aliasFor(name, c.opt.MaxToolNameLen)
	c.aliases[alias] = name
	object[keyName] = alias
}

// aliasFor keeps the name's prefix and appends a hash of the whole name, so
// names that share a prefix stay distinct within maxLen.
func aliasFor(name string, maxLen int) string {
	sum := sha256.Sum256([]byte(name))
	prefix := unsafeNameChars.ReplaceAllString(name, "_")
	if keep := max(maxLen-aliasSuffixLen, 0); len(prefix) > keep {
		prefix = prefix[:keep]
	}
	return prefix + "_" + hex.EncodeToString(sum[:aliasHashBytes])
}
