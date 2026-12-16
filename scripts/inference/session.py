#!/usr/bin/env python3
"""Create a short-lived local test agent, run one synthetic turn and clean up."""

import argparse
import json
import ssl
import time
import urllib.request
import uuid
from pathlib import Path


def api(endpoint, data=None, *, delete=False):
    token = json.loads(Path("/tmp/kora_credentials.json").read_text())["access_token"]
    req = urllib.request.Request(
        "https://api.local.runkora.io/api/v1/" + endpoint,
        json.dumps(data).encode() if data else None,
        {
            "Authorization": "Bearer " + token,
            "Accept": "application/json",
            "Content-Type": "application/json",
        },
        method="DELETE" if delete else ("POST" if data else "GET"),
    )
    with urllib.request.urlopen(req, context=tls, timeout=35) as response:
        return json.loads(response.read() or b"null")


def wait_for_marker(run):
    deadline = time.monotonic() + 120
    cursor = 0
    while time.monotonic() < deadline:
        page = api(f"runs/{run}/events?after_seq={cursor}&limit=200")
        for event in page["events"] or []:
            cursor = event["sequence_no"]
            kind = event["event_type"]
            if kind == "message_complete" and "GATEWAY_OK" in event["payload"].get(
                "text", ""
            ):
                return
            if kind == "run_error":
                raise RuntimeError("session returned a run error")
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
                "initial_message": "Join GATEWAY and OK with one underscore. Return only that result. Do not use tools.",
            },
        )
        run_id = run["id"]
        print("started run", run_id, flush=True)
        try:
            wait_for_marker(run_id)
            print("session returned marker", flush=True)
        finally:
            api("runs/" + run_id, delete=True)
    finally:
        api("agent-types/" + agent_id, delete=True)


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
