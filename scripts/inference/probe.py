#!/usr/bin/env python3
"""Opt-in, billable local ingress probes. Only synthetic prompts are sent."""

import argparse
import concurrent.futures
import http.client
import json
import ssl
import time
import urllib.error
import urllib.request
from pathlib import Path

paths = ["messages", "chat/completions", "responses"]


def open_local(path, body, tls, *, method=None):
    # A fixed local origin keeps the platform bearer token on the test cluster.
    token = json.loads(Path("/tmp/kora_credentials.json").read_text())["access_token"]
    req = urllib.request.Request(
        "https://api.local.runkora.io" + path,
        json.dumps(body).encode() if body is not None else None,
        {
            "Authorization": "Bearer " + token,
            "Accept": (
                "text/event-stream"
                if body and body.get("stream")
                else "application/json"
            ),
            "Content-Type": "application/json",
        },
        method=method,
    )
    return urllib.request.urlopen(req, context=tls, timeout=45)


def reply(path, body, *, tools=False):
    with open_local("/v1/" + path, body, tls) as response:
        data = response.read((4 << 20) + 1)
    assert len(data) <= 4 << 20, "response_too_large"
    if body.get("stream"):
        r = streamed(path, data.decode())
    else:
        r = json.loads(data)
    if not body.get("stream") or path != "chat/completions":
        assert r.get("usage"), "missing_usage"
    if path == "messages":
        assert r["stop_reason"] == ("tool_use" if tools else "end_turn"), (
            "message_stop_reason"
        )
    elif path == "chat/completions":
        reason = r["choices"][0]["finish_reason"]
        assert reason == ("tool_calls" if tools else "stop"), "chat_finish_reason"
    else:
        assert r["status"] == "completed", "response_status"
    return r


def streamed(path, data):
    frames = [
        line[5:].strip() for line in data.splitlines() if line.startswith("data:")
    ]
    if path == "chat/completions":
        assert frames and frames[-1] == "[DONE]", "missing_chat_done"
    if frames and frames[-1] == "[DONE]":
        frames.pop()
    events = [json.loads(frame) for frame in frames]
    assert events and not any(
        e.get("error")
        or e.get("type") in ("error", "response.failed", "response.incomplete")
        for e in events
    ), "stream_error"
    if path == "messages":
        assert events[-1]["type"] == "message_stop", "missing_message_stop"
        blocks = {}
        for e in events:
            if e["type"] == "content_block_start":
                block = e["content_block"]
                if block["type"] == "tool_use":
                    block["input"] = ""
                blocks[e["index"]] = block
            elif e["type"] == "content_block_delta":
                block = blocks[e["index"]]
                delta = e["delta"]
                if delta["type"] == "input_json_delta":
                    block["input"] += delta["partial_json"]
                elif delta["type"] == "text_delta":
                    block["text"] = block.get("text", "") + delta["text"]
        for v in blocks.values():
            if v["type"] == "tool_use":
                v["input"] = json.loads(v["input"] or "{}")
        final = next(e for e in reversed(events) if e["type"] == "message_delta")
        return {
            "content": list(blocks.values()),
            "usage": final["usage"],
            "stop_reason": final["delta"]["stop_reason"],
        }
    if path == "responses":
        assert events[-1]["type"] == "response.completed", "missing_completed"
        return events[-1]["response"]
    choices = [ch for e in events for ch in e["choices"]]
    calls = {}
    content = []
    for ch in choices:
        content.append(ch["delta"].get("content") or "")
        for tc in ch["delta"].get("tool_calls") or []:
            call = calls.setdefault(tc["index"], {"function": {"arguments": ""}})
            if tc.get("id"):
                call["id"] = tc["id"]
            fn = tc.get("function", {})
            if fn.get("name"):
                call["function"]["name"] = fn["name"]
            call["function"]["arguments"] += fn.get("arguments") or ""
    message = {"tool_calls": list(calls.values()), "content": "".join(content)}
    return {
        "choices": [
            {"message": message, "finish_reason": choices[-1].get("finish_reason")}
        ]
    }


def answer(path, body):
    r = reply(path, body)
    if path == "messages":
        return "".join(c.get("text", "") for c in r["content"])
    if path == "chat/completions":
        return r["choices"][0]["message"]["content"]
    return "".join(
        c["text"]
        for item in r["output"]
        if item.get("type") == "message"
        for c in item.get("content", [])
        if c.get("type") == "output_text"
    )


def tool(model, j, stream):
    ep = paths[j]
    fun = {
        "name": "read_number",
        "description": "read a single number",
        "parameters": {
            "type": "object",
            "properties": {"key": {"type": "string"}},
            "required": ["key"],
            "additionalProperties": False,
        },
    }
    prompt = "Call read_number with key test. After its result reply with only the number from that result."
    b = {"model": model, "stream": stream}
    if j == 2:
        b.update(
            input=[{"type": "message", "role": "user", "content": prompt}],
            max_output_tokens=512,
            tools=[dict(type="function", **fun)],
        )
    else:
        b.update(messages=[{"role": "user", "content": prompt}], max_tokens=512)
        if j == 0:
            b.update(
                tools=[
                    {
                        "name": fun["name"],
                        "description": fun["description"],
                        "input_schema": fun["parameters"],
                    }
                ]
            )
        else:
            b.update(tools=[{"type": "function", "function": fun}])
    r = reply(ep, b, tools=True)
    if j == 0:
        c = next(x for x in r["content"] if x["type"] == "tool_use")
        assert c["input"] == {"key": "test"} and c["name"] == fun["name"]
        b["messages"] += [
            {"role": "assistant", "content": [c]},
            {
                "role": "user",
                "content": [
                    {"type": "tool_result", "tool_use_id": c["id"], "content": "73491"}
                ],
            },
        ]
    elif j == 1:
        c = r["choices"][0]["message"]["tool_calls"][0]
        assert c["function"]["name"] == fun["name"] and json.loads(
            c["function"]["arguments"]
        ) == {"key": "test"}
        fn = {"name": fun["name"], "arguments": c["function"]["arguments"]}
        call = {"type": "function", "id": c["id"], "function": fn}
        b["messages"] += [
            {"role": "assistant", "tool_calls": [call]},
            {"role": "tool", "tool_call_id": c["id"], "content": "73491"},
        ]
    else:
        c = next(x for x in r["output"] if x["type"] == "function_call")
        assert c["name"] == fun["name"] and json.loads(c["arguments"]) == {
            "key": "test"
        }
        b["input"] += [
            {
                "type": "function_call",
                "call_id": c["call_id"],
                "name": c["name"],
                "arguments": c["arguments"],
            },
            {
                "type": "function_call_output",
                "call_id": c["call_id"],
                "output": "73491",
            },
        ]
    assert c.get("call_id" if j == 2 else "id"), "missing_tool_call_id"
    assert answer(ep, b).strip() == "73491", "tool_result_mismatch"


schema = {
    "type": "object",
    "additionalProperties": False,
    "properties": {"value": {"type": "string"}},
    "required": ["value"],
}


def schema_probe(model, j):
    b = {"model": model}
    prompt = "Return a JSON object with value set to OK."
    if j == 2:
        b.update(
            input=prompt,
            max_output_tokens=500,
            text={
                "format": {
                    "type": "json_schema",
                    "name": "answer",
                    "strict": True,
                    "schema": schema,
                }
            },
        )
    else:
        b.update(messages=[{"role": "user", "content": prompt}], max_tokens=500)
        if j == 1:
            b.update(
                response_format={
                    "type": "json_schema",
                    "json_schema": {"name": "answer", "schema": schema, "strict": True},
                }
            )
        else:
            b.update(
                output_config={"format": {"type": "json_schema", "schema": schema}}
            )
    assert json.loads(answer(paths[j], b)) == {"value": "OK"}, "schema_mismatch"


def text(model, j, stream):
    prompt = "Reply with only OK"
    limit = 320
    b = {"model": model, "stream": stream}
    if j == 2:
        b.update(input=prompt, max_output_tokens=limit)
    else:
        b.update(messages=[{"role": "user", "content": prompt}], max_tokens=limit)
    assert answer(paths[j], b).strip() == "OK", "marker_mismatch"


def run(job):
    model, j, feature, stream = job
    started = time.monotonic()
    result = "ok"
    try:
        if feature == "schema":
            schema_probe(model, j)
        elif feature == "tools":
            tool(model, j, stream)
        else:
            text(model, j, stream)
    except urllib.error.HTTPError as e:
        result = "http_" + str(e.code)
    except AssertionError as exc:
        result = str(exc) or "tool_arguments_mismatch"
    except (
        http.client.HTTPException,
        OSError,
        ValueError,
        KeyError,
        IndexError,
        TypeError,
        StopIteration,
        AttributeError,
    ) as exc:
        result = type(exc).__name__
    print(
        json.dumps(
            {
                "model": model,
                "path": paths[j],
                "feature": feature,
                "stream": stream,
                "result": result,
                "seconds": round(time.monotonic() - started, 3),
            }
        ),
        flush=True,
    )
    return result == "ok"


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("models", nargs="+")
    parser.add_argument("--ca", required=True)
    parser.add_argument(
        "--features", nargs="+", choices=["text", "tools", "schema"], default=["text"]
    )
    args = parser.parse_args()
    if not __debug__:
        parser.error("assertions must be enabled")
    tls = ssl.create_default_context(cafile=args.ca)
    jobs = [
        (model, j, f, stream)
        for model in args.models
        for j in range(3)
        for f in args.features
        for stream in ([False] if f == "schema" else [False, True])
    ]
    with concurrent.futures.ThreadPoolExecutor(max_workers=3) as pool:
        results = list(pool.map(run, jobs))
    raise SystemExit(0 if all(results) else 1)
