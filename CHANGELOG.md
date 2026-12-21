# Changelog

## [v0.1.18] - OpenAI and Vercel streaming errors

### Fixed

- Surface the provider's error code and message when OpenAI or Vercel AI Gateway wraps a streaming error in a nested response. Preserve the original OpenAI SDK error for callers that use `errors.As`.
- Return an error when an OpenAI Chat Completions stream ends with `finish_reason: "error"` and no error payload.

## [v0.1.17] - Anthropic stream parts and prompt caching on Vercel

### Fixed

- Ignore Language Model V4 `custom` parts with kind `anthropic.message_start` (emitted unconditionally on every Anthropic and Bedrock stream for initial lifecycle metadata) and `ping` keep-alive stream parts on the native Vercel adapter, while continuing to reject all other unsupported `custom` kinds (such as `anthropic.container_upload`, `anthropic.fallback`, and `openai.compaction`) with errors naming the kind.
- Apply `ModelConfig.PromptCaching.Anthropic` (`Tools`, `SystemInstruction`, `ConversationHistory`, and `Auto`) on the native Vercel adapter for Anthropic and Bedrock routes, placing `providerOptions.anthropic.cacheControl` breakpoints on the last non-deferred function tool, the selected system boundary, the last cacheable part of the penultimate non-system message (including tool-call and tool-result turns), and top-level provider options for auto caching.
- Extract Anthropic's 5-minute and 1-hour cache-creation token breakdown (`usage.raw.cache_creation.ephemeral_{5m,1h}_input_tokens`) into `Metadata.CacheCreation5mInputTokens` and `Metadata.CacheCreation1hInputTokens` on native Vercel responses when present, matching the direct Anthropic adapter.

## [v0.1.16] - Batch parallel Vercel tool responses

### Fixed

- Batch contiguous `FunctionResponse` parts (within one `genai.Content` or across consecutive tool-response turns) into a single `role: "tool"` message on the native Vercel adapter, fixing Vertex Gemini 400 rejections on parallel tool calls whilst preserving ordering for interleaved user text and media.

## [v0.1.15] - Reject unsupported output

### Fixed

- Return an error when Vercel returns a `tool-approval-request` or `custom` output part, instead of dropping it and reporting a successful generation. Streams may already have delivered partial text, but no longer finish successfully after the error.
- Return an error when the direct Anthropic adapter receives a content block it cannot convert, such as `container_upload` or a block type the SDK does not know, instead of skipping it. Salvaging an interrupted reply still skips unconvertible blocks.

## [v0.1.14] - Azure native tool discovery replay

### Fixed

- Preserve native tool search item IDs, discovered tool namespaces, and message phases when Vercel replays history through OpenAI or Azure.
- Preserve typed OpenAI reasoning, storage, and prompt caching when Azure-specific provider options are supplied.

### Security

- Update OpenTelemetry Go dependencies to v1.47.0 to address [CVE-2026-128085](https://github.com/advisories/GHSA-q7gw-24fr-5p69).

## [v0.1.13] - Structured JSON across providers

### Added

- Add `structuredoutput.ExtractJSON[T]` for consistent typed JSON extraction across providers, handling differences such as separate commentary and final-answer messages.

### Fixed

- Preserve OpenAI message phases on direct Responses and native Vercel routes, including metadata carried only by empty streaming text updates, so structured extraction selects the final JSON answer rather than preliminary commentary.
- Preserve assistant message boundaries, IDs and phases when replaying history to OpenAI Responses, directly and through Vercel.
- Preserve empty assistant text messages with OpenAI metadata through response conversion and history replay, including messages with empty, null or omitted content arrays, so empty finals cannot bypass validation or break the next turn.
- Reject identifiable empty messages with missing phase metadata within phased output, consistently with non-empty mixed-phase messages.
- Keep full response history and the existing text-selection fallback for responses without phase metadata.

## [v0.1.12] - Discovery catalogue changes

### Fixed

- Continue conversations when saved discovery results reference tools removed from the current authorised catalogue. Use ordinary loaded-tool replay without restoring unavailable definitions, while retaining saved results and call IDs.

## [v0.1.11] - Strict tool schema controls

### Added

- Caller-controlled `ToolSchemas.StrictModeHints` for limited provider budgets, with Anthropic nil/empty/ordered-subset semantics and final strict-selection diagnostics. OpenAI ignores hints and keeps all compatible tools strict.

### Fixed

- Enable strict-compatible optional non-nullable inputs on all OpenAI adapter routes using reversible omission encoding; native Vercel now restores omission markers in both streaming and non-streaming tool calls. Genuine nulls and explicit zero/false values remain unchanged.
- Apply Anthropic strict tool, optional-parameter and union-parameter limits across the complete request, using hint order or declaration order. Strict incompatibility and budget exhaustion now downgrade automatically with warnings, independently of schema-loss permission.

## [v0.1.10] - Native tool discovery

### Added

- Opt-in native tool discovery for direct OpenAI Responses, Anthropic Messages and Vercel routes, preserving application-owned search and dispatch.
- Preserve native discovery IDs, loaded tools and search feedback across streaming and conversation history replay, with ordinary tool loading when native history is unavailable.

### Fixed

- Preserve native OpenAI discovery and cached prefixes on empty searches, retaining complete search feedback under the original call ID on direct and Vercel routes.

## [v0.1.9] - Anthropic output failure diagnostics

### Fixed

- Classify existing Anthropic streaming output failures using the provider stop reason: invalid tool JSON, output-token exhaustion, context-window exhaustion, interrupted streams or an unknown reason. Invalid JSON alone no longer implies an output-token limit.
- Keep underlying errors available through Go error inspection. Ordinary error messages include safe diagnostic fields and the tool-input JSON syntax position, without unrestricted provider error text.

## [v0.1.8] - Native Vercel tool schemas and prompt cache boundaries

### Added

- Expose native Vercel tool-input decode failures as typed errors retaining exact arguments for private diagnostics, without including arguments in ordinary error messages.
- Select a shared system-prefix boundary by GenAI part index for OpenAI Responses and Chat Completions, Anthropic Messages and native Vercel. Omitted selectors preserve existing conversion and breakpoint placement.
- Pass native Vercel cache settings through provider options and supply exact system and history marker namespaces, including Azure. Reject conflicting typed OpenAI cache settings.

### Fixed

- Include an empty `properties` object in native Vercel function schemas with no declared properties, so zero-argument tools are accepted by the gateway.

## [v0.1.7] - Compatible models across adapters

### Added

- Accept unmapped model names through Anthropic Messages, OpenAI Responses, Chat Completions and native Vercel with provider-default reasoning and validated tool schemas, without assigning a known family or enabling strict decoding.
- Reject explicit reasoning levels and typed cache controls for unmapped models. Preserve known-family identity checks and reasoning mappings.
- Use `max_completion_tokens` consistently for Chat Completions models and omit OpenAI-specific storage and encrypted-reasoning request controls for unmapped OpenAI-protocol models.

## [v0.1.6] - README landing page

### Changed

- Introduce the module with a feature overview and adapter quick starts, followed by the reference guide. Retain Chat Completions settings and limits and the existing migration anchor.

## [v0.1.5] - Chat Completions

### Added

- Select OpenAI Responses or Chat Completions through `openai.Config.API`. Omitted values retain Responses.
- Chat Completions support for direct OpenAI and Vercel, including streamed replies, function-call round trips, tool selection, structured output, supported media and token usage.
- Preflight validation for unsupported Chat Completions settings, invalid tool histories and known direct OpenAI model restrictions on reasoning with tool calls.
- An opt-in, bounded live test matrix for direct OpenAI and Vercel, with Responses regression checks.

## [v0.1.4] - Request timeouts

### Added

- Optional request timeouts through `LLMRequest.Config.HTTPOptions.Timeout` for the Anthropic, OpenAI and Vercel adapters. The timeout covers retries and stream consumption, and remains unset by default.
- Request timeouts preserve `context.DeadlineExceeded`; caller cancellation preserves `context.Canceled`. The timer stops before the final response is handed to downstream tool execution.

## [v0.1.3] - Provider compatibility

### Fixed

- Prepare complete type alternatives for Gemini through Vercel so nullable arrays and objects do not produce rejected `anyOf` sibling fields. Preserve accepted values and native Vertex's existing schema representation.

- Support optional function-call output IDs in newer OpenAI SDKs, including the compatibility fix from #6.

- Preserve incomplete streamed Anthropic tool input and cumulative token usage with the updated SDK. Read streamed OpenAI tool names from their output items.

### Changed

- Upgrade ADK to v2.4.0, Anthropic to v1.73.0, OpenAI to v3.61.0 and Google GenAI to v1.71.0.
- Upgrade JSON Schema support to v0.4.3 and OAuth2 to v0.37.0.

## [v0.1.2] - Enterprise Web Search

### Added

- Native Vercel support for Google Enterprise Web Search
- Source links and Google grounding metadata in streamed and non-streamed responses

## [v0.1.1] - Tool schema compatibility

### Added

- Shared tool-schema compatibility checks for OpenAI, Anthropic and Vercel adapters, plus `toolschema.WrapGemini` for native Gemini clients.
- Support for acyclic named local references (`#/$defs/name` and `#/definitions/name`) within each tool schema.
- A live compatibility matrix covering schema acceptance, argument preservation and streaming across provider routes.

### Changed

- Unsupported tool-schema constraints now fail by default. Callers can explicitly set `ToolSchemas.AllowUnsupported` to permit documented weaker enforcement with structured warnings. Malformed schemas and unsupported reference forms still fail.
- External, recursive, root and dynamic references, anchors and nested reference scopes are outside the supported reference contract. Claude also rejects references inside `allOf`.
- Provider complexity limits still apply. Callers must validate returned arguments before executing tools.

### Fixed

- Preserve numeric JSON values and nullable enums during schema conversion, with explicit handling of provider-specific alternatives.
- For OpenAI through Vercel Responses, explicit fallback represents omitted optional non-nullable inputs with null markers and removes those markers from returned arguments. Required values, real nulls and zero remain intact; omitted nullable inputs can still return as explicit null.

## [v0.1.0] - Initial combined ADK model adapters

### Added

- Anthropic Messages, OpenAI Responses, and native Vercel AI Gateway adapters in one module
- Shared model-family detection, reasoning mappings, prompt caching configuration, and response metadata
- Canonical model names separate from request routing aliases
- Explicit Vercel gateway routing and retention controls, with validation of conflicting raw options
- Streaming, tool calling, structured output, and preserved opaque reasoning state from the original adapters
- Migration guidance in the README
- Automatic release tag previews, tagging, and GitHub releases for merged pull requests

- Default native Vercel HTTP client retries transient failures twice with cancellable backoff; supplied clients remain unchanged

- Gemini gateway thinking levels use the lowercase encoding required by Vercel

### Changed

- OpenAI minimal reasoning maps to `none` in both Responses and gateway options
- OpenAI response storage is always disabled
- Gateway retention is allowed by default; zero retention must be explicitly requested
- Thinking budgets are rejected in favour of shared reasoning levels
