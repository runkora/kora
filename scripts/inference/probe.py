#!/usr/bin/env python3
"""Opt-in, billable local ingress probes. Only synthetic prompts are sent."""

import argparse
import concurrent.futures
import json
import ssl
import time
import urllib.error
import urllib.request
from pathlib import Path

paths = ["messages", "chat/completions", "responses"]


def real(path, body):
    token = json.loads(Path("/tmp/kora_credentials.json").read_text())["access_token"]
    req = urllib.request.Request(
        "https://api.local.runkora.io/v1/" + path,
        json.dumps(body).encode(),
        {"Authorization": "Bearer " + token, "Content-Type": "application/json"},
    )
    with urllib.request.urlopen(req, context=tls, timeout=45) as r:
        s = r.read(4 << 20).decode()
        if not body.get("stream"):
            return json.loads(s)
        return [
            json.loads(line[6:])
            for line in s.splitlines()
            if line.startswith("data: ") and line[6:] != "[DONE]"
        ]


def streamed(path, b):
    if len(b.get("messages", b.get("input", []))) > 1:
        return real(path, b)
    events = real(path, dict(b, stream=True))
    if not events or events[-1].get("error") or events[-1].get("type") == "error":
        raise ValueError(str(events[-1:])[:230])
    if path == "messages":
        assert events[-1]["type"] == "message_stop"
        blocks = {}
        for e in events:
            if (
                e["type"] == "content_block_start"
                and e["content_block"]["type"] == "tool_use"
            ):
                blocks[e["index"]] = dict(e["content_block"], input="")
            if (
                e["type"] == "content_block_delta"
                and e["delta"]["type"] == "input_json_delta"
            ):
                blocks[e["index"]]["input"] += e["delta"]["partial_json"]
        for v in blocks.values():
            v["input"] = json.loads(v["input"] or "{}")
        return {"content": list(blocks.values())}
    if path == "responses":
        assert events[-1]["type"] == "response.completed"
        return events[-1]["response"]
    calls = {}
    for e in events:
        for ch in e["choices"]:
            for tc in ch["delta"].get("tool_calls") or []:
                call = calls.setdefault(tc["index"], {"function": {"arguments": ""}})
                if tc.get("id"):
                    call["id"] = tc["id"]
                fn = tc.get("function", {})
                if fn.get("name"):
                    call["function"]["name"] = fn["name"]
                call["function"]["arguments"] += fn.get("arguments") or ""
    return {"choices": [{"message": {"tool_calls": list(calls.values())}}]}


def tool(model, j, stream):
    ep = paths[j]
    call = streamed if stream else real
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
    b = {"model": model}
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
    r = call(ep, b)
    if j == 0:
        c = next(x for x in r["content"] if x["type"] == "tool_use")
        assert c["input"]["key"] == "test" and c["name"] == fun["name"]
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
        assert (
            c["function"]["name"] == fun["name"]
            and json.loads(c["function"]["arguments"])["key"] == "test"
        )
        b["messages"] += [
            {
                "role": "assistant",
                "tool_calls": [
                    {
                        "type": "function",
                        "id": c["id"],
                        "function": {
                            "name": fun["name"],
                            "arguments": c["function"]["arguments"],
                        },
                    }
                ],
            },
            {"role": "tool", "tool_call_id": c["id"], "content": "73491"},
        ]
    else:
        c = next(x for x in r["output"] if x["type"] == "function_call")
        assert c["name"] == fun["name"] and json.loads(c["arguments"])["key"] == "test"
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
    r = call(ep, b)
    if j == 0:
        txt = "".join(x.get("text", "") for x in r["content"])
    if j == 1:
        txt = r["choices"][0]["message"]["content"]
    if j == 2:
        txt = "".join(
            x.get("text", "") for m in r["output"] for x in m.get("content", [])
        )
    assert "73491" in txt, txt[:80]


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
    r = real(paths[j], b)
    if j == 0:
        txt = r["content"][0]["text"]
    elif j == 1:
        txt = r["choices"][0]["message"]["content"]
    else:
        txt = next(
            c["text"] for m in r["output"] for c in m.get("content", []) if "text" in c
        )
    assert json.loads(txt) == {"value": "OK"}, txt


def text(model, j, stream):
    prompt = "Reply with only OK"
    limit = 320
    b = {"model": model, "stream": stream}
    if j == 2:
        b.update(input=prompt, max_output_tokens=limit)
    else:
        b.update(messages=[{"role": "user", "content": prompt}], max_tokens=limit)
    r = real(paths[j], b)
    if stream:
        if not r or "error" in r[-1] or r[-1].get("type") == "error":
            raise ValueError(str(r[-1:])[:300])
        if j == 0:
            assert r[-1]["type"] == "message_stop", str(r[-1])[:140]
            txt = "".join(x.get("delta", {}).get("text", "") for x in r)
            stop = next(
                x["delta"]["stop_reason"] for x in r if x["type"] == "message_delta"
            )
            next(x["usage"] for x in r if x["type"] == "message_delta")
        if j == 1:
            cs = [c for x in r for c in x.get("choices", [])]
            txt = "".join(c["delta"].get("content") or "" for c in cs)
            stop = cs[-1].get("finish_reason")
        if j == 2:
            assert r[-1]["type"] == "response.completed"
            r = r[-1]["response"]
    if not stream or j == 2:
        assert r.get("usage")
        if j == 0:
            txt = "".join(c.get("text", "") for c in r["content"])
            stop = r["stop_reason"]
        if j == 1:
            txt = r["choices"][0]["message"].get("content") or ""
            stop = r["choices"][0].get("finish_reason")
        if j == 2:
            txt = "".join(
                c.get("text", "") for m in r["output"] for c in m.get("content", [])
            )
            stop = r["status"]
    assert "OK" in txt.upper() and stop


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
    except (
        OSError,
        ValueError,
        KeyError,
        IndexError,
        TypeError,
        AssertionError,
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
