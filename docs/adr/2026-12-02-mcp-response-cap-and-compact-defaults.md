# kora MCP Response Cap and Compact Defaults

**Status:** Accepted  
**Date:** 2026-12-02  
**Deciders:** Justin Wilkin  
**Technical Story:** [FAC-165](https://plane.clearroute.io/kora/browse/FAC-165/). Every kora MCP tool must return a bounded response by default.

---

## Context

The kora MCP server (`backend/internal/koramcp`, `cmd/kora-mcp`) returns the backend's JSON as text through `jsonResult`. Measured on 2026-12-02, `agents_list` returns about 223 KB for 23 agent types (77% is `system_prompt`), `runs_events` about 191 KB for a 200-event page (80% is tool results) and `runs_list` about 90 KB at the default limit. An agent without a sandbox cannot read a tool result that overflows its limit, so a default call can leave the caller unable to continue.

### Goals

*   Every tool response is bounded by default, at most 25,000 bytes.
*   Large content stays reachable through an explicit opt-in or a follow-up call.
*   A test fails when a default response grows past its budget.

### Non-Goals

*   Changing the REST APIs of `kora-agents`. Shaping happens in the MCP server only.
*   The Plane MCP.

---

## Decision Drivers

*   The MCP server is stateless and shapes JSON after the backend returns it.
*   The MCP is unversioned, so old content must stay reachable.
*   No platform tool-result limit was found in the kora repository, so 25,000 bytes is the figure from the work-item.

---

## Options Considered

### Option 1: Cap only

Cut every response at a limit. Simple, but a cut body is not valid JSON and the useful part of a list can be lost.

### Option 2: Compact defaults only

Each tool shapes its own default. A tool that is not shaped, or a backend that grows, still overflows.

### Option 3: Compact defaults with a cap as backstop

Tools that return large content shape a compact default and take an `include` parameter for the rest. A cap in `jsonResult` stops anything else.

---

## Decision

Option 3.

1.  **Response cap.** `jsonResult` cuts a body over 25,000 bytes on a UTF-8 rune boundary so that the cut text and the marker together stay within 25,000 bytes. The marker follows the cut text, outside any JSON, and states the original size and to narrow with `limit`, `cursor` or filters. A cut body is truncated text, not parseable JSON.
2.  **Compact-default contract.** A tool that returns large content (`agents.list`, `runs.list`, `runs.events`) must stay under the cap by its own logic, so valid JSON is the normal case. The cap never fires on a default call.
3.  **`include` opt-in.** A shaped tool omits heavy fields by default and takes `include`, a comma list of field names (or `all`), to return them.
4.  **`truncateString(s, max)`** cuts a string on a rune boundary and appends a marker with the original size. Tools use it for single large fields.
5.  **Size-budget test.** `sizebudget_test.go` drives each tool's default call against a fake backend with production-sized fixtures and fails if a response exceeds its per-tool budget or reaches the cap. A tool that is not yet shaped is listed as pending against its work-item and is held only to the cap; the entry is removed when the tool is shaped.

---

## Consequences

### Positive

*   A default call cannot overflow the caller's tool-result limit.
*   Regressions fail in the normal `go test` run.

### Negative

*   Default shapes change for existing callers. Old content stays reachable through `include`.
*   A response the cap cuts is not valid JSON.

### Security and Identity

No change. The server still forwards the caller's token and holds no authority. It touches none of the three questions; the shaping drops fields only after the downstream service has authorised the call.
