package bedrock

import (
	"slices"
	"strings"

	bedrockSDKtypes "github.com/aws/aws-sdk-go-v2/service/bedrock/types"

	"github.com/runkora/kora/backend/internal/inferencegw"
)

// knownRegionPrefixes are the cross-region inference profile prefixes that
// Bedrock prepends to a base model ID. Sourced from the real
// ListInferenceProfiles API — the set varies by region and expands over time.
var knownRegionPrefixes = []string{
	"apac.", "au.", "global.",
	"us.", "eu.", "ap.", "jp.", // US/EU/APAC/JP cross-region prefixes
}

// knownNamespacePrefixes are the provider namespace segments embedded in
// Bedrock model IDs (e.g. "anthropic.claude-..." -> strip "anthropic.").
var knownNamespacePrefixes = []string{
	"anthropic.", "amazon.", "meta.", "mistral.", "cohere.",
	"ai21.", "deepseek.", "writer.", "google.", "nvidia.",
	"qwen.", "openai.", "moonshotai.", "moonshot.", "minimax.",
	"xai.", "zai.", "twelvelabs.", "stability.",
}

// titleCaseSlug converts a hyphen/underscore-separated slug to Title Case.
// e.g. "nova-pro-v1" -> "Nova Pro V1".
// Used only as a fallback when the API provides no model name.
func titleCaseSlug(s string) string {
	words := strings.FieldsFunc(s, func(r rune) bool { return r == '-' || r == '_' })
	for i, w := range words {
		if len(w) > 0 {
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// fallbackDisplayName derives a human-readable name from a Bedrock model ID
// when the API did not return a ModelName. Strips any region prefix and known
// provider namespace, then title-cases the result and strips trailing ":N"
// version suffixes. For unknown namespaces, strips at the last "." to avoid
// leaking the vendor prefix into the display name. For namespaces in
// vendorDisplayPrefixes, the canonical vendor word is prepended so the result
// is consistent with API-provided names (e.g. "deepseek.v3.1" → "DeepSeek V3.1").
func fallbackDisplayName(modelID string) string {
	base := stripRegionPrefix(modelID)
	slug := base
	// Strip known provider namespace prefix (e.g. "xai.", "anthropic.", "amazon.").
	stripped := false
	for _, ns := range knownNamespacePrefixes {
		if strings.HasPrefix(slug, ns) {
			slug = slug[len(ns):]
			stripped = true
			break
		}
	}
	// For unknown namespaces, fall back to stripping at the last "." so the
	// vendor prefix doesn't leak into the title-cased display name.
	if !stripped {
		if i := strings.LastIndex(slug, "."); i >= 0 {
			slug = slug[i+1:]
		}
	}
	// Strip trailing ":N" version suffix.
	if i := strings.LastIndex(slug, ":"); i >= 0 {
		slug = slug[:i]
	}
	name := titleCaseSlug(slug)
	// Prepend vendor display prefix for namespaces that require it, so that
	// models with no API name are consistent with those that have one
	// (e.g. "deepseek.v3.1" with no ModelName → "DeepSeek V3.1").
	for ns, vendor := range vendorDisplayPrefixes {
		if strings.HasPrefix(base, ns) && !strings.HasPrefix(name, vendor) {
			name = vendor + name
			break
		}
	}
	// For the openai.* namespace, apply acronym uppercasing so the fallback
	// matches the canonical AWS-provided form (e.g. "GPT OSS 120B").
	if strings.HasPrefix(base, "openai.") {
		name = applyAcronyms(name)
	}
	return name
}

// stripRegionPrefix removes any known cross-region prefix from a model ID,
// returning the base FM ID.
// e.g. "apac.anthropic.claude-3-haiku-20240307-v1:0" -> "anthropic.claude-3-haiku-20240307-v1:0"
func stripRegionPrefix(id string) string {
	for _, pfx := range knownRegionPrefixes {
		if strings.HasPrefix(id, pfx) {
			return id[len(pfx):]
		}
	}
	return id
}

// modelFamily extracts the vendor family from a canonical Bedrock model ID by
// stripping any cross-region prefix and then matching the provider namespace.
// e.g. "us.anthropic.claude-sonnet-4-6-..." → "anthropic"
//
//	"amazon.nova-pro-v1:0"            → "amazon"
//	"meta.llama3-8b-instruct-v1:0"   → "meta"
func modelFamily(canonicalID string) string {
	base := stripRegionPrefix(canonicalID)
	for _, ns := range knownNamespacePrefixes {
		if strings.HasPrefix(base, ns) {
			return strings.TrimSuffix(ns, ".")
		}
	}
	return inferencegw.InferFamily(base)
}

// aliases generates clean, stable alias IDs for a canonical Bedrock model ID.
// The returned slice never contains the canonical ID itself.
//
// Logic:
//  1. Strip any region prefix ("apac.", "au.", "global.", "us.", ...) -> base ID
//     e.g. "apac.anthropic.claude-3-haiku-20240307-v1:0" -> "anthropic.claude-3-haiku-20240307-v1:0"
//  2. Strip the provider namespace ("anthropic.", "amazon.", etc.) -> short slug
//     e.g. "anthropic.claude-3-haiku-20240307-v1:0" -> "claude-3-haiku-20240307-v1:0"
//  3. Strip trailing version suffix ":N"
//     e.g. "claude-3-haiku-20240307-v1:0" -> "claude-3-haiku-20240307-v1"
func aliases(canonicalID string) []string {
	var results []string
	seen := map[string]bool{canonicalID: true}

	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			results = append(results, s)
			seen[s] = true
		}
	}

	// Step 1: strip region prefix.
	baseID := stripRegionPrefix(canonicalID)
	add(baseID)

	// Step 2: strip provider namespace.
	shortID := baseID
	for _, ns := range knownNamespacePrefixes {
		if strings.HasPrefix(baseID, ns) {
			shortID = baseID[len(ns):]
			break
		}
	}
	add(shortID)

	// Step 3: strip trailing ":0" version suffix only.
	// We only strip ":0" (the initial revision) because higher version numbers
	// (":1", ":2", ...) identify distinct, non-backward-compatible model revisions --
	// e.g. amazon.nova-reel-v1:0 and amazon.nova-reel-v1:1 are separate FM
	// versions that would otherwise both collapse to the same alias "nova-reel-v1".
	if i := strings.LastIndex(shortID, ":"); i >= 0 && shortID[i+1:] == "0" {
		add(shortID[:i])
	}

	return results
}

// mapBedrockModality converts a Bedrock SDK ModelModality enum value to our
// internal Modality type.
//
// NOTE: The Bedrock SDK enum only defines TEXT, IMAGE, EMBEDDING. VIDEO is
// returned by the API (e.g. amazon.nova-reel) but has not been added to the
// typed enum yet, so we match it by raw string value.
func mapBedrockModality(m bedrockSDKtypes.ModelModality) (inferencegw.Modality, bool) {
	switch m {
	case bedrockSDKtypes.ModelModalityText:
		return inferencegw.ModalityText, true
	case bedrockSDKtypes.ModelModalityImage:
		return inferencegw.ModalityImage, true
	case bedrockSDKtypes.ModelModalityEmbedding:
		return inferencegw.ModalityEmbedding, true
	case "VIDEO":
		// Not yet in the typed enum — matched by raw string value.
		return inferencegw.ModalityVideo, true
	default:
		return "", false
	}
}

// convertModalities maps a slice of Bedrock SDK modalities to our internal type,
// ignoring any unknown values the SDK may add in future.
func convertModalities(src []bedrockSDKtypes.ModelModality) []inferencegw.Modality {
	if len(src) == 0 {
		return nil
	}
	out := make([]inferencegw.Modality, 0, len(src))
	for _, m := range src {
		if mapped, ok := mapBedrockModality(m); ok {
			out = append(out, mapped)
		}
	}
	return out
}

// inferModalities derives input/output modalities from a model ID string when
// the API did not return modality data (e.g. for inference profiles whose base
// FM was not present in ListFoundationModels). This is a best-effort fallback
// based on well-known ID patterns.
func inferModalities(id string) (input, output []inferencegw.Modality) {
	lower := strings.ToLower(id)
	switch {
	case strings.Contains(lower, "embed"):
		return []inferencegw.Modality{inferencegw.ModalityText},
			[]inferencegw.Modality{inferencegw.ModalityEmbedding}
	case strings.Contains(lower, "nova-reel"):
		// Nova Reel is a video generation model: text+image in, video out.
		return []inferencegw.Modality{inferencegw.ModalityText, inferencegw.ModalityImage},
			[]inferencegw.Modality{inferencegw.ModalityVideo}
	case strings.Contains(lower, "titan-image") ||
		strings.Contains(lower, "nova-canvas") ||
		strings.Contains(lower, "stable-image") ||
		strings.Contains(lower, "stable-diffusion"):
		return []inferencegw.Modality{inferencegw.ModalityText, inferencegw.ModalityImage},
			[]inferencegw.Modality{inferencegw.ModalityImage}
	case strings.Contains(lower, "rerank"):
		// Rerankers accept text pairs and score them; no text generation output.
		return []inferencegw.Modality{inferencegw.ModalityText},
			[]inferencegw.Modality{inferencegw.ModalityText}
	default:
		return []inferencegw.Modality{inferencegw.ModalityText},
			[]inferencegw.Modality{inferencegw.ModalityText}
	}
}

// computeDialects returns the gateway wire protocols supported for a model.
// Rules:
//   - No text in output -> no chat dialect (embedding, image-gen, reranker).
//   - Text output + Anthropic model ID -> ["openai", "anthropic"].
//   - Text output + Mantle /openai/v1 model (GPT, Grok) -> ["responses"]; that
//     path serves the Responses API only.
//   - Text output + any other non-Anthropic model ID -> ["openai"].
func computeDialects(canonicalID string, outputMods []inferencegw.Modality) []inferencegw.APIDialect {
	hasTextOutput := slices.Contains(outputMods, inferencegw.ModalityText)
	if !hasTextOutput {
		return nil
	}
	if isAnthropicModel(canonicalID) {
		return []inferencegw.APIDialect{inferencegw.DialectOpenAI, inferencegw.DialectAnthropic}
	}
	if isMantleOpenAIV1Model(canonicalID) {
		return []inferencegw.APIDialect{inferencegw.DialectResponses}
	}
	return []inferencegw.APIDialect{inferencegw.DialectOpenAI}
}

// computeCapabilities derives the endpoint families a model supports from its
// output modalities and model ID. The rules mirror the three-layer taxonomy
// described in docs/adr/2026-03-31-tenant-registration-and-oidc-provider-binding.md:
//
//   - text output + non-reranker  → CapabilityChat
//   - embedding output            → CapabilityEmbedding
//   - image output                → CapabilityImageGeneration
//   - video output                → CapabilityVideoGeneration
//   - "rerank" in model ID        → CapabilityRerank (overrides text-output chat)
func computeCapabilities(canonicalID string, outputMods []inferencegw.Modality) []inferencegw.ModelCapability {
	lower := strings.ToLower(canonicalID)
	if strings.Contains(lower, "rerank") {
		return []inferencegw.ModelCapability{inferencegw.CapabilityRerank}
	}
	var caps []inferencegw.ModelCapability
	for _, m := range outputMods {
		switch m {
		case inferencegw.ModalityText:
			caps = append(caps, inferencegw.CapabilityChat)
		case inferencegw.ModalityEmbedding:
			caps = append(caps, inferencegw.CapabilityEmbedding)
		case inferencegw.ModalityImage:
			caps = append(caps, inferencegw.CapabilityImageGeneration)
		case inferencegw.ModalityVideo:
			caps = append(caps, inferencegw.CapabilityVideoGeneration)
		}
	}
	return caps
}

// regionDisplayPrefixes maps each known cross-region model ID prefix to the
// corresponding word AWS prepends to the ModelName. Ordered longest-first so
// "apac." is checked before "ap." — both are prefixes of "apac.*" IDs and a
// map iteration would non-deterministically match the wrong one.
var regionDisplayPrefixes = []struct{ idPfx, namePfx string }{
	{"apac.", "APAC "},
	{"global.", "Global "},
	{"us.", "US "},
	{"eu.", "EU "},
	{"ap.", "AP "},
	{"jp.", "JP "},
	{"au.", "AU "},
}

// stripRegionDisplayPrefix removes a leading AWS region word from an
// API-returned ModelName when the canonical model ID confirms the model is a
// cross-region profile. Without the ID check, short prefixes like "AU " or
// "Global " could false-positive on legitimate model names.
func stripRegionDisplayPrefix(canonicalID, name string) string {
	for _, e := range regionDisplayPrefixes {
		if strings.HasPrefix(canonicalID, e.idPfx) && strings.HasPrefix(name, e.namePfx) {
			return name[len(e.namePfx):]
		}
	}
	return name
}

// vendorDisplayPrefixes maps the model ID namespace to the canonical vendor
// display prefix that should appear in a model's name. Used to detect when
// AWS omits the vendor prefix from the ModelName (e.g. "V3.1" instead of
// "DeepSeek V3.1") and re-add it.
var vendorDisplayPrefixes = map[string]string{
	"deepseek.": "DeepSeek ",
}

// bedrockAcronyms are slug tokens that must be fully uppercased rather than
// merely title-cased. Scoped to the openai.* namespace where AWS returns raw
// lowercase slugs (e.g. "gpt-oss-120b") or the fallback derives a name from
// the model ID.
var bedrockAcronyms = map[string]bool{
	"gpt": true,
	"oss": true,
}

// applyAcronyms uppercases any space-separated word that appears in
// bedrockAcronyms. Called after titleCaseSlug so "Gpt" → "GPT".
func applyAcronyms(s string) string {
	words := strings.Fields(s)
	for i, w := range words {
		if bedrockAcronyms[strings.ToLower(w)] {
			words[i] = strings.ToUpper(w)
		}
	}
	return strings.Join(words, " ")
}

// normaliseAPIName cleans up the raw ModelName returned by the AWS API:
//  1. Strips a leading region word ("US ", "Global ", etc.) that AWS injects
//     when a model is accessible via cross-region profiles.
//  2. Re-adds a vendor prefix (e.g. "DeepSeek ") when AWS omits it and the
//     model ID namespace implies one.
//  3. Replaces a vendor-name separator hyphen ("DeepSeek-V3") with a space
//     ("DeepSeek V3") when the vendor prefix is immediately followed by "-".
//  4. Uppercases known acronyms in the openai.* namespace where AWS sometimes
//     returns raw lowercase slugs ("gpt-oss-120b" → "GPT OSS 120b").
func normaliseAPIName(canonicalID, name string) string {
	name = stripRegionDisplayPrefix(canonicalID, name)
	base := stripRegionPrefix(canonicalID)
	for ns, vendor := range vendorDisplayPrefixes {
		if !strings.HasPrefix(base, ns) {
			continue
		}
		vendorWord := strings.TrimSuffix(vendor, " ") // e.g. "DeepSeek"
		switch {
		case strings.HasPrefix(name, vendor):
			// Correct prefix with space — nothing to do.
		case strings.HasPrefix(name, vendorWord+"-"):
			// "DeepSeek-V3" → "DeepSeek V3": vendor present but hyphen-separated.
			name = vendor + name[len(vendorWord)+1:]
		default:
			// Vendor prefix missing entirely — prepend it.
			name = vendor + name
		}
		break
	}
	// AWS sometimes returns a raw lowercase slug as ModelName with no spaces
	// (e.g. "gpt-oss-120b", "qwen3-coder-30b-a3b-instruct"). Title-case it so
	// the display name is readable. Names that AWS already provides with spaces
	// ("GPT OSS Safeguard 120B", "DeepSeek V3.2") are unaffected.
	if !strings.Contains(name, " ") {
		name = titleCaseSlug(name)
	}
	// For openai.* models, additionally upcase known acronyms (GPT, OSS).
	if strings.HasPrefix(base, "openai.") {
		name = applyAcronyms(name)
	}
	return name
}

// buildProviderModel constructs a ProviderModel for the given canonical Bedrock
// model ID. name is the human-readable name returned by the API; if empty,
// a fallback is derived from the model ID. inputMods/outputMods come from the
// API response; if nil, they are inferred from the model ID.
func buildProviderModel(canonicalID, name string, inputMods, outputMods []inferencegw.Modality, provider inferencegw.ProviderName) inferencegw.ProviderModel {
	if name == "" {
		name = fallbackDisplayName(canonicalID)
	} else {
		name = normaliseAPIName(canonicalID, name)
	}
	// Fall back to pattern inference when modality data is absent OR empty.
	// An empty (non-nil) slice can result when the API returns modality values
	// that are not yet in the SDK typed enum (e.g. "VIDEO" for nova-reel was
	// dropped by convertModalities, producing []Modality{} instead of nil).
	if len(inputMods) == 0 || len(outputMods) == 0 {
		inputMods, outputMods = inferModalities(canonicalID)
	}
	return inferencegw.ProviderModel{
		Provider:         provider,
		ModelID:          canonicalID,
		Family:           modelFamily(canonicalID),
		DisplayName:      name,
		Aliases:          aliases(canonicalID),
		InputModalities:  inputMods,
		OutputModalities: outputMods,
		Dialects:         computeDialects(canonicalID, outputMods),
		Capabilities:     computeCapabilities(canonicalID, outputMods),
	}
}
