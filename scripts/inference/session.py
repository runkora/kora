#!/usr/bin/env python3
"""Create a short-lived local test agent, run two synthetic turns and clean up."""

import argparse
import json
import ssl
import sys
import time
import uuid

from probe import open_local


def api(endpoint, data=None, *, delete=False):
    method = "DELETE" if delete else None
    with open_local("/api/v1/" + endpoint, data, tls, method=method) as response:
        return json.loads(response.read() or b"null")


def cleanup(endpoint):
    # Preserve an earlier failure while attempting both deletions.
    failed = sys.exc_info()[0] is not None
    try:
        api(endpoint, delete=True)
    except Exception as exc:
        print(f"cleanup failed for {endpoint} ({type(exc).__name__})", file=sys.stderr)
        if not failed:
            raise


def wait_for_marker(run, marker, cursor=0):
    deadline = time.monotonic() + 120
    while time.monotonic() < deadline:
        page = api(f"runs/{run}/events?after_seq={cursor}&limit=200")
        for event in page["events"] or []:
            cursor = event["sequence_no"]
            kind = event["event_type"]
            if kind in ("run_error", "turn_stopped"):
                raise RuntimeError(f"session returned {kind}")
            if kind == "message_complete":
                payload = event["payload"]
                if payload.get("interrupted"):
                    raise RuntimeError("interrupted turn")
                if marker not in (
                    line.strip() for line in payload.get("text", "").splitlines()
                ):
                    raise RuntimeError("marker missing")
                return cursor
        if not page["has_more"]:
            time.sleep(2)
    raise TimeoutError("no marker from the session")


def check(options):
    slug = "ig-check-" + uuid.uuid4().hex[:12]
    agent = api(
        "agent-types",
        {
            "slug": slug,
            "name": slug,
            "framework": options.framework,
            "identity_mode": options.mode,
            "model_id": options.model,
            "grant_scopes": [],
            "idle_timeout_secs": 150,
            "system_prompt": "Respond with only the requested text. Do not invoke tools.",
        },
    )
    agent_id = agent["id"]
    print("created synthetic agent", agent_id, flush=True)
    try:
        # A newly granted identity requires both bundle publication and polling.
        time.sleep(options.propagation_seconds)
        run = api(
            "runs",
            {
                "agent_type_id": agent_id,
                "initial_message": "Reply with exactly GATEWAY_OK. Do not use tools.",
            },
        )
        run_id = run["id"]
        print("started run", run_id, flush=True)
        try:
            cursor = wait_for_marker(run_id, "GATEWAY_OK")
            print("first marker received", flush=True)
            api(
                "runs/" + run_id + "/messages",
                {"content": "Reply with exactly FOLLOWUP_OK. No tools."},
            )
            wait_for_marker(run_id, "FOLLOWUP_OK", cursor)
            print("follow-up marker received", flush=True)
        finally:
            cleanup("runs/" + run_id)
    finally:
        cleanup("agent-types/" + agent_id)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--ca", required=True)
    parser.add_argument(
        "--framework", choices=["claude-code", "codex", "opencode"], required=True
    )
    parser.add_argument("--mode", choices=["autonomous", "delegated"], required=True)
    parser.add_argument("--propagation-seconds", type=int, default=80)
    parser.add_argument("model")
    args = parser.parse_args()
    tls = ssl.create_default_context(cafile=args.ca)
    check(args)
